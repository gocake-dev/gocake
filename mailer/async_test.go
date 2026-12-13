package mailer_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/mailer"
)

func openAsyncMailerDB(t *testing.T, dsn string) *database.Connection {
	t.Helper()
	conn := dbtest.Open(t, dsn)
	if err := jobs.EnsureSchema(context.Background(), conn); err != nil {
		t.Fatalf("jobs.EnsureSchema: %v", err)
	}
	return conn
}

func openRawSQLDB(t *testing.T, conn *database.Connection) *sql.DB {
	t.Helper()
	connector, err := conn.Driver().Connector()
	if err != nil {
		t.Fatalf("conn.Driver().Connector(): %v", err)
	}
	db := sql.OpenDB(connector)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func decodeBase64Clean(t *testing.T, s string) []byte {
	t.Helper()
	clean := strings.NewReplacer("\r", "", "\n", "").Replace(s)
	out, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		t.Fatalf("base64 decode %q: %v", s, err)
	}
	return out
}

func buildAsyncRichMessage(t *testing.T, dir string) (*mailer.Message, []byte, []byte, []byte) {
	t.Helper()
	diskBytes := []byte("Invoice #42\nTotal: $99.00\n")
	diskPath := filepath.Join(dir, "invoice.txt")
	if err := os.WriteFile(diskPath, diskBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	rawBytes := []byte("col1,col2\nalpha,42\n")
	inlineBytes := []byte("PNG-INLINE-LOGO-BYTES")

	msg, err := mailer.NewMessage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := msg.SetFrom("noreply@example.com", "GoCake"); err != nil {
		t.Fatal(err)
	}
	if _, err := msg.SetToAddresses(
		mailer.Address{Email: "alice@example.com", Name: "Alice"},
		mailer.Address{Email: "bob@example.com", Name: "Bob"},
	); err != nil {
		t.Fatal(err)
	}
	if _, err := msg.SetCc("carol@example.com", "Carol"); err != nil {
		t.Fatal(err)
	}
	if _, err := msg.SetBcc("audit@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := msg.SetReplyTo("support@example.com", "Support"); err != nil {
		t.Fatal(err)
	}
	msg.SetSubject("Order #42 — Confirmed (café)")
	if _, err := msg.SetHeadersOrdered([]mailer.Header{
		{Key: "X-Order-ID", Values: []string{"42"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := msg.SetEmailFormat(mailer.MessageBoth); err != nil {
		t.Fatal(err)
	}
	if _, err := msg.SetBody(map[string]string{
		mailer.MessageText: "Order #42 is confirmed.",
		mailer.MessageHTML: "<p>Order <strong>#42</strong> is confirmed.</p>",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := msg.SetAttachments(
		mailer.Attachment{File: diskPath, Mimetype: "text/plain"},
		mailer.Attachment{Name: "summary.csv", RawData: rawBytes, Mimetype: "text/csv"},
		mailer.Attachment{Name: "logo.png", RawData: inlineBytes, Mimetype: "image/png", ContentID: "logo-cid"},
	); err != nil {
		t.Fatal(err)
	}
	return msg, diskBytes, rawBytes, inlineBytes
}

func TestDeliverLaterTxRollbackAndCommit(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openAsyncMailerDB(t, dsn)
		rawDB := openRawSQLDB(t, conn)

		mem := mailer.NewMemoryTransport()
		reg := jobs.NewRegistry()
		mailer.RegisterJob(reg, mem)

		queue := jobs.NewQueue(conn)
		worker := jobs.NewWorker(conn, reg)

		dir := t.TempDir()
		msg, diskBytes, rawBytes, inlineBytes := buildAsyncRichMessage(t, dir)

		// 1. Rollback: no job persisted and MemoryTransport receives 0 emails.
		txRollback, err := rawDB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		rolledBackID, err := mailer.DeliverLaterTx(ctx, queue, txRollback, msg)
		if err != nil {
			_ = txRollback.Rollback()
			t.Fatalf("DeliverLaterTx rollback setup: %v", err)
		}
		if rolledBackID <= 0 {
			_ = txRollback.Rollback()
			t.Fatalf("expected positive job ID, got %d", rolledBackID)
		}
		if err := txRollback.Rollback(); err != nil {
			t.Fatal(err)
		}

		if _, err := queue.Get(ctx, rolledBackID); !errors.Is(err, jobs.ErrJobNotFound) {
			t.Fatalf("expected rolled-back job %d not to exist, got err=%v", rolledBackID, err)
		}
		processed, err := worker.ProcessAll(ctx)
		if err != nil || processed != 0 {
			t.Fatalf("ProcessAll after rollback = (%d, %v), want (0, nil)", processed, err)
		}
		mem.AssertNotSent(t)
		mem.AssertCount(t, 0)

		// 2. Connection.Transactional rollback also cancels DeliverLater.
		sentinel := errors.New("abort tx")
		var txCtxID int64
		err = conn.Transactional(ctx, func(txCtx context.Context) error {
			var enqErr error
			txCtxID, enqErr = mailer.DeliverLater(txCtx, queue, msg)
			if enqErr != nil {
				return enqErr
			}
			return sentinel
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("Transactional err = %v, want sentinel", err)
		}
		if _, err := queue.Get(ctx, txCtxID); !errors.Is(err, jobs.ErrJobNotFound) {
			t.Fatalf("expected Transactional rolled-back job %d not to exist, got %v", txCtxID, err)
		}
		mem.AssertNotSent(t)

		// 3. Commit: job is processed and MemoryTransport receives exact message.
		txCommit, err := rawDB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		committedID, err := mailer.DeliverLaterTx(ctx, queue, txCommit, msg, jobs.WithPriority(5))
		if err != nil {
			_ = txCommit.Rollback()
			t.Fatalf("DeliverLaterTx commit: %v", err)
		}
		if err := txCommit.Commit(); err != nil {
			t.Fatal(err)
		}

		// Delete original file on disk before worker runs to verify payload embedded attachment bytes.
		if err := os.Remove(filepath.Join(dir, "invoice.txt")); err != nil {
			t.Fatal(err)
		}

		processed, err = worker.ProcessAll(ctx)
		if err != nil || processed != 1 {
			t.Fatalf("ProcessAll after commit = (%d, %v), want (1, nil)", processed, err)
		}

		job, err := queue.Get(ctx, committedID)
		if err != nil {
			t.Fatal(err)
		}
		if job.Kind != mailer.SendJobKind || job.State != jobs.StateCompleted || job.Attempt != 1 {
			t.Fatalf("unexpected job state: %+v", job)
		}

		mem.AssertCount(t, 1)
		got := mem.Last()
		if got == nil {
			t.Fatal("expected captured message, got nil")
		}
		if !reflect.DeepEqual(got.GetFrom(), map[string]string{"noreply@example.com": "GoCake"}) {
			t.Fatalf("From = %v", got.GetFrom())
		}
		if !reflect.DeepEqual(got.GetTo(), map[string]string{
			"alice@example.com": "Alice",
			"bob@example.com":   "Bob",
		}) {
			t.Fatalf("To = %v", got.GetTo())
		}
		if !reflect.DeepEqual(got.GetCc(), map[string]string{"carol@example.com": "Carol"}) {
			t.Fatalf("Cc = %v", got.GetCc())
		}
		if !reflect.DeepEqual(got.GetBcc(), map[string]string{"audit@example.com": "audit@example.com"}) {
			t.Fatalf("Bcc = %v", got.GetBcc())
		}
		if !reflect.DeepEqual(got.GetReplyTo(), map[string]string{"support@example.com": "Support"}) {
			t.Fatalf("ReplyTo = %v", got.GetReplyTo())
		}
		if got.GetOriginalSubject() != "Order #42 — Confirmed (café)" {
			t.Fatalf("OriginalSubject = %q", got.GetOriginalSubject())
		}
		if got.GetEmailFormat() != mailer.MessageBoth {
			t.Fatalf("EmailFormat = %q, want %q", got.GetEmailFormat(), mailer.MessageBoth)
		}
		if got.GetBodyText() != "Order #42 is confirmed." {
			t.Fatalf("BodyText = %q", got.GetBodyText())
		}
		if got.GetBodyHtml() != "<p>Order <strong>#42</strong> is confirmed.</p>" {
			t.Fatalf("BodyHtml = %q", got.GetBodyHtml())
		}
		if hdrs := got.GetHeaders(); hdrs["X-Order-ID"] != "42" {
			t.Fatalf("X-Order-ID = %#v", hdrs["X-Order-ID"])
		}

		atts := got.GetAttachments()
		if len(atts) != 3 {
			t.Fatalf("len(Attachments) = %d, want 3", len(atts))
		}
		if !bytes.Equal(decodeBase64Clean(t, atts["invoice.txt"].Data), diskBytes) || atts["invoice.txt"].Mimetype != "text/plain" {
			t.Fatalf("invoice.txt mismatch: %+v", atts["invoice.txt"])
		}
		if !bytes.Equal(decodeBase64Clean(t, atts["summary.csv"].Data), rawBytes) || atts["summary.csv"].Mimetype != "text/csv" {
			t.Fatalf("summary.csv mismatch: %+v", atts["summary.csv"])
		}
		if !bytes.Equal(decodeBase64Clean(t, atts["logo.png"].Data), inlineBytes) ||
			atts["logo.png"].Mimetype != "image/png" ||
			atts["logo.png"].ContentID != "logo-cid" {
			t.Fatalf("logo.png mismatch: %+v", atts["logo.png"])
		}
	})
}

func TestDeliverLaterHTTPRetryClassification(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openAsyncMailerDB(t, dsn)

		var statusCode atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			code := int(statusCode.Load())
			w.WriteHeader(code)
			if code >= 200 && code < 300 {
				_, _ = w.Write([]byte(`{"id":"re_ok"}`))
				return
			}
			_, _ = fmt.Fprintf(w, `{"status":%d}`, code)
		}))
		defer srv.Close()

		tr := mailer.NewResendTransport(map[string]any{
			"apiKey":  "re_test_key",
			"baseUrl": srv.URL,
		})

		reg := jobs.NewRegistry()
		mailer.RegisterJob(reg, tr)

		queue := jobs.NewQueue(conn)
		worker := jobs.NewWorker(conn, reg,
			jobs.WithBaseBackoff(0),
			jobs.WithBackoffJitter(0),
		)

		newMsg := func(to string) *mailer.Message {
			m, err := mailer.NewMessage()
			if err != nil {
				t.Fatal(err)
			}
			_, _ = m.SetFrom("noreply@example.com")
			_, _ = m.SetTo(to)
			m.SetSubject("Async HTTP Test")
			_, _ = m.SetBodyText("Body")
			return m
		}

		// 1. Permanent 4xx (422) -> jobs.Discard -> state='dead' after 1 attempt (even with MaxAttempts=5).
		statusCode.Store(http.StatusUnprocessableEntity)
		deadID, err := mailer.DeliverLater(ctx, queue, newMsg("bad@example.com"), jobs.WithMaxAttempts(5))
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := worker.ProcessOne(ctx); err != nil || !ok {
			t.Fatalf("ProcessOne 422 = (%v, %v)", ok, err)
		}
		deadJob, err := queue.Get(ctx, deadID)
		if err != nil {
			t.Fatal(err)
		}
		if deadJob.State != jobs.StateDead || deadJob.Attempt != 1 {
			t.Fatalf("4xx job = %+v, want state=dead attempt=1", deadJob)
		}
		if !strings.Contains(deadJob.LastError, "HTTP 422") {
			t.Fatalf("4xx LastError = %q", deadJob.LastError)
		}
		if ok, err := worker.ProcessOne(ctx); err != nil || ok {
			t.Fatalf("expected no retryable job after Discard, got (%v, %v)", ok, err)
		}

		// 2. Transient 429 -> state='retryable', then recovers to 'completed' on 200 OK.
		statusCode.Store(http.StatusTooManyRequests)
		rateLimitedID, err := mailer.DeliverLater(ctx, queue, newMsg("rl@example.com"), jobs.WithMaxAttempts(3))
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := worker.ProcessOne(ctx); err != nil || !ok {
			t.Fatalf("ProcessOne 429 = (%v, %v)", ok, err)
		}
		rlJob, err := queue.Get(ctx, rateLimitedID)
		if err != nil {
			t.Fatal(err)
		}
		if rlJob.State != jobs.StateRetryable || rlJob.Attempt != 1 {
			t.Fatalf("429 job = %+v, want state=retryable attempt=1", rlJob)
		}

		statusCode.Store(http.StatusOK)
		if ok, err := worker.ProcessOne(ctx); err != nil || !ok {
			t.Fatalf("ProcessOne 429 recovery = (%v, %v)", ok, err)
		}
		rlJob, err = queue.Get(ctx, rateLimitedID)
		if err != nil {
			t.Fatal(err)
		}
		if rlJob.State != jobs.StateCompleted || rlJob.Attempt != 2 {
			t.Fatalf("429 recovered job = %+v, want state=completed attempt=2", rlJob)
		}

		// 3. Transient 5xx (503) -> state='retryable', then recovers on 200 OK.
		statusCode.Store(http.StatusServiceUnavailable)
		serverErrID, err := mailer.DeliverLater(ctx, queue, newMsg("srv@example.com"), jobs.WithMaxAttempts(3))
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := worker.ProcessOne(ctx); err != nil || !ok {
			t.Fatalf("ProcessOne 503 = (%v, %v)", ok, err)
		}
		srvJob, err := queue.Get(ctx, serverErrID)
		if err != nil {
			t.Fatal(err)
		}
		if srvJob.State != jobs.StateRetryable || srvJob.Attempt != 1 {
			t.Fatalf("503 job = %+v, want state=retryable attempt=1", srvJob)
		}

		statusCode.Store(http.StatusOK)
		if ok, err := worker.ProcessOne(ctx); err != nil || !ok {
			t.Fatalf("ProcessOne 503 recovery = (%v, %v)", ok, err)
		}
		srvJob, err = queue.Get(ctx, serverErrID)
		if err != nil {
			t.Fatal(err)
		}
		if srvJob.State != jobs.StateCompleted || srvJob.Attempt != 2 {
			t.Fatalf("503 recovered job = %+v, want state=completed attempt=2", srvJob)
		}
	})
}

func TestMailerDeliverLaterAndTemplateRendering(t *testing.T) {
	ctx := context.Background()
	conn := openAsyncMailerDB(t, testdb.New(t, "sqlite"))
	rawDB := openRawSQLDB(t, conn)

	mem := mailer.NewMemoryTransport()
	reg := jobs.NewRegistry()
	mailer.RegisterJob(reg, mem)

	queue := jobs.NewQueue(conn)
	worker := jobs.NewWorker(conn, reg)

	// Configure a Mailer with templates and no transport (worker owns transport).
	m, err := mailer.New()
	if err != nil {
		t.Fatal(err)
	}
	m.GetRenderer().SetTemplateFS(fstest.MapFS{
		"email/text/welcome.html":        &fstest.MapFile{Data: []byte("Hello {{.name}}!")},
		"email/html/welcome.html":        &fstest.MapFile{Data: []byte("<p>Hello <b>{{.name}}</b>!</p>")},
		"layout/email/text/default.html": &fstest.MapFile{Data: []byte(`{{fetch "content"}}`)},
		"layout/email/html/default.html": &fstest.MapFile{Data: []byte(`<html><body>{{fetch "content"}}</body></html>`)},
	})
	if _, err := m.SetFrom("noreply@example.com", "GoCake"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetEmailFormat(mailer.MessageBoth); err != nil {
		t.Fatal(err)
	}
	m.ViewBuilder().SetTemplate("welcome")

	// Render first user via (*Mailer).DeliverLater(ctx, queue, nil).
	if _, err := m.SetTo("ada@example.com", "Ada"); err != nil {
		t.Fatal(err)
	}
	m.SetSubject("Welcome Ada").SetViewVar("name", "Ada")
	if _, err := m.DeliverLater(ctx, queue, nil); err != nil {
		t.Fatalf("DeliverLater #1: %v", err)
	}

	// Reusing Mailer with updated view vars renders freshly (DeliverLater does not mutate m.message).
	if _, err := m.SetTo("grace@example.com", "Grace"); err != nil {
		t.Fatal(err)
	}
	m.SetSubject("Welcome Grace").SetViewVar("name", "Grace")
	tx, err := rawDB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DeliverLaterTx(ctx, queue, tx, nil); err != nil {
		_ = tx.Rollback()
		t.Fatalf("DeliverLaterTx #2: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	// Passing a pre-built *Message to (*Mailer).DeliverLater uses that built message.
	built, err := mailer.NewMessage()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = built.SetFrom("custom@example.com")
	_, _ = built.SetTo("linus@example.com")
	built.SetSubject("Direct built message")
	_, _ = built.SetBodyText("Direct body")
	if _, err := m.DeliverLater(ctx, queue, built); err != nil {
		t.Fatalf("DeliverLater built: %v", err)
	}

	// Mailer without a template preserves explicit SetBodyText without overwriting.
	plainMailer, err := mailer.New()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = plainMailer.SetFrom("noreply@example.com")
	_, _ = plainMailer.SetTo("plain@example.com")
	plainMailer.SetSubject("Plain body")
	if _, err := plainMailer.SetBodyText("Keep this exact body"); err != nil {
		t.Fatal(err)
	}
	if _, err := plainMailer.DeliverLater(ctx, queue, nil); err != nil {
		t.Fatalf("DeliverLater plain: %v", err)
	}

	n, err := worker.ProcessAll(ctx)
	if err != nil || n != 4 {
		t.Fatalf("ProcessAll = (%d, %v), want (4, nil)", n, err)
	}

	msgs := mem.Messages()
	if len(msgs) != 4 {
		t.Fatalf("captured %d messages, want 4", len(msgs))
	}
	if msgs[0].GetBodyText() != "Hello Ada!" || !strings.Contains(msgs[0].GetBodyHtml(), "<p>Hello <b>Ada</b>!</p>") {
		t.Fatalf("msg[0] unexpected bodies: text=%q html=%q", msgs[0].GetBodyText(), msgs[0].GetBodyHtml())
	}
	if msgs[1].GetBodyText() != "Hello Grace!" || !strings.Contains(msgs[1].GetBodyHtml(), "<p>Hello <b>Grace</b>!</p>") {
		t.Fatalf("msg[1] unexpected bodies: text=%q html=%q", msgs[1].GetBodyText(), msgs[1].GetBodyHtml())
	}
	if _, ok := msgs[2].GetTo()["linus@example.com"]; !ok || msgs[2].GetBodyText() != "Direct body" {
		t.Fatalf("msg[2] unexpected: to=%v text=%q", msgs[2].GetTo(), msgs[2].GetBodyText())
	}
	if msgs[3].GetBodyText() != "Keep this exact body" {
		t.Fatalf("msg[3] text=%q, want 'Keep this exact body'", msgs[3].GetBodyText())
	}
}

func TestRegisterJobTransportResolution(t *testing.T) {
	t.Cleanup(func() {
		mailer.DefaultTransportFactory.Reset()
		mailer.ResetConfig()
	})
	ctx := context.Background()
	conn := openAsyncMailerDB(t, testdb.New(t, "sqlite"))
	queue := jobs.NewQueue(conn)

	buildMsg := func(to string) *mailer.Message {
		m, _ := mailer.NewMessage()
		_, _ = m.SetFrom("noreply@example.com")
		_, _ = m.SetTo(to)
		m.SetSubject("Routing test")
		_, _ = m.SetBodyText("Hello " + to)
		return m
	}

	// 1. WithTransportResolver routes based on TransportName and falls back to default transport.
	memDefault := mailer.NewMemoryTransport()
	memBulk := mailer.NewMemoryTransport()
	reg1 := jobs.NewRegistry()
	mailer.RegisterJob(reg1, memDefault, mailer.WithTransportResolver(func(name string) (mailer.Transport, error) {
		switch name {
		case "bulk":
			return memBulk, nil
		default:
			return nil, fmt.Errorf("%w: unknown transport %q", mailer.ErrInvalidArgument, name)
		}
	}))

	if _, err := queue.Enqueue(ctx, mailer.SendJobKind, mailer.SendJobPayload{Message: buildMsg("default@example.com")}, jobs.WithQueue("q1")); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Enqueue(ctx, mailer.SendJobKind, mailer.SendJobPayload{Message: buildMsg("bulk@example.com"), TransportName: "bulk"}, jobs.WithQueue("q1")); err != nil {
		t.Fatal(err)
	}
	badResolverID, err := queue.Enqueue(ctx, mailer.SendJobKind, mailer.SendJobPayload{Message: buildMsg("bad@example.com"), TransportName: "missing"}, jobs.WithQueue("q1"))
	if err != nil {
		t.Fatal(err)
	}

	w1 := jobs.NewWorker(conn, reg1, jobs.WithWorkerQueue("q1"))
	if n, err := w1.ProcessAll(ctx); err != nil || n != 3 {
		t.Fatalf("w1.ProcessAll = (%d, %v), want (3, nil)", n, err)
	}
	memDefault.AssertCount(t, 1)
	memDefault.AssertSentTo(t, "default@example.com")
	memBulk.AssertCount(t, 1)
	memBulk.AssertSentTo(t, "bulk@example.com")
	if j, err := queue.Get(ctx, badResolverID); err != nil || j.State != jobs.StateDead {
		t.Fatalf("bad resolver job = %+v, err=%v; want dead", j, err)
	}

	// 2. WithTransportRegistry resolves loaded transports and Mailer.SetTransport("reg_tx") propagates TransportName.
	memRegistry := mailer.NewMemoryTransport()
	trReg := mailer.NewTransportRegistry()
	if _, err := trReg.Load("transactional", memRegistry); err != nil {
		t.Fatal(err)
	}
	// Register named transport on DefaultTransportFactory so Mailer.SetTransport("transactional") succeeds on enqueue side.
	if err := mailer.SetTransportConfig("transactional", mailer.NewDebugTransport()); err != nil {
		t.Fatal(err)
	}
	m, err := mailer.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetTransport("transactional"); err != nil {
		t.Fatal(err)
	}
	_, _ = m.SetFrom("tx@example.com")
	_, _ = m.SetTo("rcpt@example.com")
	m.SetSubject("Via registry")
	_, _ = m.SetBodyText("Registry route")
	if _, err := m.DeliverLater(ctx, queue, nil, jobs.WithQueue("q2")); err != nil {
		t.Fatal(err)
	}

	reg2 := jobs.NewRegistry()
	mailer.RegisterJob(reg2, nil, mailer.WithTransportRegistry(trReg))
	w2 := jobs.NewWorker(conn, reg2, jobs.WithWorkerQueue("q2"))
	if n, err := w2.ProcessAll(ctx); err != nil || n != 1 {
		t.Fatalf("w2.ProcessAll = (%d, %v), want (1, nil)", n, err)
	}
	memRegistry.AssertCount(t, 1)
	memRegistry.AssertSentTo(t, "rcpt@example.com")

	// 3. Profile override applies profile's transport and unset defaults without overwriting message fields.
	memSupport := mailer.NewMemoryTransport()
	if err := mailer.SetTransportConfig("support_mem", memSupport); err != nil {
		t.Fatal(err)
	}
	if err := mailer.SetConfig("support", map[string]any{
		"from":      "support@example.com",
		"replyTo":   "help@example.com",
		"transport": "support_mem",
	}); err != nil {
		t.Fatal(err)
	}

	// Message with no From receives profile's From + ReplyTo, while preserving its To & Subject.
	partialMsg, _ := mailer.NewMessage()
	_, _ = partialMsg.SetTo("customer@example.com")
	partialMsg.SetSubject("Ticket #99")
	_, _ = partialMsg.SetBodyText("Help needed")
	if _, err := queue.Enqueue(ctx, mailer.SendJobKind, mailer.SendJobPayload{
		Message: partialMsg,
		Profile: "support",
	}, jobs.WithQueue("q3")); err != nil {
		t.Fatal(err)
	}

	// Message with explicit From keeps its From instead of profile's From.
	overrideMsg := buildMsg("vip@example.com")
	if _, err := overrideMsg.SetFrom("vip-desk@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Enqueue(ctx, mailer.SendJobKind, mailer.SendJobPayload{
		Message: overrideMsg,
		Profile: "support",
	}, jobs.WithQueue("q3")); err != nil {
		t.Fatal(err)
	}

	// Mailer created with profile "support" and then overridden with SetTransport(memOverride) uses worker fallback.
	memOverride := mailer.NewMemoryTransport()
	profMailer, err := mailer.New("support")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profMailer.SetTransport(memOverride); err != nil {
		t.Fatal(err)
	}
	_, _ = profMailer.SetTo("overridden@example.com")
	profMailer.SetSubject("Overridden")
	_, _ = profMailer.SetBodyText("Uses worker fallback")
	if _, err := profMailer.DeliverLater(ctx, queue, nil, jobs.WithQueue("q3")); err != nil {
		t.Fatal(err)
	}

	reg3 := jobs.NewRegistry()
	mailer.RegisterJob(reg3, memOverride)
	w3 := jobs.NewWorker(conn, reg3, jobs.WithWorkerQueue("q3"))
	if n, err := w3.ProcessAll(ctx); err != nil || n != 3 {
		t.Fatalf("w3.ProcessAll = (%d, %v), want (3, nil)", n, err)
	}
	memSupport.AssertCount(t, 2)
	supportMsgs := memSupport.Messages()
	if _, ok := supportMsgs[0].GetFrom()["support@example.com"]; !ok {
		t.Fatalf("expected profile From on partialMsg, got %v", supportMsgs[0].GetFrom())
	}
	if _, ok := supportMsgs[0].GetReplyTo()["help@example.com"]; !ok {
		t.Fatalf("expected profile ReplyTo on partialMsg, got %v", supportMsgs[0].GetReplyTo())
	}
	if _, ok := supportMsgs[1].GetFrom()["vip-desk@example.com"]; !ok {
		t.Fatalf("expected explicit From preserved on overrideMsg, got %v", supportMsgs[1].GetFrom())
	}
	memOverride.AssertCount(t, 1)
	memOverride.AssertSentTo(t, "overridden@example.com")

	// 4. WithTransportFactory resolves configured transports from a custom TransportFactoryStore.
	memFactory := mailer.NewMemoryTransport()
	store := mailer.NewTransportFactoryStore()
	if err := store.SetConfig("custom_store", memFactory); err != nil {
		t.Fatal(err)
	}
	reg4 := jobs.NewRegistry()
	mailer.RegisterJob(reg4, nil, mailer.WithTransportFactory(store))
	if _, err := queue.Enqueue(ctx, mailer.SendJobKind, mailer.SendJobPayload{
		Message:       buildMsg("store@example.com"),
		TransportName: "custom_store",
	}, jobs.WithQueue("q4")); err != nil {
		t.Fatal(err)
	}
	w4 := jobs.NewWorker(conn, reg4, jobs.WithWorkerQueue("q4"))
	if n, err := w4.ProcessAll(ctx); err != nil || n != 1 {
		t.Fatalf("w4.ProcessAll = (%d, %v), want (1, nil)", n, err)
	}
	memFactory.AssertCount(t, 1)
	memFactory.AssertSentTo(t, "store@example.com")
}

func TestDeliverLaterValidationAndPermanentErrors(t *testing.T) {
	ctx := context.Background()
	conn := openAsyncMailerDB(t, testdb.New(t, "sqlite"))
	queue := jobs.NewQueue(conn)

	msg, _ := mailer.NewMessage()
	_, _ = msg.SetFrom("noreply@example.com")
	_, _ = msg.SetTo("ada@example.com")

	if _, err := mailer.DeliverLater(ctx, nil, msg); !errors.Is(err, jobs.ErrNilConnection) {
		t.Fatalf("DeliverLater nil queue = %v, want ErrNilConnection", err)
	}
	if _, err := mailer.DeliverLater(ctx, queue, nil); !errors.Is(err, mailer.ErrInvalidArgument) {
		t.Fatalf("DeliverLater nil msg = %v, want ErrInvalidArgument", err)
	}
	if _, err := mailer.DeliverLaterTx(ctx, queue, nil, msg); !errors.Is(err, jobs.ErrNilTransaction) {
		t.Fatalf("DeliverLaterTx nil tx = %v, want ErrNilTransaction", err)
	}
	var nilMailer *mailer.Mailer
	if _, err := nilMailer.DeliverLater(ctx, queue, nil); !errors.Is(err, mailer.ErrInvalidArgument) {
		t.Fatalf("nil Mailer.DeliverLater = %v, want ErrInvalidArgument", err)
	}

	// Permanent handler failures go straight to 'dead' after 1 attempt.
	reg := jobs.NewRegistry()
	mailer.RegisterJob(reg, nil) // no default transport
	worker := jobs.NewWorker(conn, reg, jobs.WithBaseBackoff(0), jobs.WithBackoffJitter(0))

	nilPayloadID, err := queue.Enqueue(ctx, mailer.SendJobKind, mailer.SendJobPayload{Message: nil}, jobs.WithMaxAttempts(3))
	if err != nil {
		t.Fatal(err)
	}
	missingTransportID, err := mailer.DeliverLater(ctx, queue, msg, jobs.WithMaxAttempts(3))
	if err != nil {
		t.Fatal(err)
	}
	unknownProfileID, err := queue.Enqueue(ctx, mailer.SendJobKind, mailer.SendJobPayload{
		Message: msg,
		Profile: "nonexistent",
	}, jobs.WithMaxAttempts(3))
	if err != nil {
		t.Fatal(err)
	}

	n, err := worker.ProcessAll(ctx)
	if err != nil || n != 3 {
		t.Fatalf("ProcessAll = (%d, %v), want (3, nil)", n, err)
	}
	for _, id := range []int64{nilPayloadID, missingTransportID, unknownProfileID} {
		j, err := queue.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if j.State != jobs.StateDead || j.Attempt != 1 {
			t.Fatalf("job %d = %+v, want state=dead attempt=1", id, j)
		}
	}

	// ErrNoRecipient via MailTransport is discarded; transient network error retries.
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := srv.URL
	srv.Close()

	regMail := jobs.NewRegistry()
	mailer.RegisterJob(regMail, mailer.NewMailTransport())
	wMail := jobs.NewWorker(conn, regMail, jobs.WithWorkerQueue("q-rcpt"))
	noRcptMsg, _ := mailer.NewMessage()
	noRcptID, err := mailer.DeliverLater(ctx, queue, noRcptMsg, jobs.WithQueue("q-rcpt"), jobs.WithMaxAttempts(3))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wMail.ProcessOne(ctx); err != nil {
		t.Fatal(err)
	}
	if j, err := queue.Get(ctx, noRcptID); err != nil || j.State != jobs.StateDead || j.Attempt != 1 {
		t.Fatalf("noRcpt job = %+v, err=%v; want dead/1", j, err)
	}

	regNet := jobs.NewRegistry()
	mailer.RegisterJob(regNet, mailer.NewResendTransport(map[string]any{
		"apiKey":  "re_test",
		"baseUrl": closedURL,
	}))
	wNet := jobs.NewWorker(conn, regNet, jobs.WithWorkerQueue("q-net"))
	netID, err := mailer.DeliverLater(ctx, queue, msg, jobs.WithQueue("q-net"), jobs.WithMaxAttempts(3))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wNet.ProcessOne(ctx); err != nil {
		t.Fatal(err)
	}
	if j, err := queue.Get(ctx, netID); err != nil || j.State != jobs.StateRetryable || j.Attempt != 1 {
		t.Fatalf("network error job = %+v, err=%v; want retryable/1", j, err)
	}
}

func TestDeliverLaterConcurrentWorkerRace(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openAsyncMailerDB(t, dsn)

		mem := mailer.NewMemoryTransport()
		reg := jobs.NewRegistry()
		mailer.RegisterJob(reg, mem)

		queue := jobs.NewQueue(conn)
		worker := jobs.NewWorker(conn, reg,
			jobs.WithConcurrency(4),
			jobs.WithBatchSize(5),
			jobs.WithPollInterval(10*time.Millisecond),
		)

		const total = 12
		var wg sync.WaitGroup
		errs := make(chan error, total)
		for i := range total {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				msg, err := mailer.NewMessage()
				if err != nil {
					errs <- err
					return
				}
				_, _ = msg.SetFrom("noreply@example.com")
				_, _ = msg.SetTo(fmt.Sprintf("user-%d@example.com", idx))
				msg.SetSubject(fmt.Sprintf("Job %d", idx))
				_, _ = msg.SetBodyText(fmt.Sprintf("Body %d", idx))
				if _, err := mailer.DeliverLater(ctx, queue, msg); err != nil {
					errs <- err
				}
			}(i)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatal(err)
		}

		runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		runDone := make(chan error, 1)
		go func() {
			runDone <- worker.Run(runCtx)
		}()

		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if mem.Count() == total {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel()
		if err := <-runDone; err != nil {
			t.Fatalf("worker.Run: %v", err)
		}
		mem.AssertCount(t, total)
	})
}

func TestDeliverLaterFailsFastOnMissingOrOversizedAttachment(t *testing.T) {
	ctx := context.Background()
	conn := openAsyncMailerDB(t, "sqlite:///"+t.TempDir()+"/att_fail.sqlite")
	queue := jobs.NewQueue(conn)

	// 1. Deleted attachment file causes DeliverLater to fail fast without enqueuing a broken job.
	dir := t.TempDir()
	path := filepath.Join(dir, "temp.txt")
	if err := os.WriteFile(path, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	msgMissing, err := mailer.NewMessage()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = msgMissing.SetFrom("noreply@example.com")
	_, _ = msgMissing.SetTo("alice@example.com")
	msgMissing.SetSubject("Missing attachment")
	_, _ = msgMissing.SetBodyText("body")
	if _, err := msgMissing.SetAttachments(mailer.Attachment{File: path}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := mailer.DeliverLater(ctx, queue, msgMissing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("DeliverLater missing file = %v, want os.ErrNotExist", err)
	}

	// 2. Oversized attachment fails fast with ErrAttachmentTooLarge.
	msgBig, err := mailer.NewMessage()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = msgBig.SetFrom("noreply@example.com")
	_, _ = msgBig.SetTo("alice@example.com")
	msgBig.SetSubject("Oversized attachment")
	_, _ = msgBig.SetBodyText("body")
	msgBig.SetMaxAttachmentBytes(32)
	if _, err := msgBig.SetAttachments(mailer.Attachment{
		Uploaded: mailer.NewUploadedBytes(bytes.Repeat([]byte("A"), 33), "too-big.bin", "application/octet-stream"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := mailer.DeliverLater(ctx, queue, msgBig); !errors.Is(err, mailer.ErrAttachmentTooLarge) {
		t.Fatalf("DeliverLater oversized attachment = %v, want ErrAttachmentTooLarge", err)
	}

	// Confirm zero jobs were enqueued on either failure.
	rows, err := conn.Query(ctx, "SELECT COUNT(*) FROM "+conn.QuoteIdentifier(jobs.DefaultTable))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var count int
	if rows.Next() {
		if err := rows.Scan(&count); err != nil {
			t.Fatal(err)
		}
	}
	if count != 0 {
		t.Fatalf("jobs count = %d, want 0", count)
	}
}
