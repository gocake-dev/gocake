package core

import (
	"context"
	"errors"
	"testing"
)

// fixedStrategy allows or refuses every retry, as CakePHP's
// TestRetryStrategy does, and records the retry counts it was asked about.
type fixedStrategy struct {
	allow bool
	asked []int
}

func (s *fixedStrategy) ShouldRetry(_ context.Context, _ error, retryCount int) bool {
	s.asked = append(s.asked, retryCount)
	return s.allow
}

// failingTwice returns an action that fails on its first two calls and
// then succeeds, and the counter it increments.
func failingTwice() (func() error, *int) {
	count := 0
	return func() error {
		if count < 2 {
			count++
			return errors.New("this is failing")
		}
		return nil
	}, &count
}

// Ports: Core/Retry/CommandRetryTest::testRetry
//
// An action that fails a few times succeeds once it is retried often
// enough: a dropped connection costs a retry, not an error page.
func TestCommandRetryRetries(t *testing.T) {
	action, count := failingTwice()
	strategy := &fixedStrategy{allow: true}
	retry := NewCommandRetry(strategy, 2)
	if err := retry.Run(context.Background(), action); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if *count != 2 || retry.Retries() != 2 {
		t.Errorf("count = %d, retries = %d; want 2, 2", *count, retry.Retries())
	}
	if len(strategy.asked) != 2 || strategy.asked[0] != 0 || strategy.asked[1] != 1 {
		t.Errorf("strategy asked with %v, want [0 1]", strategy.asked)
	}
}

// Ports: Core/Retry/CommandRetryTest::testExceedAttempts
//
// The retries are bounded: once they are used up the last error reaches
// the caller, so a permanent failure is not retried forever.
func TestCommandRetryExceedAttempts(t *testing.T) {
	action, _ := failingTwice()
	retry := NewCommandRetry(&fixedStrategy{allow: true}, 1)
	err := retry.Run(context.Background(), action)
	if err == nil || err.Error() != "this is failing" {
		t.Fatalf("Run = %v, want this is failing", err)
	}
	if retry.Retries() != 1 {
		t.Errorf("retries = %d, want 1", retry.Retries())
	}
}

// Ports: Core/Retry/CommandRetryTest::testRespectStrategy
//
// The strategy has the last word: an error it does not recognise is
// returned at once, whatever retries remain.
func TestCommandRetryRespectsStrategy(t *testing.T) {
	calls := 0
	retry := NewCommandRetry(&fixedStrategy{allow: false}, 2)
	err := retry.Run(context.Background(), func() error {
		calls++
		return errors.New("this is failing")
	})
	if err == nil || err.Error() != "this is failing" {
		t.Fatalf("Run = %v, want this is failing", err)
	}
	if calls != 1 || retry.Retries() != 0 {
		t.Errorf("calls = %d, retries = %d; want 1, 0", calls, retry.Retries())
	}
}

// A caller that has given up (a request cancelled, a deadline passed)
// must not have its action run again: Run returns the action's error
// without asking the strategy once ctx is done.
func TestCommandRetryStopsWhenContextDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	strategy := &fixedStrategy{allow: true}
	retry := NewCommandRetry(strategy, 3)
	err := retry.Run(ctx, func() error {
		calls++
		cancel()
		return errors.New("this is failing")
	})
	if err == nil || err.Error() != "this is failing" {
		t.Fatalf("Run = %v, want this is failing", err)
	}
	if calls != 1 || retry.Retries() != 0 || len(strategy.asked) != 0 {
		t.Errorf("calls = %d, retries = %d, strategy asked %v; want 1, 0, none", calls, retry.Retries(), strategy.asked)
	}
}
