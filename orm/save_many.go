package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/gocake-dev/gocake/database"
)

// SaveOrFail is Save returning a *PersistenceFailedError (Operation
// "save", with e's errors and those of its associated entities in its
// message) instead of false, Table::saveOrFail. Other errors are
// returned as Save returns them.
func (t *Table[E]) SaveOrFail(ctx context.Context, e *E, opts ...SaveOption) error {
	saved, err := t.Save(ctx, e, opts...)
	if err != nil {
		return err
	}
	if !saved {
		return newPersistenceFailedError(e, "save")
	}
	return nil
}

// SaveMany saves every entity of entities, in order, in one transaction,
// Table::saveMany. Each is saved as Save saves it, with opts; when one
// returns false or an error, the transaction is rolled back, every entity
// is restored to what it was before SaveMany (keys zero again, dirty
// fields back) and SaveMany returns false or the error. Atomic(false)
// makes each entity's save non-atomic, but the list is still saved in one
// transaction, as in CakePHP.
//
// The entities stay dirty until all are saved: Model.afterSaveCommit is
// dispatched for each once the transaction committed (not inside a
// caller's transaction), with the entity's isNew as it was before
// SaveMany, and then the entity and the associated entities it holds are
// cleaned. An error from an afterSaveCommit listener is returned with
// true, the rows being committed; the listeners of the later entities do
// not run, but every entity is cleaned.
//
// CakePHP rejects an entity of another table; in Go the list's type does.
// A nil entity is an error, and nothing is saved.
func (t *Table[E]) SaveMany(ctx context.Context, entities []*E, opts ...SaveOption) (bool, error) {
	failed, committed, err := t.saveMany(ctx, entities, opts)
	return committed && failed == nil, err
}

// SaveManyOrFail is SaveMany returning a *PersistenceFailedError
// (Operation "saveMany", Entity the entity that could not be saved)
// instead of false, Table::saveManyOrFail.
func (t *Table[E]) SaveManyOrFail(ctx context.Context, entities []*E, opts ...SaveOption) error {
	failed, _, err := t.saveMany(ctx, entities, opts)
	if err != nil {
		return err
	}
	if failed != nil {
		return newPersistenceFailedError(failed, "saveMany")
	}
	return nil
}

// saveMany is Table::_saveMany. It returns the entity whose save returned
// false, or nil, and whether the entities were saved; an error with
// saved true comes from an afterSaveCommit listener.
func (t *Table[E]) saveMany(ctx context.Context, entities []*E, opts []SaveOption) (failed *E, saved bool, err error) {
	for i, e := range entities {
		if e == nil {
			return nil, false, fmt.Errorf("orm: SaveMany on %s: entity %d is nil", t.alias, i)
		}
	}
	conn, err := t.Connection()
	if err != nil {
		return nil, false, err
	}
	o := *newSaveOptions(opts)
	o.keepDirty = true
	journal, owner, ctx := beginJournal(ctx)
	isNew := make([]bool, len(entities))
	err = t.transactionalSaveMany(ctx, conn, journal, owner, func(ctx context.Context) error {
		for i, e := range entities {
			saved, decidedNew, err := t.saveWithNew(ctx, e, &o)
			isNew[i] = decidedNew
			if err != nil {
				return err
			}
			if !saved {
				failed = e
				return errSaveAborted
			}
		}
		return nil
	})
	if err != nil {
		if owner {
			journal.rollback()
		}
		if failed != nil && errors.Is(err, errSaveAborted) {
			return failed, false, nil
		}
		return nil, false, err
	}
	var commitErr error
	if !conn.InTransaction(ctx) {
		after := detachOperation(ctx)
		options := o.eventOptions()
		for i, e := range entities {
			_, commitErr = t.dispatch(after, EventAfterSaveCommit, map[string]any{"entity": e, "isNew": isNew[i], "options": options})
			if commitErr != nil {
				commitErr = wrapAfterCommit(EventAfterSaveCommit, commitErr)
				break
			}
			cleanEntities(reflect.ValueOf(e), map[entityRef]bool{})
		}
	}
	// The rows are committed (or belong to the caller's transaction, as a
	// Save's there), so every entity says so.
	for _, e := range entities {
		cleanEntities(reflect.ValueOf(e), map[entityRef]bool{})
	}
	return nil, true, commitErr
}

// transactionalSaveMany runs fn in SaveMany's transaction; when it panics,
// the owner of the journal restores the entities before the panic goes
// on, as transactionalSave does.
func (t *Table[E]) transactionalSaveMany(ctx context.Context, conn *database.Connection, journal *saveJournal, owner bool, fn func(context.Context) error) error {
	if owner {
		defer func() {
			if r := recover(); r != nil {
				journal.rollback()
				panic(r)
			}
		}()
	}
	return conn.Transactional(ctx, fn)
}

// cleanEntities cleans the entity v points to and, through its
// association properties, every entity it holds (the cleanupOnSuccess
// closure of Table::_saveMany). seen holds the entities on the path, so a
// cycle ends.
func cleanEntities(v reflect.Value, seen map[entityRef]bool) {
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return
	}
	ref := entityRef{v.Pointer(), v.Type()}
	if seen[ref] {
		return
	}
	seen[ref] = true
	defer delete(seen, ref)
	if d, ok := v.Interface().(DirtyTracker); ok {
		d.Clean()
	}
	info := infoOf(v.Elem().Type())
	if info.err != nil {
		return
	}
	snapshotEntity(v.Interface(), info.columns)
	for _, p := range info.properties {
		pv := v.Elem().FieldByIndex(p.index)
		if pv.Kind() == reflect.Slice {
			for i := range pv.Len() {
				item := pv.Index(i)
				if item.Kind() != reflect.Pointer {
					item = item.Addr()
				}
				cleanEntities(item, seen)
			}
			continue
		}
		if pv.Kind() != reflect.Pointer {
			pv = pv.Addr()
		}
		cleanEntities(pv, seen)
	}
}
