package mailersamples

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/mailer"
)

// SendWelcome delivers a plain-text welcome email through DebugTransport.
func SendWelcome(ctx context.Context, to, name string) (mailer.SendResult, error) {
	m, err := mailer.New()
	if err != nil {
		return mailer.SendResult{}, err
	}
	if _, err := m.SetTransport(mailer.NewDebugTransport()); err != nil {
		return mailer.SendResult{}, err
	}
	if _, err := m.SetFrom("noreply@example.com", "GoCake"); err != nil {
		return mailer.SendResult{}, err
	}
	if _, err := m.SetTo(to, name); err != nil {
		return mailer.SendResult{}, err
	}
	m.SetSubject("Welcome, " + name)
	return m.Deliver(ctx, "Thanks for signing up, "+name+".")
}

// SendViaResend sends a transactional email through ResendTransport and reports
// whether a failed delivery is retryable (HTTP 429 or 5xx).
func SendViaResend(ctx context.Context, baseURL, apiKey, to, name string) (res mailer.SendResult, retryable bool, err error) {
	tr := mailer.NewResendTransport(map[string]any{
		"apiKey":  apiKey,
		"baseUrl": baseURL,
	})
	m, err := mailer.New()
	if err != nil {
		return mailer.SendResult{}, false, err
	}
	if _, err := m.SetTransport(tr); err != nil {
		return mailer.SendResult{}, false, err
	}
	if _, err := m.SetFrom("noreply@example.com", "GoCake"); err != nil {
		return mailer.SendResult{}, false, err
	}
	if _, err := m.SetTo(to, name); err != nil {
		return mailer.SendResult{}, false, err
	}
	m.SetSubject("Welcome, " + name)
	res, err = m.Deliver(ctx, "Thanks for signing up, "+name+".")
	if err != nil {
		var httpErr *mailer.HTTPTransportError
		if errors.As(err, &httpErr) && httpErr.IsRetryable() {
			return mailer.SendResult{}, true, err
		}
		return mailer.SendResult{}, false, err
	}
	return res, false, nil
}

// ConfigureHTTPTransports registers Resend, SendGrid, Postmark, and Memory
// transports using DSN strings on a TransportFactoryStore.
func ConfigureHTTPTransports(store *mailer.TransportFactoryStore) error {
	return store.SetConfigs(map[string]any{
		"resend":   "resend://?apiKey=re_example",
		"sendgrid": "sendgrid://?apiKey=SG.example",
		"postmark": "postmark://?apiKey=pm_example",
		"memory":   "memory://",
	})
}

// VerifyWelcomeEmail demonstrates capturing and asserting outbound emails with MemoryTransport.
func VerifyWelcomeEmail(t *testing.T) {
	t.Helper()
	mem := mailer.NewMemoryTransport()

	m, err := mailer.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetTransport(mem); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetFrom("noreply@example.com", "GoCake"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetTo("ada@example.com", "Ada"); err != nil {
		t.Fatal(err)
	}
	m.SetSubject("Welcome, Ada")
	if _, err := m.Deliver(context.Background(), "Thanks for signing up, Ada."); err != nil {
		t.Fatal(err)
	}

	mem.AssertSent(t)
	mem.AssertCount(t, 1)
	mem.AssertSentTo(t, "ada@example.com")
	mem.AssertSubjectContains(t, "Welcome")
	mem.AssertBodyContains(t, "Thanks for signing up")
	mem.Reset()
}
