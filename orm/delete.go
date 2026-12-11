package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/gocake-dev/gocake/database"
)

// Delete removes the row of e, Table::delete. It returns false, and deletes nothing, when e is
// new (IsNew), when a delete rule (RulesChecker.
// AddDelete) is broken, or when no row had e's key. An error means the
// database refused, or that a stored e misses a key value (nil, or left
// out by a partial select). The rules and the delete run in one
// transaction (unless Atomic(false)).
// Before the row, the associations remove what depends on it (a
// belongsToMany its junction rows), in the same transaction.
// Model.beforeRules/afterRules, Model.beforeDelete (after the rules,
// before the cascades; see OnBeforeDelete) and Model.afterDelete run in
// the transaction, Model.afterDeleteCommit after Delete's own transaction
// committed. When Delete returns
// false the transaction is rolled back, so the cascades are undone; inside
// a caller's transaction that makes the caller's commit fail
// (database.ErrNestedTransactionRollback), as in CakePHP.
//
// opts are CakePHP's $options: Atomic(false) runs without the
// transaction, CheckRules(false) skips the rules, and WithOption values
// reach the listeners (OptionsOf) and the cascades' deletes.
func (t *Table[E]) Delete(ctx context.Context, e *E, opts ...DeleteOption) (bool, error) {
	return t.delete(ctx, e, newDeleteOptions(opts))
}

// delete is Delete with its options, Table::delete; a cascade calls it
// with its source's options (nested).
func (t *Table[E]) delete(ctx context.Context, e *E, o Options) (bool, error) {
	if e == nil {
		return false, fmt.Errorf("orm: Delete on %s: entity is nil", t.alias)
	}
	if ok, err := t.deletable(e); !ok || err != nil {
		return false, err
	}
	types, err := t.columnTypes(ctx)
	if err != nil {
		return false, err
	}
	conn, err := t.Connection()
	if err != nil {
		return false, err
	}
	atomic, primary := o.flag("atomic", true), o.flag("_primary", true)
	ctx = withCallbackState(ctx)
	process := func(ctx context.Context) error {
		return t.processDelete(ctx, conn, types, e, o)
	}
	if atomic {
		err = conn.Transactional(ctx, process)
	} else {
		err = process(ctx)
	}
	if errors.Is(err, errDeleteAborted) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// _transactionCommitted: no caller's transaction is open, and the
	// delete had its own or is the primary one.
	if !conn.InTransaction(ctx) && (atomic || primary) {
		if _, err := t.dispatch(detachOperation(ctx), EventAfterDeleteCommit, map[string]any{"entity": e, "options": o}); err != nil {
			return true, wrapAfterCommit(EventAfterDeleteCommit, err)
		}
	}
	return true, nil
}

// deletable is the start of Table::_processDelete: false for a new e,
// which has no row, and an error when a stored e misses a key value.
func (t *Table[E]) deletable(e *E) (bool, error) {
	if t.IsNew(e) {
		return false, nil
	}
	if !t.hasKey(e) {
		return false, fmt.Errorf("orm: %s: deleting requires all primary key values", t.alias)
	}
	return true, nil
}

// processDelete is the rest of Table::_processDelete for a deletable e:
// the rules, beforeDelete, the cascades, the DELETE and afterDelete.
// It returns errDeleteAborted where PHP returns false.
func (t *Table[E]) processDelete(ctx context.Context, conn *database.Connection, types *columnTypes, e *E, o Options) error {
	data := map[string]any{"entity": e, "options": o}
	if o.flag("checkRules", true) {
		ok, err := t.checkRules(ctx, e, RulesDelete, o)
		if err != nil {
			return err
		}
		if !ok {
			return errDeleteAborted
		}
	}
	ev, err := t.dispatch(ctx, EventBeforeDelete, data)
	if err != nil {
		return err
	}
	if ev.IsStopped() {
		if phpTruthy(ev.Result()) {
			return nil
		}
		return errDeleteAborted
	}
	if err := cascadeDeletes(ctx, t.associationList(), e, o.nested()); err != nil {
		return err
	}
	// The key is read after the callbacks and cascades, as
	// _processDelete extracts it, so a listener that changes it moves
	// the cascades and the row delete together. It is bound as its
	// column's type writes it (a binaryuuid key as its 16 bytes), as
	// DeleteQuery gets the table's default types in PHP.
	pks, _ := t.keyFields(e)
	key, err := t.boundKey(types, pks)
	if err != nil {
		return err
	}
	res, err := conn.DeleteQuery(t.table).Where(t.keyConditions(key, unqualified)).Execute(ctx)
	if err != nil {
		return fmt.Errorf("%s: %w", t.alias, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", t.alias, err)
	}
	if n == 0 {
		return errDeleteAborted
	}
	_, err = t.dispatch(ctx, EventAfterDelete, data)
	return err
}

// cascadeDeletes runs the associations' cascades for source,
// AssociationCollection::cascadeDelete: those that delete with callbacks
// (CascadeCallbacks of a hasOne, hasMany or belongsToMany) first, then the ones that delete with one
// statement, so that the callbacks still see the rows the others remove.
func cascadeDeletes(ctx context.Context, associations []association, source any, o Options) error {
	var later []association
	for _, a := range associations {
		if c, ok := a.(interface{ CascadeCallbacks() bool }); !ok || !c.CascadeCallbacks() {
			later = append(later, a)
			continue
		}
		if err := a.cascadeDelete(ctx, source, o); err != nil {
			return err
		}
	}
	for _, a := range later {
		if err := a.cascadeDelete(ctx, source, o); err != nil {
			return err
		}
	}
	return nil
}

// errDeleteAborted rolls back the transaction of a delete that returns
// false: a broken rule, or no row with the entity's key.
var errDeleteAborted = errors.New("orm: delete aborted")

// DeleteOrFail is Delete returning a *PersistenceFailedError instead of
// false, Table::deleteOrFail.
func (t *Table[E]) DeleteOrFail(ctx context.Context, e *E, opts ...DeleteOption) error {
	deleted, err := t.Delete(ctx, e, opts...)
	if err != nil {
		return err
	}
	if !deleted {
		return newPersistenceFailedError(e, "delete")
	}
	return nil
}

// DeleteAll deletes the rows matching conditions (the form Query.Where
// takes; nil deletes every row) and returns how many went,
// Table::deleteAll: the short form of DeleteQuery, so the conditions bind
// through the table's column types and may name fields "Alias.column".
// No rules, callbacks or cascades run.
func (t *Table[E]) DeleteAll(ctx context.Context, conditions map[string]any) (int64, error) {
	return t.deleteWhere(ctx, []queryCond{{conditions: conditions}})
}

// deleteWhere is DeleteAll with the conditions of a query's where clause
// (each Where call's conditions and types), what an association's
// DeleteAll passes on (Association::deleteAll).
func (t *Table[E]) deleteWhere(ctx context.Context, where []queryCond) (int64, error) {
	q, err := t.DeleteQuery(ctx)
	if err != nil {
		return 0, err
	}
	for _, w := range where {
		q.Where(w.conditions, w.types...)
	}
	res, err := q.Execute(ctx)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", t.alias, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("%s: %w", t.alias, err)
	}
	return n, nil
}

// phpTruthy evaluates PHP's (bool)$value cast for a stopped
// Model.beforeDelete event result (Table.php:2746): nil, false, zero
// numbers, "", "0", nil pointers, and empty slices/maps are false;
// everything else (including a non-nil entity or struct) is true.
func phpTruthy(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x != "" && x != "0"
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Bool:
		return rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int() != 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return rv.Uint() != 0
	case reflect.Float32, reflect.Float64:
		return rv.Float() != 0
	case reflect.String:
		s := rv.String()
		return s != "" && s != "0"
	case reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len() > 0
	case reflect.Pointer, reflect.Interface, reflect.Func, reflect.Chan:
		return !rv.IsNil()
	}
	return true
}
