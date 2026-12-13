package mailersamples

import (
	"context"
	"database/sql"
	"errors"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/mailer"
)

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
