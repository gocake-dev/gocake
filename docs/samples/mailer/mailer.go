package mailersamples

import (
	"context"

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
