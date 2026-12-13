---
title: "Mailer & Email Delivery"
linkTitle: "Mailer"
group: "Digging Deeper"
weight: 45
description: "The mailer package: RFC 2822/MIME Message, Mailer profiles and actions, Renderer, Debug/Mail/SMTP/Memory transports, and Resend, SendGrid, and Postmark HTTP API transports."
---

The package `github.com/gocake-dev/gocake/mailer` ports CakePHP 5's
`Cake\Mailer` (`Message`, `Mailer`, `MailerAware`, `Renderer`,
`TransportFactory`, `DebugTransport`, `MailTransport`, and `SmtpTransport`,
plus `Mailer.beforeSend` and `Mailer.afterSend` events) and adds
`MemoryTransport` and pure-Go HTTP API transports (`ResendTransport`,
`SendGridTransport`, and `PostmarkTransport`).

| CakePHP / Provider | gocake |
|---|---|
| `new Mailer()` | `mailer.New(config...)` |
| `Message` | `mailer.NewMessage(config...)` |
| `TransportFactory::setConfig` | `mailer.SetTransportConfig(name, cfg)` |
| `DebugTransport`, `MailTransport`, `SmtpTransport` | `mailer.NewDebugTransport`, `NewMailTransport`, `NewSmtpTransport` |
| `MemoryTransport` (`memory://`) | `mailer.NewMemoryTransport` |
| `ResendTransport` (`resend://`) | `mailer.NewResendTransport` |
| `SendGridTransport` (`sendgrid://`) | `mailer.NewSendGridTransport` |
| `PostmarkTransport` (`postmark://`) | `mailer.NewPostmarkTransport` |

## Sending a message

```go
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
```

## HTTP API transports

`ResendTransport`, `SendGridTransport`, and `PostmarkTransport` implement
`mailer.Transport` on top of Go's standard `net/http` client with a finite
default timeout (`30s`), configurable `APIKey`, `BaseURL`, and `HTTPClient`,
plus `SendContext(ctx, msg)`. Non-2xx responses return `*mailer.HTTPTransportError`,
whose `IsRetryable()` reports `true` for HTTP `429` and `5xx` and `false` for
other `4xx` responses:

```go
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
```

All HTTP API transports and `MemoryTransport` can also be registered on
`TransportFactory` using DSN strings (`resend://`, `sendgrid://`, `postmark://`,
`memory://`) or class names (`Resend`, `SendGrid`, `Postmark`, `Memory`):

```go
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
```

## Testing with MemoryTransport

`MemoryTransport` captures deep copies of sent `*mailer.Message` values under a
mutex and exposes `Messages()`, `Count()`, `Last()`, `Reset()`, and built-in
assertion helpers (also available in `github.com/gocake-dev/gocake/testsuite` via
`NewMailerAssertions` and `AssertMail*`):

```go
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
```
