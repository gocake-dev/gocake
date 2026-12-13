package mailer_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/mailer"
)

func buildRichTestMessage(t *testing.T, dir string) (*mailer.Message, []byte, []byte) {
	t.Helper()
	diskBytes := []byte("PDF-disk-attachment-content\nline2")
	diskPath := filepath.Join(dir, "invoice.pdf")
	if err := os.WriteFile(diskPath, diskBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	rawBytes := []byte(strings.Repeat("Inline-PNG-Bytes-", 10))

	m, err := mailer.NewMessage()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.SetFrom("noreply@example.com", "GoCake, Inc.")
	_, _ = m.SetToAddresses(
		mailer.Address{Email: "alice@example.com", Name: "Alice"},
		mailer.Address{Email: "bob@example.com"},
	)
	_, _ = m.SetCc("carol@example.com", "Carol")
	_, _ = m.SetBcc("audit@example.com")
	_, _ = m.SetReplyToAddresses(
		mailer.Address{Email: "support@example.com", Name: "Support"},
		mailer.Address{Email: "sales@example.com"},
	)
	m.SetSubject("Order #42 — Confirmed (café)")
	_, _ = m.SetHeadersOrdered([]mailer.Header{
		{Key: "X-Entity-Ref-ID", Values: []string{"ord-42"}},
		{Key: "X-Tags", Values: []string{"billing", "vip"}},
	})
	_, _ = m.SetEmailFormat(mailer.MessageBoth)
	_, _ = m.SetBody(map[string]string{
		mailer.MessageText: "Order #42 confirmed.",
		mailer.MessageHTML: "<p>Order #42 <strong>confirmed</strong>.</p>",
	})
	_, _ = m.SetAttachments(
		mailer.Attachment{File: diskPath, Mimetype: "application/pdf"},
		mailer.Attachment{Name: "logo.png", RawData: rawBytes, Mimetype: "image/png", ContentID: "logo-cid"},
	)
	return m, diskBytes, rawBytes
}

func TestResendTransportPayloadAndAuth(t *testing.T) {
	dir := t.TempDir()
	msg, diskBytes, rawBytes := buildRichTestMessage(t, dir)

	var gotAuth, gotMethod, gotPath, gotCT string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Errorf("unmarshal request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"re_msg_001"}`))
	}))
	defer srv.Close()

	tr := mailer.NewResendTransport(map[string]any{
		"apiKey":  "re_secret_123",
		"baseUrl": srv.URL,
	})
	res, err := tr.Send(context.Background(), msg)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	if gotMethod != http.MethodPost || gotPath != "/emails" {
		t.Fatalf("method/path = %s %s, want POST /emails", gotMethod, gotPath)
	}
	if gotAuth != "Bearer re_secret_123" {
		t.Fatalf("Authorization = %q, want Bearer re_secret_123", gotAuth)
	}
	if gotCT != "application/json" {
		t.Fatalf("Content-Type = %q", gotCT)
	}
	if res.Extra["id"] != "re_msg_001" || res.Extra["provider"] != "resend" || res.Extra["statusCode"] != http.StatusOK {
		t.Fatalf("unexpected Extra: %#v", res.Extra)
	}

	if gotBody["from"] != `"GoCake, Inc." <noreply@example.com>` {
		t.Fatalf("from = %v", gotBody["from"])
	}
	if gotBody["subject"] != "Order #42 — Confirmed (café)" {
		t.Fatalf("subject = %v", gotBody["subject"])
	}
	if gotBody["text"] != "Order #42 confirmed." || gotBody["html"] != "<p>Order #42 <strong>confirmed</strong>.</p>" {
		t.Fatalf("body text=%v html=%v", gotBody["text"], gotBody["html"])
	}
	assertStringSliceEqual(t, gotBody["to"], []string{"Alice <alice@example.com>", "bob@example.com"})
	assertStringSliceEqual(t, gotBody["cc"], []string{"Carol <carol@example.com>"})
	assertStringSliceEqual(t, gotBody["bcc"], []string{"audit@example.com"})
	assertStringSliceEqual(t, gotBody["reply_to"], []string{"Support <support@example.com>", "sales@example.com"})

	hdrs, ok := gotBody["headers"].(map[string]any)
	if !ok || hdrs["X-Entity-Ref-ID"] != "ord-42" || hdrs["X-Tags"] != "billing, vip" {
		t.Fatalf("headers = %#v", gotBody["headers"])
	}

	atts, ok := gotBody["attachments"].([]any)
	if !ok || len(atts) != 2 {
		t.Fatalf("attachments = %#v", gotBody["attachments"])
	}
	att0 := atts[0].(map[string]any)
	if att0["filename"] != "invoice.pdf" || att0["content_type"] != "application/pdf" ||
		att0["content"] != base64.StdEncoding.EncodeToString(diskBytes) {
		t.Fatalf("att0 = %#v", att0)
	}
	att1 := atts[1].(map[string]any)
	if att1["filename"] != "logo.png" || att1["content_type"] != "image/png" || att1["content_id"] != "logo-cid" ||
		att1["content"] != base64.StdEncoding.EncodeToString(rawBytes) {
		t.Fatalf("att1 = %#v", att1)
	}
	if strings.ContainsAny(att1["content"].(string), "\r\n") {
		t.Fatalf("base64 attachment content contains line breaks: %q", att1["content"])
	}

	// Verify SendContext works identically.
	res2, err := tr.SendContext(context.Background(), msg)
	if err != nil || res2.Extra["id"] != "re_msg_001" {
		t.Fatalf("SendContext = %+v, err=%v", res2, err)
	}
}

func TestSendGridTransportPayloadAndAuth(t *testing.T) {
	dir := t.TempDir()
	msg, diskBytes, rawBytes := buildRichTestMessage(t, dir)

	var gotAuth, gotPath string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		if err := json.Unmarshal(body, &decoded); err != nil {
			t.Errorf("unmarshal request: %v", err)
		}
		gotBody = decoded
		w.Header().Set("X-Message-Id", "sg-msg-777")
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	tr := mailer.NewSendGridTransport(map[string]any{
		"apiKey":  "sg_secret_456",
		"baseUrl": srv.URL,
	})
	res, err := tr.SendContext(context.Background(), msg)
	if err != nil {
		t.Fatalf("SendContext: %v", err)
	}

	if gotPath != "/v3/mail/send" {
		t.Fatalf("path = %q, want /v3/mail/send", gotPath)
	}
	if gotAuth != "Bearer sg_secret_456" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if res.Extra["messageId"] != "sg-msg-777" || res.Extra["statusCode"] != http.StatusAccepted {
		t.Fatalf("Extra = %#v", res.Extra)
	}

	from := gotBody["from"].(map[string]any)
	if from["email"] != "noreply@example.com" || from["name"] != "GoCake, Inc." {
		t.Fatalf("from = %#v", from)
	}
	pers := gotBody["personalizations"].([]any)[0].(map[string]any)
	toList := pers["to"].([]any)
	if len(toList) != 2 {
		t.Fatalf("to = %#v", toList)
	}
	if toList[0].(map[string]any)["name"] != "Alice" {
		t.Fatalf("to[0] = %#v", toList[0])
	}
	if _, hasName := toList[1].(map[string]any)["name"]; hasName {
		t.Fatalf("expected omitted name when unset, got %#v", toList[1])
	}
	if pers["cc"].([]any)[0].(map[string]any)["email"] != "carol@example.com" {
		t.Fatalf("cc = %#v", pers["cc"])
	}
	if pers["bcc"].([]any)[0].(map[string]any)["email"] != "audit@example.com" {
		t.Fatalf("bcc = %#v", pers["bcc"])
	}

	// Multiple Reply-To addresses must use reply_to_list (and omit reply_to).
	if _, hasSingle := gotBody["reply_to"]; hasSingle {
		t.Fatalf("unexpected reply_to alongside reply_to_list: %#v", gotBody)
	}
	rtl := gotBody["reply_to_list"].([]any)
	if len(rtl) != 2 || rtl[0].(map[string]any)["email"] != "support@example.com" {
		t.Fatalf("reply_to_list = %#v", rtl)
	}

	// Content must place text/plain before text/html per SendGrid v3 rules.
	content := gotBody["content"].([]any)
	if len(content) != 2 ||
		content[0].(map[string]any)["type"] != "text/plain" ||
		content[1].(map[string]any)["type"] != "text/html" {
		t.Fatalf("content order = %#v", content)
	}

	atts := gotBody["attachments"].([]any)
	if len(atts) != 2 {
		t.Fatalf("attachments = %#v", atts)
	}
	att0 := atts[0].(map[string]any)
	if att0["filename"] != "invoice.pdf" || att0["disposition"] != "attachment" ||
		att0["content"] != base64.StdEncoding.EncodeToString(diskBytes) {
		t.Fatalf("att0 = %#v", att0)
	}
	att1 := atts[1].(map[string]any)
	if att1["filename"] != "logo.png" || att1["disposition"] != "inline" || att1["content_id"] != "logo-cid" ||
		att1["content"] != base64.StdEncoding.EncodeToString(rawBytes) {
		t.Fatalf("att1 = %#v", att1)
	}

	// Verify single Reply-To uses reply_to instead of reply_to_list.
	singleMsg, _ := mailer.NewMessage()
	_, _ = singleMsg.SetFrom("noreply@example.com")
	_, _ = singleMsg.SetTo("alice@example.com")
	_, _ = singleMsg.SetReplyTo("help@example.com", "Help Desk")
	singleMsg.SetSubject("Single ReplyTo")
	_, _ = singleMsg.SetBodyText("hi")

	if _, err := tr.Send(context.Background(), singleMsg); err != nil {
		t.Fatal(err)
	}
	if _, hasList := gotBody["reply_to_list"]; hasList {
		t.Fatalf("unexpected reply_to_list for single reply-to: %#v", gotBody)
	}
	rt := gotBody["reply_to"].(map[string]any)
	if rt["email"] != "help@example.com" || rt["name"] != "Help Desk" {
		t.Fatalf("reply_to = %#v", rt)
	}
	if _, hasFromName := gotBody["from"].(map[string]any)["name"]; hasFromName {
		t.Fatalf("expected from name omitted when unset, got %#v", gotBody["from"])
	}
}

func TestPostmarkTransportPayloadAndAuth(t *testing.T) {
	dir := t.TempDir()
	msg, diskBytes, rawBytes := buildRichTestMessage(t, dir)

	var gotToken, gotPath string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotToken = r.Header.Get("X-Postmark-Server-Token")
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Errorf("unmarshal request: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"To":"alice@example.com","MessageID":"pm-id-999","ErrorCode":0,"Message":"OK"}`))
	}))
	defer srv.Close()

	tr := mailer.NewPostmarkTransport(map[string]any{
		"apiKey":  "pm_token_789",
		"baseUrl": srv.URL,
	})
	res, err := tr.Send(context.Background(), msg)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}

	if gotPath != "/email" {
		t.Fatalf("path = %q, want /email", gotPath)
	}
	if gotToken != "pm_token_789" {
		t.Fatalf("X-Postmark-Server-Token = %q", gotToken)
	}
	if res.Extra["messageId"] != "pm-id-999" || res.Extra["provider"] != "postmark" {
		t.Fatalf("Extra = %#v", res.Extra)
	}

	if gotBody["From"] != `"GoCake, Inc." <noreply@example.com>` {
		t.Fatalf("From = %v", gotBody["From"])
	}
	if gotBody["To"] != "Alice <alice@example.com>, bob@example.com" {
		t.Fatalf("To = %v", gotBody["To"])
	}
	if gotBody["Cc"] != "Carol <carol@example.com>" || gotBody["Bcc"] != "audit@example.com" {
		t.Fatalf("Cc=%v Bcc=%v", gotBody["Cc"], gotBody["Bcc"])
	}
	if gotBody["ReplyTo"] != "Support <support@example.com>, sales@example.com" {
		t.Fatalf("ReplyTo = %v", gotBody["ReplyTo"])
	}
	if gotBody["Subject"] != "Order #42 — Confirmed (café)" {
		t.Fatalf("Subject = %v", gotBody["Subject"])
	}
	if gotBody["TextBody"] != "Order #42 confirmed." || gotBody["HtmlBody"] != "<p>Order #42 <strong>confirmed</strong>.</p>" {
		t.Fatalf("TextBody=%v HtmlBody=%v", gotBody["TextBody"], gotBody["HtmlBody"])
	}

	hdrs := gotBody["Headers"].([]any)
	if len(hdrs) != 2 ||
		hdrs[0].(map[string]any)["Name"] != "X-Entity-Ref-ID" ||
		hdrs[0].(map[string]any)["Value"] != "ord-42" ||
		hdrs[1].(map[string]any)["Name"] != "X-Tags" ||
		hdrs[1].(map[string]any)["Value"] != "billing, vip" {
		t.Fatalf("Headers = %#v", hdrs)
	}

	atts := gotBody["Attachments"].([]any)
	if len(atts) != 2 {
		t.Fatalf("Attachments = %#v", atts)
	}
	att0 := atts[0].(map[string]any)
	if att0["Name"] != "invoice.pdf" || att0["ContentType"] != "application/pdf" ||
		att0["Content"] != base64.StdEncoding.EncodeToString(diskBytes) {
		t.Fatalf("att0 = %#v", att0)
	}
	att1 := atts[1].(map[string]any)
	if att1["Name"] != "logo.png" || att1["ContentType"] != "image/png" || att1["ContentID"] != "logo-cid" ||
		att1["Content"] != base64.StdEncoding.EncodeToString(rawBytes) {
		t.Fatalf("att1 = %#v", att1)
	}
}

func TestHTTPTransportsErrorClassification(t *testing.T) {
	cases := []struct {
		status    int
		retryable bool
	}{
		{http.StatusBadRequest, false},
		{http.StatusUnauthorized, false},
		{http.StatusForbidden, false},
		{http.StatusNotFound, false},
		{http.StatusUnprocessableEntity, false},
		{http.StatusTooManyRequests, true},
		{http.StatusInternalServerError, true},
		{http.StatusBadGateway, true},
		{http.StatusServiceUnavailable, true},
		{http.StatusGatewayTimeout, true},
	}

	msg, _ := mailer.NewMessage()
	_, _ = msg.SetFrom("noreply@example.com")
	_, _ = msg.SetTo("to@example.com")
	msg.SetSubject("Error check")
	_, _ = msg.SetBodyText("hello")

	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(`{"error":"upstream status"}`))
		}))

		providers := []struct {
			name string
			tr   mailer.Transport
		}{
			{"resend", &mailer.ResendTransport{APIKey: "k", BaseURL: srv.URL}},
			{"sendgrid", &mailer.SendGridTransport{APIKey: "k", BaseURL: srv.URL}},
			{"postmark", &mailer.PostmarkTransport{APIKey: "k", BaseURL: srv.URL}},
		}

		for _, p := range providers {
			_, err := p.tr.Send(context.Background(), msg)
			if err == nil {
				t.Fatalf("%s status %d: expected error", p.name, tc.status)
			}
			if !errors.Is(err, mailer.ErrHTTPTransport) {
				t.Fatalf("%s status %d: expected ErrHTTPTransport, got %v", p.name, tc.status, err)
			}
			var httpErr *mailer.HTTPTransportError
			if !errors.As(err, &httpErr) {
				t.Fatalf("%s status %d: expected *HTTPTransportError, got %T", p.name, tc.status, err)
			}
			if httpErr.Provider != p.name || httpErr.StatusCode != tc.status || !strings.Contains(httpErr.Body, "upstream status") {
				t.Fatalf("unexpected HTTPTransportError: %+v", httpErr)
			}
			if httpErr.IsRetryable() != tc.retryable {
				t.Fatalf("%s status %d: IsRetryable() = %v, want %v", p.name, tc.status, httpErr.IsRetryable(), tc.retryable)
			}
		}
		srv.Close()
	}
}

func TestHTTPTransportsTimeoutAndCancellation(t *testing.T) {
	msg, _ := mailer.NewMessage()
	_, _ = msg.SetFrom("noreply@example.com")
	_, _ = msg.SetTo("to@example.com")
	msg.SetSubject("Timeout")
	_, _ = msg.SetBodyText("hello")

	// Default client must have a finite timeout.
	if def := mailer.NewResendTransport(); def.HTTPClient == nil || def.HTTPClient.Timeout <= 0 {
		t.Fatalf("expected positive default HTTPClient timeout, got %+v", def.HTTPClient)
	}

	// Timeout via config.
	release := make(chan struct{})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	defer close(release)

	trTimeout := mailer.NewResendTransport(map[string]any{
		"apiKey":  "k",
		"baseUrl": srv.URL,
		"timeout": 40 * time.Millisecond,
	})
	_, err := trTimeout.Send(context.Background(), msg)
	if err == nil {
		t.Fatal("expected timeout error")
	}

	// Pre-canceled context must abort before issuing HTTP request.
	beforeHits := hits.Load()
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	trCustom := &mailer.SendGridTransport{
		APIKey:     "k",
		BaseURL:    srv.URL,
		HTTPClient: &http.Client{Timeout: 2 * time.Second},
	}
	_, err = trCustom.SendContext(canceledCtx, msg)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if hits.Load() != beforeHits {
		t.Fatalf("expected canceled context not to call server")
	}

	// In-flight context cancellation.
	inflightCtx, cancelInflight := context.WithTimeout(context.Background(), 35*time.Millisecond)
	defer cancelInflight()
	_, err = trCustom.SendContext(inflightCtx, msg)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
}

func TestHTTPTransportsValidationAndEndpointResolution(t *testing.T) {
	msgNoRcpt, _ := mailer.NewMessage()
	_, _ = msgNoRcpt.SetFrom("noreply@example.com")

	for _, tr := range []mailer.Transport{
		mailer.NewResendTransport(map[string]any{"apiKey": "k"}),
		mailer.NewSendGridTransport(map[string]any{"apiKey": "k"}),
		mailer.NewPostmarkTransport(map[string]any{"apiKey": "k"}),
	} {
		if _, err := tr.Send(context.Background(), msgNoRcpt); !errors.Is(err, mailer.ErrNoRecipient) {
			t.Fatalf("expected ErrNoRecipient, got %v", err)
		}
		if _, err := tr.Send(context.Background(), nil); !errors.Is(err, mailer.ErrNoRecipient) {
			t.Fatalf("expected ErrNoRecipient for nil message, got %v", err)
		}
	}

	// Missing API key and baseUrl fails locally with ErrTransportConfig.
	msg, _ := mailer.NewMessage()
	_, _ = msg.SetTo("a@example.com")
	for _, tr := range []mailer.Transport{
		&mailer.ResendTransport{},
		&mailer.SendGridTransport{},
		&mailer.PostmarkTransport{},
	} {
		if _, err := tr.Send(context.Background(), msg); !errors.Is(err, mailer.ErrTransportConfig) {
			t.Fatalf("expected ErrTransportConfig, got %v", err)
		}
	}

	// Custom path in BaseURL is preserved verbatim; root URL gets default path.
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	_, _ = (&mailer.ResendTransport{APIKey: "k", BaseURL: srv.URL + "/"}).Send(context.Background(), msg)
	_, _ = (&mailer.ResendTransport{APIKey: "k", BaseURL: srv.URL + "/proxy/send"}).Send(context.Background(), msg)
	if len(paths) != 2 || paths[0] != "/emails" || paths[1] != "/proxy/send" {
		t.Fatalf("paths = %v, want [/emails /proxy/send]", paths)
	}
}

func TestTransportFactoryHTTPAndMemoryDSNs(t *testing.T) {
	var resendAuth, sendgridAuth, postmarkToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/emails":
			resendAuth = r.Header.Get("Authorization")
		case "/v3/mail/send":
			sendgridAuth = r.Header.Get("Authorization")
		case "/email":
			postmarkToken = r.Header.Get("X-Postmark-Server-Token")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	f := mailer.NewTransportFactoryStore()
	if err := f.SetConfigs(map[string]any{
		"resend_short":   "resend://re_short_key",
		"resend_live":    "resend://re_live_key@" + u.Host + "?tls=false",
		"sendgrid_short": "sendgrid://SG.abc.def",
		"sendgrid_live":  "sendgrid://?apiKey=SG.qkey&baseUrl=" + url.QueryEscape(srv.URL) + "&timeout=5s",
		"postmark_short": "postmark://pm_short_token",
		"postmark_live":  "postmark://:pm_live_token@" + u.Host + "/email?tls=false",
		"memory_dsn":     "memory://",
		"resend_class":   map[string]any{"className": "Resend", "apiKey": "re_cls"},
		"sendgrid_class": map[string]any{"className": "SendGrid", "apiKey": "sg_cls"},
		"postmark_class": map[string]any{"className": "Postmark", "apiKey": "pm_cls"},
		"memory_class":   map[string]any{"className": "Memory"},
	}); err != nil {
		t.Fatal(err)
	}

	rs, err := f.Get("resend_short")
	if err != nil {
		t.Fatal(err)
	}
	if rt, ok := rs.(*mailer.ResendTransport); !ok || rt.APIKey != "re_short_key" || rt.BaseURL != mailer.DefaultResendEndpoint {
		t.Fatalf("resend_short = %#v", rs)
	}

	sgShort, err := f.Get("sendgrid_short")
	if err != nil {
		t.Fatal(err)
	}
	if sgt, ok := sgShort.(*mailer.SendGridTransport); !ok || sgt.APIKey != "SG.abc.def" {
		t.Fatalf("sendgrid_short = %#v", sgShort)
	}

	pmShort, err := f.Get("postmark_short")
	if err != nil {
		t.Fatal(err)
	}
	if pmt, ok := pmShort.(*mailer.PostmarkTransport); !ok || pmt.APIKey != "pm_short_token" {
		t.Fatalf("postmark_short = %#v", pmShort)
	}

	memTr, err := f.Get("memory_dsn")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := memTr.(*mailer.MemoryTransport); !ok {
		t.Fatalf("expected *MemoryTransport, got %T", memTr)
	}

	for _, pair := range []struct {
		name string
		want any
	}{
		{"resend_class", (*mailer.ResendTransport)(nil)},
		{"sendgrid_class", (*mailer.SendGridTransport)(nil)},
		{"postmark_class", (*mailer.PostmarkTransport)(nil)},
		{"memory_class", (*mailer.MemoryTransport)(nil)},
	} {
		got, err := f.Get(pair.name)
		if err != nil {
			t.Fatalf("Get(%q): %v", pair.name, err)
		}
		switch pair.name {
		case "resend_class":
			if _, ok := got.(*mailer.ResendTransport); !ok {
				t.Fatalf("%s got %T", pair.name, got)
			}
		case "sendgrid_class":
			if _, ok := got.(*mailer.SendGridTransport); !ok {
				t.Fatalf("%s got %T", pair.name, got)
			}
		case "postmark_class":
			if _, ok := got.(*mailer.PostmarkTransport); !ok {
				t.Fatalf("%s got %T", pair.name, got)
			}
		case "memory_class":
			if _, ok := got.(*mailer.MemoryTransport); !ok {
				t.Fatalf("%s got %T", pair.name, got)
			}
		}
	}

	msg, _ := mailer.NewMessage()
	_, _ = msg.SetFrom("sender@example.com")
	_, _ = msg.SetTo("rcpt@example.com")
	msg.SetSubject("DSN Live")
	_, _ = msg.SetBodyText("hello")

	for _, name := range []string{"resend_live", "sendgrid_live", "postmark_live"} {
		tr, err := f.Get(name)
		if err != nil {
			t.Fatalf("Get(%q): %v", name, err)
		}
		if _, err := tr.Send(context.Background(), msg); err != nil {
			t.Fatalf("Send(%q): %v", name, err)
		}
	}
	if resendAuth != "Bearer re_live_key" || sendgridAuth != "Bearer SG.qkey" || postmarkToken != "pm_live_token" {
		t.Fatalf("auth headers mismatch: resend=%q sendgrid=%q postmark=%q", resendAuth, sendgridAuth, postmarkToken)
	}

	sgLive, _ := f.Get("sendgrid_live")
	if sgLive.(*mailer.SendGridTransport).HTTPClient.Timeout != 5*time.Second {
		t.Fatalf("timeout = %v, want 5s", sgLive.(*mailer.SendGridTransport).HTTPClient.Timeout)
	}
}

func assertStringSliceEqual(t *testing.T, raw any, want []string) {
	t.Helper()
	items, ok := raw.([]any)
	if !ok {
		t.Fatalf("expected []any, got %T (%#v)", raw, raw)
	}
	if len(items) != len(want) {
		t.Fatalf("slice len = %d (%v), want %d (%v)", len(items), items, len(want), want)
	}
	for i := range want {
		if items[i] != want[i] {
			t.Fatalf("item[%d] = %v, want %q", i, items[i], want[i])
		}
	}
}

func TestHTTPTransportsMarshalJSONOmitsAPIKey(t *testing.T) {
	secrets := []struct {
		name      string
		transport any
		secret    string
	}{
		{
			name:      "resend",
			transport: mailer.NewResendTransport(map[string]any{"apiKey": "re_secret_12345"}),
			secret:    "re_secret_12345",
		},
		{
			name:      "sendgrid",
			transport: mailer.NewSendGridTransport(map[string]any{"apiKey": "SG.secret_67890"}),
			secret:    "SG.secret_67890",
		},
		{
			name:      "postmark",
			transport: mailer.NewPostmarkTransport(map[string]any{"apiKey": "pm_secret_abcde"}),
			secret:    "pm_secret_abcde",
		},
	}

	for _, tc := range secrets {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.transport)
			if err != nil {
				t.Fatalf("json.Marshal(%s): %v", tc.name, err)
			}
			if strings.Contains(string(raw), tc.secret) {
				t.Fatalf("%s JSON leaked APIKey: %s", tc.name, raw)
			}
			if strings.Contains(strings.ToLower(string(raw)), "apikey") {
				t.Fatalf("%s JSON should omit APIKey field: %s", tc.name, raw)
			}
		})
	}
}
