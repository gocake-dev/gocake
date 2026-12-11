package orm

import (
	"context"
	"sync"
)

// callbackState is what the listeners of a Save or Delete keep between
// their before and after callbacks (CakePHP keeps it in the save's
// options ArrayObject or on the behavior), carried by the operation's
// context so that it lives exactly as long as the outermost Save or
// Delete: nothing a failed save left behind outlives it, and a listener
// never sees what another table's or another request's save kept. Nested
// saves, run with the transaction's context, share it, so a listener
// keys its entries by what it is (itself) and the entity.
type callbackState struct {
	mu     sync.Mutex
	values map[any]any
}

type callbackStateKey struct{}

// withCallbackState returns ctx carrying a callback state: the one it
// already carries, or a new one.
func withCallbackState(ctx context.Context) context.Context {
	if _, ok := ctx.Value(callbackStateKey{}).(*callbackState); ok {
		return ctx
	}
	return context.WithValue(ctx, callbackStateKey{}, &callbackState{values: map[any]any{}})
}

// putCallbackState records value under key in the callback state of the
// operation ctx belongs to, replacing what key had; outside a Save or
// Delete it does nothing.
func putCallbackState(ctx context.Context, key, value any) {
	s, ok := ctx.Value(callbackStateKey{}).(*callbackState)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[key] = value
}

// takeCallbackState returns and removes the value recorded under key, or
// nil.
func takeCallbackState(ctx context.Context, key any) any {
	s, ok := ctx.Value(callbackStateKey{}).(*callbackState)
	if !ok {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.values[key]
	delete(s.values, key)
	return v
}

// detachedOperation is the context of a Save or Delete that is over
// (committed): it hides the operation's journal and callback state, so
// that a Save or Delete an afterSaveCommit or afterDeleteCommit listener
// runs starts its own instead of adding to the finished one's.
type detachedOperation struct{ context.Context }

func (d detachedOperation) Value(key any) any {
	switch key.(type) {
	case journalKey, callbackStateKey:
		return nil
	}
	return d.Context.Value(key)
}

// detachOperation returns ctx without the journal and callback state of
// the Save or Delete it belongs to.
func detachOperation(ctx context.Context) context.Context {
	return detachedOperation{ctx}
}

type skipColumnsKey struct {
	entity any
}

// putSkipColumns records column names that Table.write must omit when writing
// entity (used by TranslateBehavior to prevent non-default-locale translated
// fields from being inserted into or updated on the primary table).
func putSkipColumns(ctx context.Context, entity any, columns []string) {
	if len(columns) == 0 {
		return
	}
	set := make(map[string]bool, len(columns))
	for _, c := range columns {
		set[c] = true
	}
	putCallbackState(ctx, skipColumnsKey{entity: entity}, set)
}

// takeSkipColumns returns and removes the skipped column set for entity.
func takeSkipColumns(ctx context.Context, entity any) map[string]bool {
	v := takeCallbackState(ctx, skipColumnsKey{entity: entity})
	if m, ok := v.(map[string]bool); ok {
		return m
	}
	return nil
}
