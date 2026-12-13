package mailer_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/mailer"
)

// Ports: Mailer/Transport/DebugTransportTest::testSend
func TestDebugTransportSend(t *testing.T) {
	tr := mailer.NewDebugTransport()
	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("noreply@cakephp.org", "CakePHP Test")
	_, _ = m.SetTo("cake@cakephp.org", "CakePHP")
	_, _ = m.SetCcAddresses(
		mailer.Address{Email: "mark@cakephp.org", Name: "Mark Story"},
		mailer.Address{Email: "juan@cakephp.org", Name: "Juan Basso"},
	)
	_, _ = m.SetBcc("phpnut@cakephp.org")
	_, _ = m.SetMessageID("<4d9946cf-0a44-4907-88fe-1d0ccbdd56cb@localhost>")
	m.SetSubject("Testing Message")
	date := time.Now().Format(time.RFC1123Z)
	_, _ = m.SetHeadersOrdered([]mailer.Header{
		{Key: "Date", Values: []string{date}},
		{Key: "multi-val", Values: []string{"foo", "bar"}},
	})
	_, _ = m.SetBody(map[string]string{"text": "First Line\nSecond Line\n.Third Line\n"})

	wantHeaders := "From: CakePHP Test <noreply@cakephp.org>\r\n" +
		"To: CakePHP <cake@cakephp.org>\r\n" +
		"Cc: Mark Story <mark@cakephp.org>, Juan Basso <juan@cakephp.org>\r\n" +
		"Date: " + date + "\r\n" +
		"multi-val: foo\r\n" +
		"multi-val: bar\r\n" +
		"Message-ID: <4d9946cf-0a44-4907-88fe-1d0ccbdd56cb@localhost>\r\n" +
		"Subject: Testing Message\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n" +
		"Content-Transfer-Encoding: 8bit"

	wantBody := "First Line\r\nSecond Line\r\n.Third Line\r\n\r\n"

	res, err := tr.Send(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	if res.Headers != wantHeaders {
		t.Fatalf("headers:\ngot:\n%s\nwant:\n%s", res.Headers, wantHeaders)
	}
	if res.Message != wantBody {
		t.Fatalf("body:\ngot:  %q\nwant: %q", res.Message, wantBody)
	}
}

// Ports: Mailer/Transport/MailTransportTest::testSendWithoutRecipient
func TestMailTransportSendWithoutRecipient(t *testing.T) {
	tr := mailer.NewMailTransport(map[string]any{"additionalParameters": "-f"})
	tr.SetMailFunc(func(context.Context, string, string, string, string, string) error {
		t.Fatal("mailFunc should not be called without recipient")
		return nil
	})
	m, _ := mailer.NewMessage()
	_, err := tr.Send(context.Background(), m)
	if !errors.Is(err, mailer.ErrNoRecipient) {
		t.Fatalf("expected ErrNoRecipient, got %v", err)
	}
}

// Ports: Mailer/Transport/MailTransportTest::testSendData
func TestMailTransportSendData(t *testing.T) {
	eol := "\r\n"
	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("noreply@cakephp.org", "CakePHP Test")
	_, _ = m.SetReturnPath("pleasereply@cakephp.org", "CakePHP Return")
	_, _ = m.SetTo("cake@cakephp.org", "CakePHP")
	_, _ = m.SetReplyToAddresses(
		mailer.Address{Email: "mark@cakephp.org", Name: "Mark Story"},
		mailer.Address{Email: "juan@cakephp.org", Name: "Juan Basso"},
	)
	_, _ = m.SetCcAddresses(
		mailer.Address{Email: "mark@cakephp.org", Name: "Mark Story"},
		mailer.Address{Email: "juan@cakephp.org", Name: "Juan Basso"},
	)
	_, _ = m.SetBcc("phpnut@cakephp.org")
	_, _ = m.SetMessageID("<4d9946cf-0a44-4907-88fe-1d0ccbdd56cb@localhost>")
	longNonASCII := "Foø Bår Béz Foø Bår Béz Foø Bår Béz Foø Bår Béz"
	m.SetSubject(longNonASCII)
	date := time.Now().Format(time.RFC1123Z)
	_, _ = m.SetHeadersOrdered([]mailer.Header{
		{Key: "X-Mailer", Values: []string{"CakePHP Email"}},
		{Key: "Date", Values: []string{date}},
		{Key: "X-add", Values: []string{m.EncodeForHeader(longNonASCII)}},
	})
	_, _ = m.SetBody(map[string]string{"text": "First Line\nSecond Line\n.Third Line"})

	encoded := "=?UTF-8?B?Rm/DuCBCw6VyIELDqXogRm/DuCBCw6VyIELDqXogRm/DuCBCw6VyIELDqXog?=" +
		" =?UTF-8?B?Rm/DuCBCw6VyIELDqXo=?="

	wantHeaders := "From: CakePHP Test <noreply@cakephp.org>" + eol +
		"Reply-To: Mark Story <mark@cakephp.org>, Juan Basso <juan@cakephp.org>" + eol +
		"Return-Path: CakePHP Return <pleasereply@cakephp.org>" + eol +
		"Cc: Mark Story <mark@cakephp.org>, Juan Basso <juan@cakephp.org>" + eol +
		"Bcc: phpnut@cakephp.org" + eol +
		"X-Mailer: CakePHP Email" + eol +
		"Date: " + date + eol +
		"X-add: " + encoded + eol +
		"Message-ID: <4d9946cf-0a44-4907-88fe-1d0ccbdd56cb@localhost>" + eol +
		"MIME-Version: 1.0" + eol +
		"Content-Type: text/plain; charset=UTF-8" + eol +
		"Content-Transfer-Encoding: 8bit"

	called := false
	tr := mailer.NewMailTransport(map[string]any{"additionalParameters": "-f"})
	tr.SetMailFunc(func(_ context.Context, to, subject, body, headers, params string) error {
		called = true
		if to != "CakePHP <cake@cakephp.org>" {
			t.Errorf("to = %q", to)
		}
		if subject != encoded {
			t.Errorf("subject:\ngot  %q\nwant %q", subject, encoded)
		}
		wantBody := strings.Join([]string{"First Line", "Second Line", ".Third Line", "", ""}, eol)
		if body != wantBody {
			t.Errorf("body:\ngot  %q\nwant %q", body, wantBody)
		}
		if headers != wantHeaders {
			t.Errorf("headers:\ngot:\n%s\nwant:\n%s", headers, wantHeaders)
		}
		if params != "-f" {
			t.Errorf("params = %q", params)
		}
		return nil
	})

	res, err := tr.Send(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("expected mailFunc to be invoked")
	}
	if !strings.Contains(res.Headers, "Subject: ") || !strings.Contains(res.Headers, "To: ") {
		t.Fatalf("expected To and Subject in returned headers:\n%s", res.Headers)
	}
}

// Ports: Mailer/Transport/MailTransportTest::testSendHeadersStripNewlines
func TestMailTransportSendHeadersStripNewlines(t *testing.T) {
	eol := "\r\n"
	date := time.Now().Format(time.RFC1123Z)

	m, _ := mailer.NewMessage()
	_, _ = m.SetFrom("noreply@cakephp.org", "CakePHP Test")
	_, _ = m.SetTo("cake@cakephp.org", "CakePHP")
	m.SetSubject("injected headers")
	_, _ = m.SetMessageID("<abc0123@example.com>")
	_, _ = m.SetHeadersOrdered([]mailer.Header{
		{Key: "X-crlf", Values: []string{"line one\r\nline two"}},
		{Key: "X-lf", Values: []string{"line one\nline two"}},
		{Key: "X-cr", Values: []string{"line one\rline two"}},
		{Key: "Date", Values: []string{date}},
	})
	_, _ = m.SetBody(map[string]string{"text": "First Line\nSecond Line"})

	wantHeaders := "From: CakePHP Test <noreply@cakephp.org>" + eol +
		"X-crlf: line oneline two" + eol +
		"X-lf: line oneline two" + eol +
		"X-cr: line oneline two" + eol +
		"Date: " + date + eol +
		"Message-ID: <abc0123@example.com>" + eol +
		"MIME-Version: 1.0" + eol +
		"Content-Type: text/plain; charset=UTF-8" + eol +
		"Content-Transfer-Encoding: 8bit"

	tr := mailer.NewMailTransport(map[string]any{"additionalParameters": "-f"})
	tr.SetMailFunc(func(_ context.Context, to, subject, body, headers, params string) error {
		if to != "CakePHP <cake@cakephp.org>" || subject != "injected headers" || params != "-f" {
			t.Errorf("unexpected args: to=%q subject=%q params=%q", to, subject, params)
		}
		if headers != wantHeaders {
			t.Errorf("headers:\ngot:\n%s\nwant:\n%s", headers, wantHeaders)
		}
		wantBody := strings.Join([]string{"First Line", "Second Line", "", ""}, eol)
		if body != wantBody {
			t.Errorf("body = %q, want %q", body, wantBody)
		}
		return nil
	})
	res, err := tr.Send(context.Background(), m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Headers, "Subject: ") || !strings.Contains(res.Headers, "To: ") {
		t.Fatalf("missing Subject/To in %s", res.Headers)
	}
}

func setupTransportFactory(t *testing.T) *mailer.TransportFactoryStore {
	t.Helper()
	f := mailer.NewTransportFactoryStore()
	if err := f.SetConfigs(map[string]any{
		"debug":        map[string]any{"className": "Debug"},
		"badClassName": map[string]any{"className": "TestFalse"},
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

// Ports: Mailer/TransportFactoryTest::testGetMissingClassName
func TestTransportFactoryGetMissingClassName(t *testing.T) {
	f := setupTransportFactory(t)
	f.Drop("debug")
	if err := f.SetConfig("debug", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	_, err := f.Get("debug")
	if !errors.Is(err, mailer.ErrInvalidArgument) ||
		!strings.Contains(err.Error(), "Transport config `debug` is invalid, the required `className` option is missing") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Mailer/TransportFactoryTest::testSetConfig
func TestTransportFactorySetConfig(t *testing.T) {
	f := setupTransportFactory(t)
	settings := map[string]any{"className": "Debug", "log": true}
	f.Drop("debug")
	if err := f.SetConfig("debug", settings); err != nil {
		t.Fatal(err)
	}
	got, ok := f.GetConfig("debug")
	if !ok || !reflect.DeepEqual(got, settings) {
		t.Fatalf("got %v (%v), want %v", got, ok, settings)
	}
}

// Ports: Mailer/TransportFactoryTest::testSetConfigMultiple
func TestTransportFactorySetConfigMultiple(t *testing.T) {
	f := setupTransportFactory(t)
	settings := map[string]any{
		"debug": map[string]any{
			"className": "Debug",
			"log":       true,
		},
		"test_smtp": map[string]any{
			"className": "Smtp",
			"username":  "mark",
			"password":  "password",
			"host":      "example.com",
		},
	}
	f.Drop("debug")
	if err := f.SetConfigs(settings); err != nil {
		t.Fatal(err)
	}
	gotDebug, _ := f.GetConfig("debug")
	gotSMTP, _ := f.GetConfig("test_smtp")
	if !reflect.DeepEqual(gotDebug, settings["debug"]) || !reflect.DeepEqual(gotSMTP, settings["test_smtp"]) {
		t.Fatalf("got debug=%v smtp=%v", gotDebug, gotSMTP)
	}
}

// Ports: Mailer/TransportFactoryTest::testSetConfigErrorOnDuplicate
func TestTransportFactorySetConfigErrorOnDuplicate(t *testing.T) {
	f := setupTransportFactory(t)
	err := f.SetConfig("debug", map[string]any{"className": "Debug", "log": true})
	if !errors.Is(err, core.ErrConfigExists) {
		t.Fatalf("expected core.ErrConfigExists, got %v", err)
	}
}

// Ports: Mailer/TransportFactoryTest::testSetConfigInstance
func TestTransportFactorySetConfigInstance(t *testing.T) {
	f := setupTransportFactory(t)
	f.Drop("debug")
	inst := mailer.NewDebugTransport()
	if err := f.SetConfig("debug", inst); err != nil {
		t.Fatal(err)
	}
	got, ok := f.GetConfig("debug")
	if !ok || got["className"] != inst {
		t.Fatalf("got %#v", got)
	}
	loaded, err := f.Get("debug")
	if err != nil || loaded != inst {
		t.Fatalf("Get returned %v, %v", loaded, err)
	}
}

// Ports: Mailer/TransportFactoryTest::testConfigured
func TestTransportFactoryConfigured(t *testing.T) {
	f := setupTransportFactory(t)
	got := f.Configured()
	for _, k := range []string{"debug", "badClassName"} {
		if !slices.Contains(got, k) {
			t.Fatalf("Configured %v missing %q", got, k)
		}
	}
}

// Ports: Mailer/TransportFactoryTest::testDrop
func TestTransportFactoryDrop(t *testing.T) {
	f := setupTransportFactory(t)
	if _, ok := f.GetConfig("debug"); !ok {
		t.Fatal("expected debug config to exist")
	}
	f.Drop("debug")
	if _, ok := f.GetConfig("debug"); ok {
		t.Fatal("expected debug config to be dropped")
	}
}

func TestTransportFactoryDSN(t *testing.T) {
	f := mailer.NewTransportFactoryStore()
	if err := f.SetConfig("dsn_smtp", "smtp://user:secret@smtp.example.com:587?tls=true"); err != nil {
		t.Fatal(err)
	}
	tr, err := f.Get("dsn_smtp")
	if err != nil {
		t.Fatal(err)
	}
	smtp, ok := tr.(*mailer.SmtpTransport)
	if !ok {
		t.Fatalf("expected *SmtpTransport, got %T", tr)
	}
	if smtp.GetConfig("host") != "smtp.example.com" || smtp.GetConfig("username") != "user" {
		t.Fatalf("unexpected DSN smtp config: host=%v user=%v", smtp.GetConfig("host"), smtp.GetConfig("username"))
	}
}

func TestMailHeaderInjectionPrevented(t *testing.T) {
	payloads := []struct {
		name string
		raw  string
	}{
		{name: "bare_lf", raw: "Hello\nBcc: attacker@evil.example"},
		{name: "bare_cr", raw: "Hello\rBcc: attacker@evil.example"},
		{name: "crlf", raw: "Hello\r\nBcc: attacker@evil.example"},
		{name: "folded_crlf_space", raw: "Hello\r\n Bcc: attacker@evil.example"},
		{name: "nul_and_lf", raw: "Hello\x00\nBcc: attacker@evil.example"},
	}

	for _, tc := range payloads {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := mailer.NewMessage()
			if _, err := m.SetFrom("sender@example.com", tc.raw); err != nil {
				t.Fatalf("SetFrom: %v", err)
			}
			if _, err := m.SetTo("victim@example.com", tc.raw); err != nil {
				t.Fatalf("SetTo: %v", err)
			}
			m.SetSubject(tc.raw)
			if _, err := m.SetHeaders(map[string]any{"X-Custom": tc.raw}); err != nil {
				t.Fatalf("SetHeaders: %v", err)
			}
			if _, err := m.SetBodyText("Body text"); err != nil {
				t.Fatalf("SetBodyText: %v", err)
			}

			for _, formatted := range m.FormatAddress([]mailer.Address{{Email: "victim@example.com", Name: tc.raw}}) {
				if strings.ContainsAny(formatted, "\r\n\x00") {
					t.Fatalf("FormatAddress retained control bytes: %q", formatted)
				}
			}
			if encoded := m.EncodeForHeader(tc.raw); strings.ContainsAny(encoded, "\r\n\x00") {
				t.Fatalf("EncodeForHeader retained control bytes: %q", encoded)
			}

			var capturedTo, capturedSubject, capturedHeaders string
			tr := mailer.NewMailTransport()
			tr.SetMailFunc(func(_ context.Context, to, subject, _, headers, _ string) error {
				capturedTo = to
				capturedSubject = subject
				capturedHeaders = headers
				return nil
			})
			res, err := tr.Send(context.Background(), m)
			if err != nil {
				t.Fatalf("MailTransport.Send: %v", err)
			}
			for _, field := range []string{capturedTo, capturedSubject} {
				if strings.ContainsAny(field, "\r\n\x00") {
					t.Fatalf("MailFunc field contains control bytes: %q", field)
				}
			}
			for _, combined := range []string{capturedHeaders, res.Headers} {
				if strings.Contains(combined, "\x00") {
					t.Fatalf("headers contain NUL byte: %q", combined)
				}
				for line := range strings.SplitSeq(combined, "\r\n") {
					if strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "bcc:") {
						t.Fatalf("injected Bcc header line found: %q\nin:\n%s", line, combined)
					}
					if strings.ContainsAny(line, "\r\n") {
						t.Fatalf("bare CR/LF inside header line %q", line)
					}
				}
			}

			dbgRes, err := mailer.NewDebugTransport().Send(context.Background(), m)
			if err != nil {
				t.Fatalf("DebugTransport.Send: %v", err)
			}
			for line := range strings.SplitSeq(dbgRes.Headers, "\r\n") {
				if strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "bcc:") {
					t.Fatalf("DebugTransport injected Bcc line: %q", line)
				}
				if strings.ContainsAny(line, "\r\n\x00") {
					t.Fatalf("DebugTransport header line contains control bytes: %q", line)
				}
			}
		})
	}

	m, _ := mailer.NewMessage()
	m.SetEmailPattern(mailer.StringPtr("/.*/"))
	if _, err := m.SetTo("victim@example.com\nBcc: evil@example.com"); !errors.Is(err, mailer.ErrInvalidArgument) {
		t.Fatalf("expected invalid email error on newline in email, got %v", err)
	}
	if _, err := m.SetMessageID("<id@example.com\rBcc: evil@example.com>"); !errors.Is(err, mailer.ErrInvalidArgument) {
		t.Fatalf("expected invalid Message-ID error on bare CR, got %v", err)
	}
}
