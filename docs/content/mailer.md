---
title: "Mailer & Email Delivery"
linkTitle: "Mailer"
group: "Digging Deeper"
weight: 45
description: "The mailer package: RFC 2822/MIME Message, Mailer profiles and actions, Renderer, and Debug, Mail, and SMTP transports."
---

The package `github.com/gocake-dev/gocake/mailer` ports CakePHP 5's
`Cake\Mailer` (`Message`, `Mailer`, `MailerAware`, `Renderer`,
`TransportFactory`, `DebugTransport`, `MailTransport`, and
`SmtpTransport`, plus `Mailer.beforeSend` and `Mailer.afterSend` events).

| CakePHP | gocake |
|---|---|
| `new Mailer()` | `mailer.New(config...)` |
| `Message` | `mailer.NewMessage(config...)` |
| `TransportFactory::setConfig` | `mailer.SetTransportConfig(name, cfg)` |
| `DebugTransport`, `MailTransport`, `SmtpTransport` | `mailer.NewDebugTransport`, `NewMailTransport`, `NewSmtpTransport` |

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
