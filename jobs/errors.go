package jobs

import "errors"

var (
	// ErrDuplicateJob is returned when Enqueue or EnqueueTx is called with a
	// non-empty UniqueKey that already matches an active job (pending, running,
	// or retryable). The existing job ID is returned alongside this error.
	ErrDuplicateJob = errors.New("jobs: duplicate active job")

	// ErrUnknownKind is wrapped when a worker claims a job whose kind has no
	// registered handler in its Registry.
	ErrUnknownKind = errors.New("jobs: unknown job kind")

	// ErrDiscard is wrapped by Discard to mark a failure as permanent so the
	// worker moves the job directly to state 'dead' without retrying.
	ErrDiscard = errors.New("jobs: job discarded")

	// ErrJobNotFound is returned by Queue.Get when no job with the given ID exists.
	ErrJobNotFound = errors.New("jobs: job not found")

	// ErrNilConnection is returned when a Queue, Worker, or schema helper is
	// invoked with a nil *database.Connection.
	ErrNilConnection = errors.New("jobs: database connection is nil")

	// ErrNilTransaction is returned when EnqueueTx is called with a nil *sql.Tx.
	ErrNilTransaction = errors.New("jobs: transaction is nil")

	// ErrInvalidCron is returned when a cron schedule expression cannot be parsed.
	ErrInvalidCron = errors.New("jobs: invalid cron expression")
)

type discardError struct {
	err error
}

func (e *discardError) Error() string {
	if e.err == nil {
		return ErrDiscard.Error()
	}
	return ErrDiscard.Error() + ": " + e.err.Error()
}

func (e *discardError) Unwrap() []error {
	if e.err == nil {
		return []error{ErrDiscard}
	}
	return []error{e.err, ErrDiscard}
}

// Discard wraps a permanent error so the worker moves the job directly to
// state 'dead' without retrying, regardless of remaining attempts.
func Discard(err error) error {
	return &discardError{err: err}
}
