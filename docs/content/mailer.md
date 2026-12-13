---
title: "Mailer & Email Delivery"
linkTitle: "Mailer"
group: "Digging Deeper"
weight: 45
description: "The mailer package: RFC 2822/MIME Message, Mailer profiles and actions, Renderer, Debug/Mail/SMTP/Memory transports, Resend/SendGrid/Postmark HTTP API transports, and async delivery backed by gocake/jobs."
---

The package `github.com/gocake-dev/gocake/mailer` ports CakePHP 5's
`Cake\Mailer` (`Message`, `Mailer`, `MailerAware`, `Renderer`,
`TransportFactory`, `DebugTransport`, `MailTransport`, and `SmtpTransport`,
plus `Mailer.beforeSend` and `Mailer.afterSend` events) and adds
`MemoryTransport` and pure-Go HTTP API transports (`ResendTransport`,
`SendGridTransport`, and `PostmarkTransport`), as well as asynchronous
job-backed delivery via `DeliverLater`, `DeliverLaterTx`, and `RegisterJob`
built on [Background Jobs](/jobs/) (`github.com/gocake-dev/gocake/jobs`).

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
| Async queue delivery | `mailer.RegisterJob`, `DeliverLater`, `DeliverLaterTx` |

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

## Async delivery with jobs

To send transactional emails without blocking HTTP handlers, register the
built-in `mailer.SendJobKind` (`"gocake.mail.send"`) handler on a
`jobs.Registry` with `mailer.RegisterJob`:

```go
// RegisterAsyncMailJobs registers mailer.SendJobKind ("gocake.mail.send") on reg
// with a fallback transport and a named transport resolver.
func RegisterAsyncMailJobs(reg *jobs.Registry, fallback, bulk mailer.Transport) {
	mailer.RegisterJob(reg, fallback, mailer.WithTransportResolver(func(name string) (mailer.Transport, error) {
		switch name {
		case "bulk":
			return bulk, nil
		default:
			return nil, errors.New("unknown transport: " + name)
		}
	}))
}
```

`RegisterJob` also accepts `mailer.WithTransportRegistry` and
`mailer.WithTransportFactory` (defaulting to `mailer.DefaultTransportFactory`
when `SendJobPayload.TransportName` or `SendJobPayload.Profile` is set). When
delivery fails with a non-retryable `4xx` `*mailer.HTTPTransportError` (or an
unrecoverable message/recipient/configuration error), the handler wraps it with
`jobs.Discard` so the worker moves the job directly to `state = 'dead'` instead
of retrying. Transient `429`, `5xx`, and network errors remain retryable.

Use `mailer.DeliverLaterTx` to commit or roll back an email job atomically
alongside a `*sql.Tx`, or `mailer.DeliverLater` (which automatically joins any
active `database.Connection.Transactional` context):

```go
// EnqueueOrderReceiptTx enqueues a transactional email inside tx so the mail
// job commits or rolls back atomically with the surrounding database write.
func EnqueueOrderReceiptTx(ctx context.Context, queue *jobs.Queue, tx *sql.Tx, to, orderID string) (int64, error) {
	msg, err := mailer.NewMessage()
	if err != nil {
		return 0, err
	}
	if _, err := msg.SetFrom("noreply@example.com", "GoCake"); err != nil {
		return 0, err
	}
	if _, err := msg.SetTo(to); err != nil {
		return 0, err
	}
	msg.SetSubject("Order " + orderID + " confirmed")
	if _, err := msg.SetBodyText("Thanks for order " + orderID + "."); err != nil {
		return 0, err
	}
	return mailer.DeliverLaterTx(ctx, queue, tx, msg, jobs.WithQueue("mail"))
}
```

`*mailer.Mailer` also provides `DeliverLater` and `DeliverLaterTx` convenience
methods, which accept either a built `*mailer.Message` or `nil` (rendering any
configured template on the `Mailer` before serializing):

```go
// DeliverMailerLater configures a Mailer and enqueues its message asynchronously.
func DeliverMailerLater(ctx context.Context, conn *database.Connection, to, name string) (int64, error) {
	m, err := mailer.New()
	if err != nil {
		return 0, err
	}
	if _, err := m.SetFrom("noreply@example.com", "GoCake"); err != nil {
		return 0, err
	}
	if _, err := m.SetTo(to, name); err != nil {
		return 0, err
	}
	m.SetSubject("Welcome, " + name)
	if _, err := m.SetBodyText("Thanks for signing up, " + name + "."); err != nil {
		return 0, err
	}

	queue := jobs.NewQueue(conn)
	return m.DeliverLater(ctx, queue, nil, jobs.WithPriority(10))
}
```
