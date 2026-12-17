package orm

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gocake-dev/gocake/event"
)

// Behavior is reusable table logic, CakePHP's Behavior. A behavior takes
// part in its table's events through the hook interfaces it implements
// (BeforeSaveHook, AfterSaveHook, BeforeDeleteHook, ...), or, when it is
// an event.Subscriber, through the bindings it returns; one that needs
// its table implements BehaviorInitializer. Its settings are its own
// typed fields (CakePHP's config array); priority and enabled are
// BehaviorOptions. Behaviors work on
// any entity type, so they see the entity as `any` (a pointer to the
// entity struct) and reach its fields by column name (ColumnValue,
// SetColumnValue).
type Behavior any

// AddBehavior loads b into the table's BehaviorRegistry under name,
// Table::addBehavior, and subscribes it to the table's events (unless
// BehaviorDisabled). Its listeners run after those attached before it,
// at the same priority: a behavior added in the constructor before the
// table's own callbacks (OnBeforeSave) runs before them, as CakePHP's
// Table subscribes itself after initialize() added the behaviors. A
// Load error (another behavior under name, a value that implements no
// hook, a failing InitializeBehavior) is a set-up mistake and panics;
// use Behaviors().Load to get it as an error.
func (t *Table[E]) AddBehavior(name string, b Behavior, opts ...BehaviorOption) *Table[E] {
	if err := t.behaviors.Load(name, b, opts...); err != nil {
		panic(err.Error())
	}
	return t
}

// HasBehavior reports whether a behavior is attached under name.
func (t *Table[E]) HasBehavior(name string) bool { return t.behaviors.Has(name) }

// GetBehavior returns the behavior attached under name,
// Table::getBehavior; the caller asserts its type to call its methods.
// A name nothing is attached under is ErrUnknownBehavior naming the
// table (Behaviors().Get reports it as a bool instead).
func (t *Table[E]) GetBehavior(name string) (Behavior, error) {
	if b, ok := t.behaviors.Get(name); ok {
		return b, nil
	}
	return nil, fmt.Errorf("%w: the `%s` behavior is not defined on `%s`", ErrUnknownBehavior, name, t.alias)
}

// RemoveBehavior unloads the behavior attached under name and detaches
// its listeners and finders, Table::removeBehavior. Like AddBehavior it
// is for setting a table up: an unknown name is a mistake and panics;
// use Behaviors().Unload to get it as an error.
func (t *Table[E]) RemoveBehavior(name string) *Table[E] {
	if err := t.behaviors.Unload(name); err != nil {
		panic(err.Error())
	}
	return t
}

// Behaviors returns the table's BehaviorRegistry, Table::behaviors().
func (t *Table[E]) Behaviors() *BehaviorRegistry { return t.behaviors }

// When says on which saves the Timestamp behavior sets a field.
type When string

// The values of When, as CakePHP's TimestampBehavior names them.
const (
	Always   When = "always"   // every save
	New      When = "new"      // inserts only
	Existing When = "existing" // updates only
)

// TimestampField is a column the Timestamp behavior maintains.
type TimestampField struct {
	Column string
	When   When
}

// TimestampBehavior sets date-time columns when entities are saved,
// CakePHP's TimestampBehavior: by default `created` on insert and
// `modified` on every save. A field is left alone when the entity has no
// such column or the field is dirty (set by the application), so an
// explicit value wins. The zero value is ready to use:
//
//	table.AddBehavior("Timestamp", &orm.TimestampBehavior{})
//
// It is safe for concurrent saves once loaded; set its fields before.
type TimestampBehavior struct {
	// Events maps an event name to the columns set when it is
	// dispatched, the `events` config; nil is DefaultTimestampEvents.
	// An event other than Model.beforeSave is one the application
	// dispatches on the table's event manager with the entity under
	// "entity" (and "isNew" when it knows; otherwise an entity never
	// read or saved counts as new).
	Events map[string][]TimestampField
	// KeepTimestamp reuses the first timestamp taken for every later
	// event (`refreshTimestamp` false); SetTimestamp turns it on.
	// Otherwise each event takes a fresh time.
	KeepTimestamp bool
	// Now returns the time to store; nil is the current time truncated to
	// the second, which is what a datetime column keeps.
	Now func() time.Time

	mu sync.Mutex
	ts time.Time
}

// DefaultTimestampEvents are the events of a TimestampBehavior without
// Events, CakePHP's default events configuration.
func DefaultTimestampEvents() map[string][]TimestampField {
	return map[string][]TimestampField{EventBeforeSave: {{"created", New}, {"modified", Always}}}
}

// TimestampsAt returns a TimestampBehavior configured for the conventional
// created_at / updated_at columns used across SQL and JSON API schemas.
func TimestampsAt() *TimestampBehavior {
	return &TimestampBehavior{
		Events: map[string][]TimestampField{
			EventBeforeSave: {
				{Column: "created_at", When: New},
				{Column: "updated_at", When: Always},
			},
		},
	}
}

// ApplyStringDefault sets data[field] = def inside an OnBeforeMarshal hook when
// field is absent or an empty/whitespace-only string. Non-string values (e.g.
// invalid JSON types) are left untouched so validators can reject them.
func ApplyStringDefault(data map[string]any, field, def string) {
	v, exists := data[field]
	if !exists {
		data[field] = def
		return
	}
	if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
		data[field] = def
	}
}

// NormalizeEmail trims and lowercases data[field] when it is present as a string.
func NormalizeEmail(data map[string]any, field string) {
	if s, ok := data[field].(string); ok {
		data[field] = strings.ToLower(strings.TrimSpace(s))
	}
}

// Errors of the TimestampBehavior.
var (
	// ErrInvalidWhen is returned for a When other than Always, New or
	// Existing.
	ErrInvalidWhen = errors.New(`When should be one of "always", "new" or "existing"`)
	// ErrTimestampColumnType is returned for a column whose entity field
	// is not a time.Time (or *time.Time): a string, or a database.Date,
	// as CakePHP accepts only DateTimeType columns.
	ErrTimestampColumnType = errors.New("orm: TimestampBehavior only supports date-time columns")
)

func (b *TimestampBehavior) events() map[string][]TimestampField {
	if b.Events == nil {
		return DefaultTimestampEvents()
	}
	return b.Events
}

// ImplementedEvents binds HandleEvent to each configured event,
// TimestampBehavior::implementedEvents.
func (b *TimestampBehavior) ImplementedEvents() []event.Binding {
	names := slices.Sorted(maps.Keys(b.events()))
	out := make([]event.Binding, len(names))
	for i, name := range names {
		out[i] = event.Bind(name, b)
	}
	return out
}

// HandleEvent sets the columns configured for ev's name on the entity in
// its "entity" data, TimestampBehavior::handleEvent. Every column it
// sets in one event gets the same time.
func (b *TimestampBehavior) HandleEvent(_ context.Context, ev *event.Event) error {
	entity := ev.Data("entity")
	isNew, ok := ev.Data("isNew").(bool)
	if !ok {
		isNew = handBuilt(entity)
	}
	var ts time.Time
	for _, f := range b.events()[ev.Name()] {
		switch f.When {
		case Always, New, Existing:
		default:
			return fmt.Errorf("%w. The passed value `%s` is invalid", ErrInvalidWhen, string(f.When))
		}
		if f.When != Always && (f.When == New) != isNew {
			continue
		}
		if err := b.updateField(entity, f.Column, &ts); err != nil {
			return err
		}
	}
	return nil
}

// Timestamp returns the time the behavior stores, TimestampBehavior::
// timestamp(): the one it took last, or a new one (from Now) when it has
// none or refresh is true.
func (b *TimestampBehavior) Timestamp(refresh bool) time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ts.IsZero() || refresh {
		b.ts = b.now()
	}
	return b.ts
}

// SetTimestamp makes ts the time the behavior stores from now on and
// sets KeepTimestamp, timestamp($ts).
func (b *TimestampBehavior) SetTimestamp(ts time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ts = ts
	b.KeepTimestamp = true
}

// Touch sets the Always and Existing columns of eventName (usually
// EventBeforeSave) on entity even when they are dirty, without saving,
// TimestampBehavior::touch: an entity whose row should look modified.
// It reports whether eventName has such a column.
func (b *TimestampBehavior) Touch(entity any, eventName string) (bool, error) {
	touched := false
	var ts time.Time
	for _, f := range b.events()[eventName] {
		if f.When != Always && f.When != Existing {
			continue
		}
		touched = true
		if d, ok := entity.(DirtyTracker); ok {
			d.SetDirty(f.Column, false)
		}
		if err := b.updateField(entity, f.Column, &ts); err != nil {
			return touched, err
		}
	}
	return touched, nil
}

// updateField sets column to the event's time (*ts, taken on first use)
// unless the entity lacks the column or it is dirty.
func (b *TimestampBehavior) updateField(entity any, column string, ts *time.Time) error {
	if d, ok := entity.(DirtyTracker); ok && d.IsDirty(column) {
		return nil
	}
	typ, ok := ColumnType(entity, column)
	if !ok {
		return nil
	}
	if typ != reflect.TypeFor[time.Time]() {
		return fmt.Errorf("%w: column %s is a %s", ErrTimestampColumnType, column, typ)
	}
	if ts.IsZero() {
		b.mu.Lock()
		keep := b.KeepTimestamp
		b.mu.Unlock()
		*ts = b.Timestamp(!keep)
	}
	return SetColumnValue(entity, column, *ts)
}

func (b *TimestampBehavior) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now().Truncate(time.Second)
}
