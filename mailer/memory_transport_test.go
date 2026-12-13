package mailer_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/gocake-dev/gocake/mailer"
)

type spyTestingT struct {
	errors []string
}

func (s *spyTestingT) Helper() {}

func (s *spyTestingT) Errorf(format string, args ...any) {
	s.errors = append(s.errors, fmt.Sprintf(format, args...))
}

func (s *spyTestingT) reset() {
	s.errors = nil
}

func (s *spyTestingT) requireFailure(t *testing.T, substr string) {
	t.Helper()
	if len(s.errors) == 0 {
		t.Fatalf("expected assertion failure containing %q, but passed", substr)
	}
	joined := strings.Join(s.errors, "\n")
	if substr != "" && !strings.Contains(joined, substr) {
		t.Fatalf("failure %q does not contain %q", joined, substr)
	}
}

func TestMemoryTransportCaptureAndMethods(t *testing.T) {
	tr := mailer.NewMemoryTransport()
	if tr.Count() != 0 || tr.Last() != nil || len(tr.Messages()) != 0 {
		t.Fatalf("expected empty MemoryTransport initially")
	}

	// Nil message and canceled context errors.
	if _, err := tr.Send(context.Background(), nil); !errors.Is(err, mailer.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for nil message, got %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m1, _ := mailer.NewMessage()
	_, _ = m1.SetFrom("noreply@example.com")
	_, _ = m1.SetTo("alice@example.com")
	m1.SetSubject("First")
	_, _ = m1.SetBodyText("First body")
	if _, err := tr.Send(ctx, m1); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// Send first message, then mutate original m1 and verify snapshot isolation.
	res, err := tr.Send(context.Background(), m1)
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if !strings.Contains(res.Headers, "alice@example.com") || !strings.Contains(res.Message, "First body") {
		t.Fatalf("unexpected SendResult: %+v", res)
	}
	m1.SetSubject("Mutated After Send")
	_, _ = m1.SetTo("mutated@example.com")

	if tr.Count() != 1 {
		t.Fatalf("Count = %d, want 1", tr.Count())
	}
	last := tr.Last()
	if last == nil || last.GetOriginalSubject() != "First" {
		t.Fatalf("Last subject = %v, want First", last)
	}
	if _, ok := last.GetTo()["alice@example.com"]; !ok {
		t.Fatalf("expected alice@example.com in captured message, got %v", last.GetTo())
	}

	// Mutating returned slice/message from Messages() or Last() must not affect stored messages.
	last.SetSubject("Mutated Copy")
	msgs := tr.Messages()
	msgs[0].SetSubject("Mutated Slice Item")
	if tr.Last().GetOriginalSubject() != "First" {
		t.Fatalf("expected stored message to stay isolated, got %q", tr.Last().GetOriginalSubject())
	}

	tr.Reset()
	if tr.Count() != 0 || tr.Last() != nil || len(tr.Messages()) != 0 {
		t.Fatalf("expected empty MemoryTransport after Reset")
	}
}

func TestMemoryTransportAssertions(t *testing.T) {
	tr := mailer.NewMemoryTransport()
	tr.AssertNotSent(t)
	tr.AssertCount(t, 0)

	m := setupMailerEnv(t)
	if _, err := m.SetTransport(tr); err != nil {
		t.Fatal(err)
	}
	_, _ = m.SetFrom("noreply@example.com", "GoCake")
	_, _ = m.SetTo("ada@example.com", "Ada")
	m.SetSubject("Welcome — Café")
	m.ViewBuilder().SetTemplate("default")
	_, _ = m.SetEmailFormat(mailer.MessageBoth)
	_, _ = m.SetAttachments(mailer.Attachment{Name: "guide.txt", RawData: []byte("hello")})
	if _, err := m.Deliver(context.Background(), "Welcome aboard"); err != nil {
		t.Fatal(err)
	}

	tr.AssertSent(t)
	tr.AssertCount(t, 1)
	tr.AssertSentTo(t, "ada@example.com")
	tr.AssertSentFrom(t, "noreply@example.com")
	tr.AssertSubjectContains(t, "Café")
	tr.AssertBodyContains(t, "Welcome aboard")
	tr.AssertTextBodyContains(t, "Welcome aboard")
	tr.AssertHTMLBodyContains(t, "<p>Welcome aboard</p>")
	tr.AssertHasAttachment(t, "guide.txt")

	spy := &spyTestingT{}
	tr.AssertNotSent(spy, "custom failure")
	spy.requireFailure(t, "custom failure")

	spy.reset()
	tr.AssertCount(spy, 2)
	spy.requireFailure(t, "expected 2 sent email(s), got 1")

	spy.reset()
	tr.AssertSentTo(spy, "nobody@example.com")
	spy.requireFailure(t, "nobody@example.com")

	spy.reset()
	tr.AssertSentFrom(spy, "other@example.com")
	spy.requireFailure(t, "other@example.com")

	spy.reset()
	tr.AssertSubjectContains(spy, "Missing Subject")
	spy.requireFailure(t, "Missing Subject")

	spy.reset()
	tr.AssertBodyContains(spy, "Missing Body")
	spy.requireFailure(t, "Missing Body")

	spy.reset()
	tr.AssertTextBodyContains(spy, "<p>Welcome aboard</p>")
	spy.requireFailure(t, "text body")

	spy.reset()
	tr.AssertHTMLBodyContains(spy, "Missing HTML")
	spy.requireFailure(t, "HTML body")

	spy.reset()
	tr.AssertHasAttachment(spy, "missing.pdf")
	spy.requireFailure(t, "missing.pdf")

	tr.Reset()
	spy.reset()
	tr.AssertSent(spy)
	spy.requireFailure(t, "expected at least one email")
}

func TestMemoryTransportConcurrentRace(t *testing.T) {
	tr := mailer.NewMemoryTransport()

	const workers = 16
	const perWorker = 25

	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := range perWorker {
				msg, _ := mailer.NewMessage()
				_, _ = msg.SetFrom("noreply@example.com")
				_, _ = msg.SetTo(fmt.Sprintf("user-%d-%d@example.com", workerID, i))
				msg.SetSubject(fmt.Sprintf("Notice %d-%d", workerID, i))
				_, _ = msg.SetBodyText("Concurrent delivery check")
				if _, err := tr.Send(context.Background(), msg); err != nil {
					t.Errorf("concurrent Send failed: %v", err)
				}
			}
		}(w)
	}

	// Concurrently read snapshots and run assertions while sends are in flight.
	done := make(chan struct{})
	var readerWG sync.WaitGroup
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		for {
			select {
			case <-done:
				return
			default:
				_ = tr.Count()
				if last := tr.Last(); last != nil {
					_ = last.GetOriginalSubject()
					_ = last.GetBody()
				}
				for _, m := range tr.Messages() {
					_ = m.GetTo()
				}
			}
		}
	}()

	wg.Wait()
	close(done)
	readerWG.Wait()

	tr.AssertCount(t, workers*perWorker)
	tr.AssertSentTo(t, "user-0-0@example.com")
	tr.AssertSentTo(t, fmt.Sprintf("user-%d-%d@example.com", workers-1, perWorker-1))
	tr.AssertSubjectContains(t, "Notice")
	tr.AssertBodyContains(t, "Concurrent delivery check")
}
