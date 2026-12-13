// Package jobssamples holds compiled and tested samples for the jobs documentation page.
package jobssamples

import (
	"context"
	"errors"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/jobs"
)

// WelcomeEmail is the typed JSON payload for welcome email jobs.
type WelcomeEmail struct {
	UserID int64  `json:"user_id"`
	Email  string `json:"email"`
}

// SetupAndProcessJobs ensures the jobs schema, registers a typed handler,
// enqueues a deduplicated job, and drains the queue synchronously.
func SetupAndProcessJobs(ctx context.Context, conn *database.Connection, send func(context.Context, WelcomeEmail) error) (int, error) {
	if err := jobs.EnsureSchema(ctx, conn); err != nil {
		return 0, err
	}

	reg := jobs.NewRegistry()
	jobs.Register(reg, "email.welcome", func(ctx context.Context, payload WelcomeEmail) error {
		if payload.Email == "" {
			return jobs.Discard(errors.New("missing recipient email"))
		}
		return send(ctx, payload)
	})

	queue := jobs.NewQueue(conn)
	err := conn.Transactional(ctx, func(txCtx context.Context) error {
		_, err := queue.Enqueue(txCtx, "email.welcome", WelcomeEmail{
			UserID: 42,
			Email:  "ada@example.com",
		}, jobs.WithPriority(10), jobs.WithUniqueKey("welcome:42"))
		return err
	})
	if err != nil {
		return 0, err
	}

	worker := jobs.NewWorker(conn, reg,
		jobs.WithConcurrency(4),
		jobs.WithVisibilityTimeout(5*time.Minute),
	)
	return worker.ProcessAll(ctx)
}
