package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/gocake-dev/gocake/event"
)

// DefaultSoftDeleteField is the default timestamp column managed by
// SoftDeleteBehavior.
const DefaultSoftDeleteField = "deleted_at"

// SoftDeletePriority is the low listener priority used by SoftDeleteBehavior
// on Model.beforeDelete so application OnBeforeDelete guards and other
// behaviors at event.DefaultPriority run before soft-deletion stops physical
// DELETE propagation.
const SoftDeletePriority = 1000

const (
	optWithTrashed = "_withTrashed"
	optOnlyTrashed = "_onlyTrashed"
	optHardDelete  = "_hardDelete"
)

// ErrNoSoftDeleteBehavior is returned by Table.Restore / Restore when no
// SoftDeleteBehavior is attached to the table.
var ErrNoSoftDeleteBehavior = errors.New("orm: table does not have a SoftDeleteBehavior attached")

// WithTrashed returns FindOptions instructing SoftDeleteBehavior to include
// both active and soft-deleted rows in the query:
//
//	users.Find().ApplyOptions(orm.WithTrashed()).All(ctx)
func WithTrashed() FindOptions {
	return FindOptions{Custom: map[string]any{optWithTrashed: true}}
}

// OnlyTrashed returns FindOptions instructing SoftDeleteBehavior to return
// only soft-deleted rows (<alias>.<field> IS NOT NULL):
//
//	users.Find().ApplyOptions(orm.OnlyTrashed()).All(ctx)
func OnlyTrashed() FindOptions {
	return FindOptions{Custom: map[string]any{optOnlyTrashed: true}}
}

// HardDelete returns a DeleteOption that bypasses SoftDeleteBehavior and
// executes a physical SQL DELETE statement.
func HardDelete() DeleteOption {
	return WithOption(optHardDelete, true)
}

// SoftDeleteBehavior intercepts Table.Delete to stamp a nullable timestamp
// column (default "deleted_at") instead of physically removing the row, and
// automatically filters soft-deleted rows out of queries (including eager
// loaded associations) unless WithTrashed() or OnlyTrashed() is applied.
//
// Its Model.beforeDelete listener runs at SoftDeletePriority (1000) so
// application OnBeforeDelete guards at default priority always execute first.
// Concurrent or repeated deletes on an already-soft-deleted row are guarded by
// WHERE <pk> = ? AND <field> IS NULL and return (false, nil) without
// overwriting deleted_at or re-running Scrub/Model.afterDelete.
//
// Set Scrub to erase or anonymize PII fields in the same database transaction
// before completing the soft-delete (GDPR Art. 17 erasure-on-delete). Set
// Cascade to true to also trigger dependent association cascades inside the
// soft-delete transaction. Note that Table.DeleteAll bypasses entity callbacks
// by design (matching CakePHP); use Table.UpdateAll for bulk soft-deletes.
type SoftDeleteBehavior struct {
	// Field is the nullable datetime/timestamp column name (default "deleted_at").
	Field string
	// Now returns the deletion timestamp; nil uses time.Now().UTC().Truncate(time.Second).
	Now func() time.Time
	// Scrub optionally runs inside the Delete transaction after atomically
	// claiming the soft-delete (WHERE <field> IS NULL) so PII fields can be
	// erased/anonymized atomically. Any column modified on entity is persisted
	// in the same transaction; returning an error rolls back the soft-delete.
	Scrub func(ctx context.Context, entity any) error
	// Cascade triggers dependent association cascades (e.g. HasMany with
	// Dependent: true, CascadeCallbacks: true) inside the soft-delete transaction.
	Cascade bool

	table AnyTable
}

// FieldName returns the configured soft-delete column name (defaulting to
// DefaultSoftDeleteField).
func (b *SoftDeleteBehavior) FieldName() string {
	if b != nil && b.Field != "" {
		return b.Field
	}
	return DefaultSoftDeleteField
}

func (b *SoftDeleteBehavior) now() time.Time {
	if b != nil && b.Now != nil {
		return b.Now()
	}
	return time.Now().UTC().Truncate(time.Second)
}

// InitializeBehavior records the table this behavior is attached to.
func (b *SoftDeleteBehavior) InitializeBehavior(table AnyTable) error {
	b.table = table
	return nil
}

// ImplementedEvents binds Model.beforeFind at default priority and
// Model.beforeDelete at SoftDeletePriority so application OnBeforeDelete guards
// always run before SoftDeleteBehavior intercepts the delete.
func (b *SoftDeleteBehavior) ImplementedEvents() []event.Binding {
	return []event.Binding{
		event.Bind(EventBeforeFind, event.Func(func(ctx context.Context, ev *event.Event) error {
			return b.BeforeFind(ctx, ev, ev.Data("query"), primaryOf(ev))
		})),
		event.Bind(EventBeforeDelete, event.Func(func(ctx context.Context, ev *event.Event) error {
			return b.BeforeDelete(ctx, ev, ev.Data("entity"))
		}), event.Priority(SoftDeletePriority)),
	}
}

type softDeleteQuery interface {
	Options() map[string]any
	addSoftDeleteCondition(cond map[string]any)
}

func (q *Query[E]) addSoftDeleteCondition(cond map[string]any) {
	q.Where(cond)
}

type softDeleteTable interface {
	AnyTable
	softDeleteUpdate(ctx context.Context, entity any, field string, ts time.Time, scrub func(context.Context, any) error, cascade bool, o Options) (bool, error)
}

// BeforeFind automatically adds <alias>.<field> IS NULL unless WithTrashed()
// or OnlyTrashed() is set in the query options.
func (b *SoftDeleteBehavior) BeforeFind(_ context.Context, _ *event.Event, query any, _ bool) error {
	sq, ok := query.(softDeleteQuery)
	if !ok || b.table == nil {
		return nil
	}
	opts := sq.Options()
	onlyTrashed, _ := opts[optOnlyTrashed].(bool)
	withTrashed, _ := opts[optWithTrashed].(bool)

	col := b.table.Alias() + "." + b.FieldName()
	switch {
	case onlyTrashed:
		sq.addSoftDeleteCondition(map[string]any{col + " IS NOT": nil})
	case !withTrashed:
		sq.addSoftDeleteCondition(map[string]any{col + " IS": nil})
	}
	return nil
}

// BeforeDelete intercepts Table.Delete (unless HardDelete() was passed),
// atomically claims the row with WHERE <pk> = ? AND <field> IS NULL, runs
// optional Scrub and dependent cascades in the same transaction, and stops
// physical DELETE propagation.
func (b *SoftDeleteBehavior) BeforeDelete(ctx context.Context, ev *event.Event, entity any) error {
	opts := OptionsOf(ev)
	if opts.flag(optHardDelete, false) {
		return nil
	}
	st, ok := b.table.(softDeleteTable)
	if !ok {
		return fmt.Errorf("orm: SoftDeleteBehavior requires a Table")
	}

	field := b.FieldName()
	ts := b.now()

	updated, err := st.softDeleteUpdate(ctx, entity, field, ts, b.Scrub, b.Cascade, opts)
	if err != nil {
		return err
	}
	ev.SetResult(updated)
	ev.StopPropagation()
	return nil
}

// softDeleteUpdate atomically claims the row (WHERE <pk> = ? AND <field> IS NULL)
// inside the Delete transaction, runs optional scrub and cascades, persists
// any scrubbed columns, and dispatches Model.afterDelete.
func (t *Table[E]) softDeleteUpdate(
	ctx context.Context,
	entity any,
	field string,
	ts time.Time,
	scrub func(context.Context, any) error,
	cascade bool,
	o Options,
) (bool, error) {
	e, ok := entity.(*E)
	if !ok || e == nil {
		return false, fmt.Errorf("orm: soft delete on %s: unexpected entity %T", t.alias, entity)
	}
	types, err := t.columnTypes(ctx)
	if err != nil {
		return false, err
	}
	conn, err := t.Connection()
	if err != nil {
		return false, err
	}
	fields, err := attributesOf(reflect.TypeFor[E]())
	if err != nil {
		return false, err
	}

	pks, _ := t.keyFields(e)
	key, err := t.boundKey(types, pks)
	if err != nil {
		return false, err
	}
	dbTS, err := types.toDatabase(field, ts)
	if err != nil {
		return false, fmt.Errorf("%s.%s: %w", t.alias, field, err)
	}

	// Atomically claim the row only if it has not already been soft-deleted.
	conds := t.keyConditions(key, unqualified)
	conds[field+" IS"] = nil
	res, err := conn.UpdateQuery(t.table).
		Set(field, dbTS).
		Where(conds).
		Execute(ctx)
	if err != nil {
		return false, fmt.Errorf("%s: %w", t.alias, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("%s: %w", t.alias, err)
	}
	if n == 0 {
		return false, nil
	}

	if cascade {
		if err := cascadeDeletes(ctx, t.associationList(), e, o.nested()); err != nil {
			return false, err
		}
	}

	if scrub != nil {
		if err := scrub(ctx, e); err != nil {
			return false, err
		}
		syncSnapshotDirty(e, fields)
		v := reflect.ValueOf(e).Elem()
		q := conn.UpdateQuery(t.table)
		hasScrubUpdates := false
		for _, f := range fields {
			if t.isKey(f.column) || f.column == field {
				continue
			}
			fv := v.FieldByIndex(f.index)
			if columnDirty(e, fv, f.column, false) {
				val, convErr := columnValue(fv)
				if convErr == nil {
					val, convErr = types.toDatabase(f.column, val)
				}
				if convErr != nil {
					return false, fmt.Errorf("%s.%s: %w", t.alias, f.column, convErr)
				}
				q.Set(f.column, val)
				hasScrubUpdates = true
			}
		}
		if hasScrubUpdates {
			if _, err := q.Where(t.keyConditions(key, unqualified)).Execute(ctx); err != nil {
				return false, fmt.Errorf("%s: %w", t.alias, err)
			}
		}
	}

	if err := SetColumnValue(e, field, ts); err != nil {
		return false, err
	}
	if _, err := t.dispatch(ctx, EventAfterDelete, map[string]any{"entity": e, "options": o}); err != nil {
		return false, err
	}
	if d, ok := any(e).(DirtyTracker); ok {
		d.Clean()
	}
	snapshotEntity(e, fields)
	return true, nil
}

func (t *Table[E]) softDeleteBehavior() *SoftDeleteBehavior {
	for _, name := range t.behaviors.Loaded() {
		b, ok := t.behaviors.Get(name)
		if !ok {
			continue
		}
		if sdb, ok := b.(*SoftDeleteBehavior); ok {
			return sdb
		}
	}
	return nil
}

// Restore clears the SoftDeleteBehavior's timestamp column on e in the
// database and on the in-memory entity, returning true when a soft-deleted row
// was restored.
func (t *Table[E]) Restore(ctx context.Context, e *E) (bool, error) {
	if e == nil {
		return false, fmt.Errorf("orm: Restore on %s: entity is nil", t.alias)
	}
	sdb := t.softDeleteBehavior()
	if sdb == nil {
		return false, fmt.Errorf("%w on %s", ErrNoSoftDeleteBehavior, t.alias)
	}
	if !t.hasKey(e) {
		return false, fmt.Errorf("orm: %s: restoring requires all primary key values", t.alias)
	}
	field := sdb.FieldName()
	types, err := t.columnTypes(ctx)
	if err != nil {
		return false, err
	}
	conn, err := t.Connection()
	if err != nil {
		return false, err
	}
	pks, _ := t.keyFields(e)
	key, err := t.boundKey(types, pks)
	if err != nil {
		return false, err
	}
	conds := t.keyConditions(key, unqualified)
	conds[field+" IS NOT"] = nil

	var restored bool
	run := func(txCtx context.Context) error {
		res, execErr := conn.UpdateQuery(t.table).
			Set(field, nil).
			Where(conds).
			Execute(txCtx)
		if execErr != nil {
			return fmt.Errorf("%s: %w", t.alias, execErr)
		}
		n, raErr := res.RowsAffected()
		if raErr != nil {
			return fmt.Errorf("%s: %w", t.alias, raErr)
		}
		restored = n > 0
		return nil
	}
	if conn.InTransaction(ctx) {
		err = run(ctx)
	} else {
		err = conn.Transactional(ctx, run)
	}
	if err != nil {
		return false, err
	}
	if restored {
		if err := SetColumnValue(e, field, nil); err != nil {
			return true, err
		}
		if d, ok := any(e).(DirtyTracker); ok {
			d.SetDirty(field, false)
		}
		if fields, err := attributesOf(reflect.TypeFor[E]()); err == nil {
			snapshotEntity(e, fields)
		}
	}
	return restored, nil
}

// Restore clears the SoftDeleteBehavior's deleted_at column for entity on table.
func Restore[E any](ctx context.Context, table *Table[E], entity *E) (bool, error) {
	if table == nil {
		return false, fmt.Errorf("orm: Restore requires a non-nil table")
	}
	return table.Restore(ctx, entity)
}
