package jobs

import (
	"context"
	"errors"
	"sync"

	"github.com/gocake-dev/gocake/database"
)

// RunEmbedded runs a Worker (and optional Scheduler when sched is non-nil)
// in coordinated goroutines until ctx is cancelled, then drains in-flight
// jobs cleanly before returning. It is intended for single-binary deployments
// running background workers alongside an HTTP server.
func RunEmbedded(ctx context.Context, conn *database.Connection, reg *Registry, sched *Scheduler, opts ...WorkerOption) error {
	if conn == nil {
		return ErrNilConnection
	}
	if ctx.Err() != nil {
		return nil
	}

	worker := NewWorker(conn, reg, opts...)
	if sched == nil {
		return worker.Run(ctx)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		runErr error
	)
	recordErr := func(err error) {
		if err == nil {
			return
		}
		mu.Lock()
		runErr = errors.Join(runErr, err)
		mu.Unlock()
		cancel()
	}

	wg.Add(2)
	go func() {
		defer wg.Done()
		recordErr(worker.Run(runCtx))
	}()
	go func() {
		defer wg.Done()
		recordErr(sched.Run(runCtx))
	}()

	wg.Wait()
	return runErr
}

// RunAllPending is a deterministic helper for integration tests that creates a
// Worker with opts and synchronously processes all currently ready jobs until
// the queue is empty.
func RunAllPending(ctx context.Context, conn *database.Connection, reg *Registry, opts ...WorkerOption) (int, error) {
	if conn == nil {
		return 0, ErrNilConnection
	}
	return NewWorker(conn, reg, opts...).ProcessAll(ctx)
}
