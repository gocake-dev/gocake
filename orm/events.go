package orm

import (
	"context"
	"fmt"
	"reflect"
	"sync"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/validation"
)

// The events a table dispatches through its event manager, with
// CakePHP's names. The event's subject is the *Table[E]. The save,
// delete and rules events' data holds "entity" (the *E), and "isNew" for
// the save events, "operation" (RulesCreate, RulesUpdate, RulesDelete)
// for the rules events and "result" for afterRules. Model.beforeFind has
// "query" (the *Query[E]), "options" (a copy of Query.Options, a
// map[string]any) and "primary"; Model.beforeMarshal "data" (the
// request data, a map[string]any) and "options" (*MarshalEventOptions);
// Model.afterMarshal "entity" and "data"; Model.buildValidator
// "validator" (*validation.Validator) and "name"; Model.buildRules
// "rules" (the *RulesChecker[E]); Model.initialize none. No other event
// has options.
const (
	EventInitialize        = "Model.initialize"
	EventBeforeFind        = "Model.beforeFind"
	EventBeforeMarshal     = "Model.beforeMarshal"
	EventAfterMarshal      = "Model.afterMarshal"
	EventBuildValidator    = "Model.buildValidator"
	EventBuildRules        = "Model.buildRules"
	EventBeforeRules       = "Model.beforeRules"
	EventAfterRules        = "Model.afterRules"
	EventBeforeSave        = "Model.beforeSave"
	EventAfterSave         = "Model.afterSave"
	EventAfterSaveCommit   = "Model.afterSaveCommit"
	EventBeforeDelete      = "Model.beforeDelete"
	EventAfterDelete       = "Model.afterDelete"
	EventAfterDeleteCommit = "Model.afterDeleteCommit"
)

// SaveCallback is a table's callback for the save events (OnBeforeSave,
// OnAfterSave, OnAfterSaveCommit). isNew is true when the entity is (or
// was) inserted. An error stops the save and Save returns it; ev can stop
// the event (beforeSave: see OnBeforeSave).
type SaveCallback[E any] func(ctx context.Context, ev *event.Event, entity *E, isNew bool) error

// DeleteCallback is a table's callback for the delete events
// (OnBeforeDelete, OnAfterDelete, OnAfterDeleteCommit).
type DeleteCallback[E any] func(ctx context.Context, ev *event.Event, entity *E) error

// RulesCallback is a table's callback for Model.beforeRules; operation is
// RulesCreate, RulesUpdate or RulesDelete.
type RulesCallback[E any] func(ctx context.Context, ev *event.Event, entity *E, operation string) error

// AfterRulesCallback is a table's callback for Model.afterRules; result
// is what the rules decided.
type AfterRulesCallback[E any] func(ctx context.Context, ev *event.Event, entity *E, operation string, result bool) error

// FindCallback is a table's callback for Model.beforeFind: it can read
// the custom options the query was given (Query.Options), change the
// query, or stop the event after giving the query its result
// (Query.SetResult). primary is false for the queries that load
// contained associations.
type FindCallback[E any] func(ctx context.Context, ev *event.Event, query *Query[E], primary bool) error

// BeforeMarshalCallback is a table's callback for Model.beforeMarshal:
// data is the request data NewEntity or PatchEntity is about to read (a
// copy of the caller's map), which the callback may change in place, and
// options the marshalling's options, which it may change too.
type BeforeMarshalCallback func(ctx context.Context, ev *event.Event, data map[string]any, options *MarshalEventOptions) error

// AfterMarshalCallback is a table's callback for Model.afterMarshal: the
// entity NewEntity or PatchEntity built, and the data it was built from.
type AfterMarshalCallback[E any] func(ctx context.Context, ev *event.Event, entity *E, data map[string]any) error

// BuildValidatorCallback is a table's callback for Model.buildValidator,
// which can add rules to the validator called name.
type BuildValidatorCallback func(ctx context.Context, ev *event.Event, validator *validation.Validator, name string) error

// BuildRulesCallback is a table's callback for Model.buildRules, which
// can add application rules.
type BuildRulesCallback[E any] func(ctx context.Context, ev *event.Event, rules *RulesChecker[E]) error

// The hooks a behavior implements to take part in a table's events,
// CakePHP's behavior callback methods. A behavior sees the entity as any
// (a pointer to the table's entity struct) and reaches its fields by
// column name (ColumnValue, SetColumnValue); the query of BeforeFind is
// the table's *Query[E] and the rules of BuildRules its
// *RulesChecker[E], both as any. Hooks also turns the methods of an
// application's table type into listeners.
type (
	// BeforeMarshalHook runs on Model.beforeMarshal.
	BeforeMarshalHook interface {
		BeforeMarshal(ctx context.Context, ev *event.Event, data map[string]any, options *MarshalEventOptions) error
	}
	// AfterMarshalHook runs on Model.afterMarshal.
	AfterMarshalHook interface {
		AfterMarshal(ctx context.Context, ev *event.Event, entity any, data map[string]any) error
	}
	// BuildValidatorHook runs on Model.buildValidator.
	BuildValidatorHook interface {
		BuildValidator(ctx context.Context, ev *event.Event, validator *validation.Validator, name string) error
	}
	// BeforeFindHook runs on Model.beforeFind.
	BeforeFindHook interface {
		BeforeFind(ctx context.Context, ev *event.Event, query any, primary bool) error
	}
	// BuildRulesHook runs on Model.buildRules.
	BuildRulesHook interface {
		BuildRules(ctx context.Context, ev *event.Event, rules any) error
	}
	// BeforeSaveHook runs on Model.beforeSave.
	BeforeSaveHook interface {
		BeforeSave(ctx context.Context, ev *event.Event, entity any, isNew bool) error
	}
	// AfterSaveHook runs on Model.afterSave.
	AfterSaveHook interface {
		AfterSave(ctx context.Context, ev *event.Event, entity any, isNew bool) error
	}
	// AfterSaveCommitHook runs on Model.afterSaveCommit.
	AfterSaveCommitHook interface {
		AfterSaveCommit(ctx context.Context, ev *event.Event, entity any, isNew bool) error
	}
	// BeforeDeleteHook runs on Model.beforeDelete.
	BeforeDeleteHook interface {
		BeforeDelete(ctx context.Context, ev *event.Event, entity any) error
	}
	// AfterDeleteHook runs on Model.afterDelete.
	AfterDeleteHook interface {
		AfterDelete(ctx context.Context, ev *event.Event, entity any) error
	}
	// AfterDeleteCommitHook runs on Model.afterDeleteCommit.
	AfterDeleteCommitHook interface {
		AfterDeleteCommit(ctx context.Context, ev *event.Event, entity any) error
	}
	// BeforeRulesHook runs on Model.beforeRules.
	BeforeRulesHook interface {
		BeforeRules(ctx context.Context, ev *event.Event, entity any, operation string) error
	}
	// AfterRulesHook runs on Model.afterRules.
	AfterRulesHook interface {
		AfterRules(ctx context.Context, ev *event.Event, entity any, operation string, result bool) error
	}
)

func isNewOf(ev *event.Event) bool {
	b, _ := ev.Data("isNew").(bool)
	return b
}

func operationOf(ev *event.Event) string {
	s, _ := ev.Data("operation").(string)
	return s
}

func resultOf(ev *event.Event) bool {
	b, _ := ev.Data("result").(bool)
	return b
}

func dataOf(ev *event.Event) map[string]any {
	d, _ := ev.Data("data").(map[string]any)
	return d
}

// marshalEventOptionsOf returns the "options" of a Model.beforeMarshal
// event, empty ones when a custom dispatch gave none.
func marshalEventOptionsOf(ev *event.Event) *MarshalEventOptions {
	if o, ok := ev.Data("options").(*MarshalEventOptions); ok && o != nil {
		return o
	}
	return &MarshalEventOptions{}
}

func primaryOf(ev *event.Event) bool {
	b, _ := ev.Data("primary").(bool)
	return b
}

func nameOf(ev *event.Event) string {
	s, _ := ev.Data("name").(string)
	return s
}

// Hooks returns a subscriber binding the hook methods x implements
// (BeforeMarshalHook, BuildValidatorHook, BeforeFindHook, BeforeSaveHook,
// ...) to their events, Table::implementedEvents. It is how methods of
// an application's table type become listeners, as CakePHP's Table
// subscribes the callback methods it defines; Go cannot see the type
// that embeds *Table[E], so the constructor subscribes it:
//
//	t.EventManager().Subscribe(orm.Hooks(t))
//
// The typed On* callbacks are the alternative that sees *E.
func Hooks(x any) event.Subscriber { return hooks{x} }

type hooks struct{ x any }

// ImplementedEvents implements event.Subscriber.
func (h hooks) ImplementedEvents() []event.Binding { return hookBindings(h.x) }

// hookBindings returns the bindings of the hooks b implements, in the
// order of Table::implementedEvents (buildRules last: Behavior has it,
// Table does not).
func hookBindings(b any) []event.Binding {
	var out []event.Binding
	add := func(name string, fn func(ctx context.Context, ev *event.Event) error) {
		out = append(out, event.Bind(name, event.Func(fn)))
	}
	if h, ok := b.(BeforeMarshalHook); ok {
		add(EventBeforeMarshal, func(ctx context.Context, ev *event.Event) error {
			return h.BeforeMarshal(ctx, ev, dataOf(ev), marshalEventOptionsOf(ev))
		})
	}
	if h, ok := b.(AfterMarshalHook); ok {
		add(EventAfterMarshal, func(ctx context.Context, ev *event.Event) error {
			return h.AfterMarshal(ctx, ev, ev.Data("entity"), dataOf(ev))
		})
	}
	if h, ok := b.(BuildValidatorHook); ok {
		add(EventBuildValidator, func(ctx context.Context, ev *event.Event) error {
			v, _ := ev.Data("validator").(*validation.Validator)
			return h.BuildValidator(ctx, ev, v, nameOf(ev))
		})
	}
	if h, ok := b.(BeforeFindHook); ok {
		add(EventBeforeFind, func(ctx context.Context, ev *event.Event) error {
			return h.BeforeFind(ctx, ev, ev.Data("query"), primaryOf(ev))
		})
	}
	if h, ok := b.(BeforeSaveHook); ok {
		add(EventBeforeSave, func(ctx context.Context, ev *event.Event) error {
			return h.BeforeSave(ctx, ev, ev.Data("entity"), isNewOf(ev))
		})
	}
	if h, ok := b.(AfterSaveHook); ok {
		add(EventAfterSave, func(ctx context.Context, ev *event.Event) error {
			return h.AfterSave(ctx, ev, ev.Data("entity"), isNewOf(ev))
		})
	}
	if h, ok := b.(AfterSaveCommitHook); ok {
		add(EventAfterSaveCommit, func(ctx context.Context, ev *event.Event) error {
			return h.AfterSaveCommit(ctx, ev, ev.Data("entity"), isNewOf(ev))
		})
	}
	if h, ok := b.(BeforeDeleteHook); ok {
		add(EventBeforeDelete, func(ctx context.Context, ev *event.Event) error {
			return h.BeforeDelete(ctx, ev, ev.Data("entity"))
		})
	}
	if h, ok := b.(AfterDeleteHook); ok {
		add(EventAfterDelete, func(ctx context.Context, ev *event.Event) error {
			return h.AfterDelete(ctx, ev, ev.Data("entity"))
		})
	}
	if h, ok := b.(AfterDeleteCommitHook); ok {
		add(EventAfterDeleteCommit, func(ctx context.Context, ev *event.Event) error {
			return h.AfterDeleteCommit(ctx, ev, ev.Data("entity"))
		})
	}
	if h, ok := b.(BeforeRulesHook); ok {
		add(EventBeforeRules, func(ctx context.Context, ev *event.Event) error {
			return h.BeforeRules(ctx, ev, ev.Data("entity"), operationOf(ev))
		})
	}
	if h, ok := b.(AfterRulesHook); ok {
		add(EventAfterRules, func(ctx context.Context, ev *event.Event) error {
			return h.AfterRules(ctx, ev, ev.Data("entity"), operationOf(ev), resultOf(ev))
		})
	}
	if h, ok := b.(BuildRulesHook); ok {
		add(EventBuildRules, func(ctx context.Context, ev *event.Event) error {
			return h.BuildRules(ctx, ev, ev.Data("rules"))
		})
	}
	return out
}

// behaviorSubscriber subscribes a behavior to its table's manager. A
// behavior that is an event.Subscriber chooses its own bindings
// (Behavior::implementedEvents overridden); any other is bound by the
// hooks it implements. An error from a listener names the behavior.
type behaviorSubscriber struct {
	name     string
	behavior Behavior
	// priority, when set, binds the hooks at it (BehaviorPriority).
	priority *int
}

// ImplementedEvents implements event.Subscriber.
func (s *behaviorSubscriber) ImplementedEvents() []event.Binding {
	var bindings []event.Binding
	if sub, ok := s.behavior.(event.Subscriber); ok {
		bindings = sub.ImplementedEvents()
	} else {
		bindings = hookBindings(s.behavior)
	}
	out := make([]event.Binding, len(bindings))
	for i, b := range bindings {
		priority := b.Priority()
		if _, own := s.behavior.(event.Subscriber); !own && s.priority != nil {
			priority = *s.priority
		}
		l := b.Listener()
		out[i] = event.Bind(b.Name(), event.Func(func(ctx context.Context, ev *event.Event) error {
			if err := l.HandleEvent(ctx, ev); err != nil {
				return fmt.Errorf("%s behavior: %w", s.name, err)
			}
			return nil
		}), event.Priority(priority))
	}
	return out
}

// on attaches a typed callback to the table's manager.
func (t *Table[E]) on(name string, fn func(ctx context.Context, ev *event.Event, e *E) error) *Table[E] {
	if fn == nil {
		panic("orm: " + name + " callback is nil")
	}
	return onData(t, name, "entity", fn)
}

// onData attaches a callback taking the event's data under key, of type
// T, to the table's manager.
func onData[E, T any](t *Table[E], name, key string, fn func(ctx context.Context, ev *event.Event, v T) error) *Table[E] {
	t.EventManager().On(name, event.Func(func(ctx context.Context, ev *event.Event) error {
		v, ok := ev.Data(key).(T)
		if !ok {
			return fmt.Errorf("orm: %s: the event's %s is %T, not %s", name, key, ev.Data(key), reflect.TypeFor[T]())
		}
		return fn(ctx, ev, v)
	}))
	return t
}

// OnBeforeFind adds a callback for Model.beforeFind, which runs once
// before a query is run (All, First, Count, and the queries Contain runs
// on the target table, with primary false). The callback may change the
// query. To answer the query without the database, it gives the query
// its result (Query.SetResult) and stops the event: All returns that
// result through the query's formatters, without loading contained
// associations.
func (t *Table[E]) OnBeforeFind(fn FindCallback[E]) *Table[E] {
	if fn == nil {
		panic("orm: " + EventBeforeFind + " callback is nil")
	}
	return onData(t, EventBeforeFind, "query", func(ctx context.Context, ev *event.Event, q *Query[E]) error {
		return fn(ctx, ev, q, primaryOf(ev))
	})
}

// OnBeforeMarshal adds a callback for Model.beforeMarshal, which runs
// when NewEntity or PatchEntity (or an association marshalling into this
// table's entities) starts, before validation: the callback may change
// the data, which is a copy of the caller's, and the options, whose
// Associated decides the associations marshalled.
func (t *Table[E]) OnBeforeMarshal(fn BeforeMarshalCallback) *Table[E] {
	if fn == nil {
		panic("orm: " + EventBeforeMarshal + " callback is nil")
	}
	return onData(t, EventBeforeMarshal, "data", func(ctx context.Context, ev *event.Event, data map[string]any) error {
		return fn(ctx, ev, data, marshalEventOptionsOf(ev))
	})
}

// OnAfterMarshal adds a callback for Model.afterMarshal, which runs once
// NewEntity or PatchEntity has set the entity's fields and errors.
func (t *Table[E]) OnAfterMarshal(fn AfterMarshalCallback[E]) *Table[E] {
	if fn == nil {
		panic("orm: " + EventAfterMarshal + " callback is nil")
	}
	return t.on(EventAfterMarshal, func(ctx context.Context, ev *event.Event, e *E) error { return fn(ctx, ev, e, dataOf(ev)) })
}

// OnBuildValidator adds a callback for Model.buildValidator, which runs
// once for each validator, the first time it is used (Validator,
// NewEntity, PatchEntity), so that a behavior can add rules to it.
func (t *Table[E]) OnBuildValidator(fn BuildValidatorCallback) *Table[E] {
	if fn == nil {
		panic("orm: " + EventBuildValidator + " callback is nil")
	}
	return onData(t, EventBuildValidator, "validator", func(ctx context.Context, ev *event.Event, v *validation.Validator) error {
		return fn(ctx, ev, v, nameOf(ev))
	})
}

// OnBuildRules adds a callback for Model.buildRules, which runs once,
// before the first Save or Delete checks the rules.
func (t *Table[E]) OnBuildRules(fn BuildRulesCallback[E]) *Table[E] {
	if fn == nil {
		panic("orm: " + EventBuildRules + " callback is nil")
	}
	return onData(t, EventBuildRules, "rules", fn)
}

// buildOnce dispatches a build event (Model.buildValidator,
// Model.buildRules) the first time it succeeds for its state. A listener
// error is returned, what the listeners built is undone (restore, from
// the snapshot taken before the dispatch) and the event is dispatched
// again on the next use: CakePHP keeps nothing it failed to build, so
// the retry must not meet the rules of the failed attempt, which it
// would add a second time. A listener must not ask the table for what it
// is building (Validator from buildValidator): that waits for itself.
func (t *Table[E]) buildOnce(ctx context.Context, st *buildState, name string, data map[string]any, snapshot func() (restore func())) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.done {
		return nil
	}
	restore := snapshot()
	if _, err := t.dispatch(ctx, name, data); err != nil {
		restore()
		return err
	}
	st.done = true
	return nil
}

// buildState records whether a build event was dispatched.
type buildState struct {
	mu   sync.Mutex
	done bool
}

// buildRules dispatches Model.buildRules before the first rules check
// (RulesAwareTrait::rulesChecker builds the checker, then dispatches).
// A table whose entity cannot hold errors has no rules and no event.
func (t *Table[E]) buildRules(ctx context.Context) error {
	if !holdsErrors[E]() {
		return nil
	}
	rules := t.Rules()
	return t.buildOnce(ctx, &t.rulesBuilt, EventBuildRules, map[string]any{"rules": rules}, rules.snapshot)
}

// OnBeforeSave adds a callback for Model.beforeSave, CakePHP's
// Table::beforeSave: it runs after validation and the application rules
// passed, before anything is written, and after the listeners attached
// before it (a behavior added in the constructor first, so the callback
// sees the Timestamp behavior's modified). An error stops the save and is
// returned. Stopping the event (ev.StopPropagation) ends the save
// without writing: Save returns false, unless the callback set the entity
// itself as the event's result (ev.SetResult(entity)), in which case Save
// returns true having written nothing.
func (t *Table[E]) OnBeforeSave(fn SaveCallback[E]) *Table[E] {
	return t.on(EventBeforeSave, func(ctx context.Context, ev *event.Event, e *E) error { return fn(ctx, ev, e, isNewOf(ev)) })
}

// OnAfterSave adds a callback for Model.afterSave: it runs inside the
// save's transaction once the entity and its associations are written,
// while the entity is still dirty. An error rolls the save back and is
// returned.
func (t *Table[E]) OnAfterSave(fn SaveCallback[E]) *Table[E] {
	return t.on(EventAfterSave, func(ctx context.Context, ev *event.Event, e *E) error { return fn(ctx, ev, e, isNewOf(ev)) })
}

// OnAfterSaveCommit adds a callback for Model.afterSaveCommit: it runs
// after the transaction Save opened is committed, before the entity is
// cleaned. It does not run when Save was called inside a transaction
// (the caller's, or the one saving a parent entity), since nothing is
// committed then. An error is returned by Save, which has saved and
// cleans the entity all the same. A Save or Delete the callback runs is
// an operation of its own: if it fails, it restores its own entities.
func (t *Table[E]) OnAfterSaveCommit(fn SaveCallback[E]) *Table[E] {
	return t.on(EventAfterSaveCommit, func(ctx context.Context, ev *event.Event, e *E) error { return fn(ctx, ev, e, isNewOf(ev)) })
}

// OnBeforeDelete adds a callback for Model.beforeDelete: it runs after
// the delete rules passed, before the associations' cascades and the
// DELETE. Stopping the event ends the delete: Delete returns the event's
// result as a bool (true for a true result, false otherwise) and
// deletes nothing.
func (t *Table[E]) OnBeforeDelete(fn DeleteCallback[E]) *Table[E] {
	return t.on(EventBeforeDelete, fn)
}

// OnAfterDelete adds a callback for Model.afterDelete: it runs inside
// the delete's transaction once the row is deleted.
func (t *Table[E]) OnAfterDelete(fn DeleteCallback[E]) *Table[E] {
	return t.on(EventAfterDelete, fn)
}

// OnAfterDeleteCommit adds a callback for Model.afterDeleteCommit: it
// runs after the transaction Delete opened is committed (not inside a
// caller's transaction, nor for rows a cascade deletes).
func (t *Table[E]) OnAfterDeleteCommit(fn DeleteCallback[E]) *Table[E] {
	return t.on(EventAfterDeleteCommit, fn)
}

// OnBeforeRules adds a callback for Model.beforeRules, which runs before
// the application rules are checked. Stopping the event skips the rules:
// the event's result, a bool, decides (anything else is false).
func (t *Table[E]) OnBeforeRules(fn RulesCallback[E]) *Table[E] {
	return t.on(EventBeforeRules, func(ctx context.Context, ev *event.Event, e *E) error { return fn(ctx, ev, e, operationOf(ev)) })
}

// OnAfterRules adds a callback for Model.afterRules, which runs after the
// rules with their result. Stopping the event replaces the result with
// the event's, a bool (anything else is false).
func (t *Table[E]) OnAfterRules(fn AfterRulesCallback[E]) *Table[E] {
	return t.on(EventAfterRules, func(ctx context.Context, ev *event.Event, e *E) error {
		return fn(ctx, ev, e, operationOf(ev), resultOf(ev))
	})
}

// dispatch dispatches a table event with the table as its subject.
func (t *Table[E]) dispatch(ctx context.Context, name string, data map[string]any) (*event.Event, error) {
	return t.DispatchEvent(ctx, name, data, t)
}

// checkRules is RulesAwareTrait::checkRules: Model.beforeRules, the
// rules of mode, then Model.afterRules. A stopped event's result decides.
// options are the save's or delete's: the events get them, and the
// rules a copy (with "_sourceTable" when a hasMany is saving the entity,
// as its save options carry it).
func (t *Table[E]) checkRules(ctx context.Context, e *E, mode string, options Options) (bool, error) {
	ok, _, err := t.checkRulesState(ctx, e, mode, options)
	return ok, err
}

func (t *Table[E]) checkRulesState(ctx context.Context, e *E, mode string, options Options) (ok, overridden bool, err error) {
	if err := t.buildRules(ctx); err != nil {
		return false, false, err
	}
	ev, err := t.dispatch(ctx, EventBeforeRules, map[string]any{"entity": e, "operation": mode, "options": options})
	if err != nil {
		return false, false, err
	}
	if ev.IsStopped() {
		r, _ := ev.Result().(bool)
		return r, true, nil
	}
	result := true
	if rules := t.rulesChecker(); rules != nil {
		if result, err = rules.Check(ctx, e, mode, options); err != nil {
			return false, false, err
		}
	}
	ev, err = t.dispatch(ctx, EventAfterRules, map[string]any{"entity": e, "operation": mode, "options": options, "result": result})
	if err != nil {
		return false, false, err
	}
	if ev.IsStopped() {
		r, _ := ev.Result().(bool)
		return r, true, nil
	}
	return result, false, nil
}

// beforeSaveResult reads a stopped Model.beforeSave: true when the
// result is the entity (or another *E), false when it is nil or false,
// and an error for anything else (CakePHP asserts the same).
func beforeSaveResult[E any](ev *event.Event) (bool, error) {
	switch r := ev.Result().(type) {
	case nil:
		return false, nil
	case bool:
		if !r {
			return false, nil
		}
	case *E:
		return r != nil, nil
	}
	var want *E
	return false, fmt.Errorf("orm: the result for the `%s` event must be false or %s, got %s", EventBeforeSave, reflect.TypeOf(want), reflect.TypeOf(ev.Result()))
}
