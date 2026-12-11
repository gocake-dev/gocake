---
title: "Events"
linkTitle: "Events"
group: "Digging Deeper"
weight: 20
description: "The event package: named events with a subject and data, managers that call listeners by priority, subscribers, the global manager, event lists, conditional listeners, and the events of ORM tables."
---

The package `github.com/gocake-dev/gocake/event` lets one part of an
application announce what it does and other parts react, without the two
importing each other. It is the counterpart of CakePHP's `Cake\Event`.

| CakePHP | gocake |
|---|---|
| `new Event($name, $subject, $data)` | `event.New(name, subject, data)` |
| `EventManager`, `EventManager::instance()` | `event.Manager`, `event.Instance()` / `event.SetInstance` |
| a callable listener | an `event.Listener`; wrap a function with `event.Func` |
| `EventListenerInterface::implementedEvents()` | `event.Subscriber`: `ImplementedEvents() []event.Binding` |
| `['priority' => 5]` | `event.Priority(5)` |
| `EventDispatcherTrait` | embed `event.Dispatcher` |
| `EventList` | `event.List` |
| `ConditionDecorator`, `SubjectFilterDecorator` | `event.ConditionDecorator`, `event.NewSubjectFilter` |

## Dispatching events

An event has a name, a subject (the value it is about, usually the one
dispatching it) and data. A type that dispatches events embeds
`event.Dispatcher`, which creates its manager on first use;
`DispatchEvent` builds the event, calls the listeners and returns the
event, so the caller can see whether a listener stopped it and what result
it left:

```go
// Orders places orders and announces them through its own event manager.
type Orders struct {
	event.Dispatcher
}

// ErrRejected is returned by Place when a listener vetoed the order.
var ErrRejected = errors.New("order rejected")

// Place dispatches Order.beforePlace, which a listener may stop to refuse the
// order, then Order.afterPlace.
func (s *Orders) Place(ctx context.Context, o *Order) error {
	before, err := s.DispatchEvent(ctx, "Order.beforePlace", nil, o)
	if err != nil {
		return err
	}
	if before.IsStopped() {
		return fmt.Errorf("%w: %v", ErrRejected, before.Result())
	}
	_, err = s.DispatchEvent(ctx, "Order.afterPlace", map[string]any{"total": o.Total}, o)
	return err
}
```

`Manager.Dispatch(ctx, e)` dispatches an event you built yourself.

## Listeners

A listener has a method `HandleEvent(ctx, e) error`. `event.Func` turns a
function into one. Listeners run one after the other, lowest priority
first (the default is `event.DefaultPriority`, 10), and in the order they
were attached within a priority. A listener ends the dispatch in one of
three ways:

- `e.StopPropagation()`: no further listener runs;
- `e.SetResult(false)`: the same, once the listener returns; any other
  result is simply left on the event for the dispatcher;
- returning an error: `Dispatch` returns it straight away (where a
  CakePHP listener would throw).

```go
// Limit refuses orders above a total: a result of false stops the event.
func Limit(max int) event.Listener {
	return event.Func(func(_ context.Context, e *event.Event) error {
		if e.Subject().(*Order).Total > max {
			e.SetResult(false)
		}
		return nil
	})
}
```

`m.On(name, l, opts...)` attaches a listener, `m.Off(name, l)` detaches it
from one event, `m.OffAll(l)` from every event, and `m.OffEvent(name)`
removes every listener of an event. Listeners are found again by identity,
so keep the value `event.Func` returned to detach it later; a listener of
a type Go cannot compare is never matched.

## Subscribers

A subscriber attaches several listeners at once. `Subscribe` attaches what
its `ImplementedEvents` returns, and `Unsubscribe` (or `UnsubscribeFrom`
for one event) detaches everything that subscriber attached, so method
values made afresh in each call are fine:

```go
// ImplementedEvents binds the audit's listeners to the order events; the
// first runs early, before the listeners at the default priority.
func (a *Audit) ImplementedEvents() []event.Binding {
	return []event.Binding{
		event.Bind("Order.beforePlace", event.Func(a.before), event.Priority(1)),
		event.Bind("Order.afterPlace", event.Func(a.after)),
	}
}
```

```go
func TestOrdersAnnounceAndVeto(t *testing.T) {
	ctx := context.Background()
	orders := &Orders{}
	audit := &Audit{}
	orders.EventManager().Subscribe(audit).On("Order.beforePlace", Limit(100))
```

## The global manager

`event.Instance()` is the application-wide manager. Its listeners hear the
events of every other manager too, merged into the same priority order
(at equal priority the global listeners go first). Tests replace it with
`event.SetInstance(event.NewManager())` and put the old one back
afterwards.

## Recording events

A manager given an `event.List` with `SetEventList` records each event it
dispatches; the global manager's list also records the events of every
other manager. `HasEvent`, `Events` and `Len` let a test check what was
dispatched, and `Flush` empties the list:

```go
func TestGlobalListenerHearsEveryManager(t *testing.T) {
	old := event.Instance()
	t.Cleanup(func() { event.SetInstance(old) })
	global := event.SetInstance(event.NewManager())
	global.SetEventList(event.NewList())

	if err := (&Orders{}).Place(context.Background(), &Order{ID: 7}); err != nil {
		t.Fatal(err)
	}
	if !global.EventList().HasEvent("Order.afterPlace") {
		t.Error("the global list missed the order")
	}
}
```

`Manager.DebugInfo()` summarises a manager: listener counts per event
name and the recorded events.

## Conditional listeners

`event.ConditionDecorator` wraps a listener with `If` and `Unless`
functions of the event; `event.NewSubjectFilter(l, (*Order)(nil))` lets
through only events whose subject has one of the given types. Attach the
decorator's pointer like any other listener.

## Table events

An `orm.Table` embeds `event.Dispatcher`: `Save` and `Delete` dispatch
`Model.beforeRules`, `Model.afterRules`, `Model.beforeSave`,
`Model.afterSave`, `Model.afterSaveCommit`, `Model.beforeDelete`,
`Model.afterDelete` and `Model.afterDeleteCommit` (the constants
`orm.EventBeforeSave` and so on) through its manager, with the table as
the subject and the entity as `"entity"` in the data. A table's own
callbacks are typed: `OnBeforeSave`, `OnAfterSave`, `OnAfterSaveCommit`,
`OnBeforeDelete`, `OnAfterDelete`, `OnAfterDeleteCommit`,
`OnBeforeRules` and `OnAfterRules` receive the event and the entity as
`*E`. Attach them in the table's constructor:

```go
// NewPostsTable returns the posts table of connection.
func NewPostsTable(connection string) *PostsTable {
	t := &PostsTable{Table: orm.NewTable[Post](orm.TableConfig{Alias: "Posts", Connection: connection}), History: &History{}, Timestamp: &orm.TimestampBehavior{}}
	t.AddBehavior("Timestamp", t.Timestamp)
	t.AddBehavior("History", t.History)
	t.AddBehavior("Titles", Titles{})
	t.OnBeforeSave(t.beforeSave)
	t.OnAfterSaveCommit(t.afterSaveCommit)
	t.OnBeforeDelete(t.beforeDelete)
	t.OnBeforeMarshal(t.beforeMarshal)
	t.OnBeforeFind(t.beforeFind)
	t.EventManager().Subscribe(orm.Hooks(t))
	return t
}
```

An error from a callback ends the save or delete, rolls its transaction
back and is returned. Stopping the event is the quiet way to refuse:
`Delete` then returns false (or the event's result, when it is `true`),
and a stopped `Model.beforeSave` makes `Save` return false, or true
without writing when the callback set the entity as the result.

```go
// beforeDelete keeps locked posts: stopping the event makes Delete
// return false without deleting.
func (t *PostsTable) beforeDelete(_ context.Context, ev *event.Event, p *Post) error {
	if p.Locked {
		ev.StopPropagation()
	}
	return nil
}
```

`Model.afterSave` and `Model.afterDelete` run inside the transaction;
the `...Commit` events run after the transaction that `Save` or `Delete`
opened is committed, and not at all inside a caller's transaction or for
the associated rows saved or deleted with the entity. Work that must not
happen for a change that can still be rolled back, such as sending mail,
belongs there:

```go
// afterSaveCommit sends a notice once the new post is committed.
func (t *PostsTable) afterSaveCommit(_ context.Context, _ *event.Event, p *Post, isNew bool) error {
	if isNew {
		t.Outbox = append(t.Outbox, "published "+p.Slug)
	}
	return nil
}
```

The row is committed before `Model.afterSaveCommit` runs, so an error
its listener returns does not undo anything: `Save` returns true with the
error, and the entity is clean all the same. A `Save` the listener runs
is a separate operation, which rolls back on its own when it fails.

Finding and marshalling have their events too. `Model.beforeFind` runs
once before a query reads anything (`All`, `First`, `Count`), with the
query and `primary`, which is false for the queries `Contain` runs on an
associated table. The listener can read the custom options the find was
given (`FindOptions.Custom`, through `ApplyOptions` or `GetOptions`) with
`q.Options()`; the event's `"options"` data holds a copy of them, which is
how a behavior, seeing the query as `any`, reads them. Changing that copy
does not change the query's options. `OnBeforeFind` may change the query,
or answer it without the database by calling `q.SetResult(rows)` and
stopping the event (a cache does this):

```go
// beforeFind hides locked posts from every find on the table unless the
// find was given the custom option withLocked; a query loading posts as a
// contained association (primary false) is left alone.
func (t *PostsTable) beforeFind(_ context.Context, _ *event.Event, q *orm.Query[Post], primary bool) error {
	if primary && q.Options()["withLocked"] != true {
		q.Where(map[string]any{t.AliasField("locked"): false})
	}
	return nil
}
```

`NewEntity` and `PatchEntity` dispatch `Model.beforeMarshal` with a copy
of the request data, which `OnBeforeMarshal` may change before it is
validated, and `Model.afterMarshal` with the finished entity
(`OnAfterMarshal`). An association marshalling nested data dispatches
them on its target table. The callback also gets the marshalling's
options (`*orm.MarshalEventOptions`): whether and with which validator
the data is validated, the associations whose data is read, and the
association the entity is marshalled through (nil for the table's own
`NewEntity`). Changing `Validate`, `Validator` or `Associated` changes
how the data is read.

```go
// beforeMarshal trims the title a form sends, before it is validated and
// set on the entity; a draft (draft=1) is not validated.
func (t *PostsTable) beforeMarshal(_ context.Context, _ *event.Event, data map[string]any, options *orm.MarshalEventOptions) error {
	if data["draft"] == "1" {
		options.Validate = false
	}
	if title, ok := data["title"].(string); ok {
		data["title"] = strings.TrimSpace(title)
	}
	return nil
}
```

`Model.buildValidator` runs once for each validator, the first time it
is used, and `Model.buildRules` once, before the first rules check: they
let a listener add validation rules and application rules
(`OnBuildValidator`, `OnBuildRules`). A listener's error is returned and
the event comes again on the next use. Every table made dispatches
`Model.initialize`, which a listener on the global manager hears.

Methods of the table type itself can be the listeners: `orm.Hooks(t)`
binds each hook method the value has (`BeforeFind`, `BeforeMarshal`,
`BuildValidator`, `BeforeSave`, ...) to its event, and the constructor
subscribes it with `t.EventManager().Subscribe(orm.Hooks(t))`:

```go
// BuildValidator is a hook method, subscribed by orm.Hooks: it adds the
// title's rules to the default validator the first time it is used.
func (t *PostsTable) BuildValidator(_ context.Context, _ *event.Event, v *validation.Validator, name string) error {
	if name == orm.DefaultValidator {
		v.NotBlank("title").MaxLength("title", 50)
	}
	return nil
}
```

A behavior works on any table, so its hooks (`BeforeSave`, `AfterSave`,
`AfterSaveCommit`, `BeforeDelete`, `AfterDelete`, `AfterDeleteCommit`,
`BeforeRules`, `AfterRules`, `BeforeFind`, `BeforeMarshal`,
`AfterMarshal`, `BuildValidator`, `BuildRules`) see the entity, query
and rules as `any` and reach an entity's fields by column name. `AddBehavior` subscribes each hook the value has; a
behavior that is an `event.Subscriber` chooses its own bindings and
priorities instead. Listeners run in the order they were attached, so a
behavior added before the table's callbacks runs before them.

```go
// AfterDelete records the id of the deleted entity, and the reason the
// delete was given as a custom option.
func (h *History) AfterDelete(_ context.Context, ev *event.Event, entity any) error {
	id, _ := orm.ColumnValue(entity, "id")
	h.mu.Lock()
	defer h.mu.Unlock()
	h.Deleted = append(h.Deleted, id)
	if reason, ok := orm.OptionsOf(ev)["reason"].(string); ok {
		h.Reasons = append(h.Reasons, reason)
	}
	return nil
}
```

The save and delete events carry the operation's options, which
`orm.OptionsOf(ev)` returns as an `orm.Options` map: `"atomic"`,
`"checkRules"`, `"_primary"` (false when an association saves or deletes
a row for another one, such as a cascade) and the custom values given
with `orm.WithOption`. `Save`, `Delete`, and an association's `Link`,
`ReplaceLinks`, `Replace` and `Unlink` accept `WithOption`, and the saves
and deletes they run for associated rows get the same values. `Save` and
`Delete` also take `orm.Atomic(false)`, to run without a transaction of
their own, and `orm.CheckRules(false)`, to skip the rules. A non-atomic
save keeps what it wrote: an associated row that cannot be saved (a
hasMany child, a junction row) keeps its errors and the others are saved
anyway, and `Model.afterSaveCommit` runs for the primary save only, once
no caller's transaction is open:

```go
// Retract deletes the post, giving its listeners the reason as the
// custom option "reason".
func (t *PostsTable) Retract(ctx context.Context, p *Post, reason string) (bool, error) {
	return t.Delete(ctx, p, orm.WithOption("reason", reason))
}
```

A table keeps its behaviors in a registry, `Behaviors()`: `Load(name,
b, opts...)` (what `AddBehavior` calls), `Set` to replace one, `Unload`
to detach one, `Get` to reach one and call its methods after a type
assertion, `Has` and `Loaded`. On the table itself, `HasBehavior`,
`GetBehavior` (an `orm.ErrUnknownBehavior` naming the table when the
behavior is not there) and `RemoveBehavior` (which, like `AddBehavior`,
chains and panics on a mistake) are the set-up forms of the same calls.
`orm.BehaviorPriority(p)` binds a
behavior's hooks at another priority than the default, and
`orm.BehaviorDisabled()` registers it without subscribing it. A
behavior that needs its table (to run queries of its own) implements
`InitializeBehavior(table orm.AnyTable) error`, which `Load` calls
first. Unloading a behavior for a moment switches it off:

```go
// WithoutHistory runs fn with the History behavior unloaded, so the
// deletes fn makes are not recorded, and loads it again afterwards.
func (t *PostsTable) WithoutHistory(fn func() error) error {
	if err := t.Behaviors().Unload("History"); err != nil {
		return err
	}
	err := fn()
	return errors.Join(err, t.Behaviors().Load("History", t.History))
}
```

A behavior also gives tables finders: each exported method named
`Find<Name>` with the signature `func(q orm.AnyQuery, args ...any)
(orm.AnyQuery, error)` is the finder `<name>`, and a query applies it with
`Find(name, args...)`. `orm.AnyQuery` is the query without its entity
type, with the same builder methods. Finder names ignore case; two
behaviors offering the same name is an error when the second one loads,
unless `orm.BehaviorFinders(map[string]string{"alias": "FindName"})`
renames its finders (an empty map turns them off). An unknown finder, or
one that fails, is returned by the query's `All`, `First` or `Count`.

```go
// FindTitled narrows the query to the rows whose title is its argument.
func (Titles) FindTitled(q orm.AnyQuery, args ...any) (orm.AnyQuery, error) {
	if len(args) != 1 {
		return nil, errors.New("titled: give one title")
	}
	return q.Where(map[string]any{q.Table().Alias() + ".title": args[0]}), nil
}
```

`orm.TimestampBehavior` is a behavior that is an `event.Subscriber`:
it binds each event of its `Events` map (by default `Model.beforeSave`
setting `created` on inserts and `modified` on every save) to
`HandleEvent`, so an event of your own, dispatched on the table's
manager with the entity under `"entity"`, can stamp other columns. Its
`Touch(entity, eventName)` sets the update columns of an event without
saving; `Timestamp(refresh)` and `SetTimestamp(ts)` read and fix the
time it stores, and `Now` replaces its clock in tests.

```go
// Bump moves the post's modified time to now and saves it, though none of
// its fields changed: Touch sets the Timestamp behavior's update columns
// and marks them dirty, so the save writes them.
func (t *PostsTable) Bump(ctx context.Context, p *Post) error {
	if _, err := t.Timestamp.Touch(p, orm.EventBeforeSave); err != nil {
		return err
	}
	_, err := t.Save(ctx, p)
	return err
}
```

`orm.CounterCacheBehavior` keeps a count of a table's rows in the rows
they belong to. `Counters` maps an association's name to its counters,
each an `orm.Counter`: the target's `Field`, optional `Conditions` and
`Finder` narrowing what is counted, `IgnoreDirty` to keep a value the
same save writes on the associated entity, and `Count`, a func that
computes the value itself (returning nil leaves the counter alone).
After every save and delete the counter is recounted on the row the
foreign key points to, and on the row the stored record pointed to
when that differs, however the key was changed: a patch, a plain
assignment, a newly set parent entity, or another listener. The count runs as a subquery of the `UPDATE` unless
`NoSubquery` is set.

```go
// NewBooksTable returns the books table of connection, belonging to
// writers: saving or deleting a book counts its writer's books again.
func NewBooksTable(connection string, writers *orm.Table[Writer]) *BooksTable {
	t := &BooksTable{Table: orm.NewTable[Book](orm.TableConfig{Alias: "Books", Connection: connection})}
	orm.AddBelongsTo(t.Table, "Writers", writers, orm.BelongsToConfig{})
	t.Counts = &orm.CounterCacheBehavior{Counters: map[string][]orm.Counter{
		"Writers": {{Field: "book_count"}},
	}}
	t.AddBehavior("CounterCache", t.Counts)
	return t
}
```

A save or delete given a context from `orm.WithoutCounterCache(ctx)`
counts nothing, and `UpdateCounterCache(ctx, association, limit, page)`
recounts every target row (an empty association means all of them, a
zero limit 100 rows at a time, a zero page every page), which suits a
bulk import:

```go
// Import saves many books without counting after each one, then counts
// every writer's books once.
func (t *BooksTable) Import(ctx context.Context, books []*Book) error {
	quiet := orm.WithoutCounterCache(ctx)
	for _, b := range books {
		if _, err := t.Save(quiet, b); err != nil {
			return err
		}
	}
	return t.Counts.UpdateCounterCache(ctx, "Writers", 0, 0)
}
```

## Differences from CakePHP

- Event data is not spread into the listener's arguments: listeners read
  it with `e.Data(key)`.
- A listener cannot return a value as its result (deprecated in CakePHP
  5.2); it calls `e.SetResult`.
- `e.Subject()` returns nil for an event without a subject, where CakePHP
  throws.
- A table event's data has no `"options"` (Save and Delete take no
  options yet); the save events carry `"isNew"` instead, since a Go
  entity has no new flag. A table's own methods are not found by name:
  attach them with the `On...` methods, or subscribe `orm.Hooks(t)`.
- The `ignoreCounterCache` save and delete option is a context,
  `orm.WithoutCounterCache(ctx)`, which also reaches the saves of
  associated entities. A counter's closure is a `Count` func returning
  nil instead of `false`. Since a Go entity keeps no original values, the
  counter cache reads the stored foreign key before an update changes it.
- `Model.buildValidator` runs for a validator set with `SetValidator`
  too (on its first use): gocake has no `validation<Name>` methods, so
  `SetValidator` is where validators are built. `Model.buildRules` runs
  before the first rules check rather than when the rules are first
  asked for, so behaviors added after the constructor's `Rules()` still
  hear it. `Model.initialize` runs before the application's constructor
  has set the table up.
- Behaviors are values the application builds and configures through
  their fields, not class names with a config array, and their methods
  are called on the behavior (`Behaviors().Get`), never on the table.
  A behavior finder takes its arguments as `args ...any`, not named
  arguments or an options array.
- `MatchingListeners(pattern)` matches the pattern as a plain substring,
  as CakePHP does after quoting it, and returns a map.
