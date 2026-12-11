package core

import "context"

// RetryStrategy decides whether a failed action is tried again
// (CakePHP's RetryStrategyInterface). retryCount is the number of retries
// made so far. A strategy may wait, or repair what failed, before it
// answers yes; it should give up when ctx is done.
type RetryStrategy interface {
	ShouldRetry(ctx context.Context, err error, retryCount int) bool
}

// CommandRetry runs an action and, while it fails, asks its strategy
// whether to run it again, up to MaxRetries extra times (CakePHP's
// CommandRetry). The action's results are captured by the closure; Run
// returns the error of the last attempt.
//
// A CommandRetry remembers the retries of its last Run, so one value
// must not run actions concurrently; make one per call, as
// database.Connection does.
type CommandRetry struct {
	strategy   RetryStrategy
	maxRetries int
	retries    int
}

// NewCommandRetry returns a CommandRetry that retries at most maxRetries
// times when strategy agrees. CakePHP's default for maxRetries is 1.
func NewCommandRetry(strategy RetryStrategy, maxRetries int) *CommandRetry {
	return &CommandRetry{strategy: strategy, maxRetries: maxRetries}
}

// Run calls action until it returns nil, the retries are used up, or the
// strategy declines, or ctx is done; it returns the last error, nil on
// success.
func (r *CommandRetry) Run(ctx context.Context, action func() error) error {
	r.retries = 0
	for {
		err := action()
		if err == nil {
			return nil
		}
		if r.retries < r.maxRetries && ctx.Err() == nil && r.strategy.ShouldRetry(ctx, err, r.retries) {
			r.retries++
			continue
		}
		return err
	}
}

// Retries returns the number of retries the last Run made
// (CommandRetry::getRetries).
func (r *CommandRetry) Retries() int { return r.retries }
