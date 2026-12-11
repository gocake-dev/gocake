package orm

import (
	"context"
	"errors"
	"fmt"

	"github.com/gocake-dev/gocake/database"
)

// DeleteMany deletes every entity of entities, in order, in one
// transaction, Table::deleteMany. Each is deleted as Delete deletes it,
// with opts (one options map shared by all, as PHP's ArrayObject): when
// one cannot be deleted (it is new, a delete rule is broken, a
// beforeDelete listener stops it, or its row is gone), DeleteMany stops
// there, rolls back what it deleted and returns false. Model.
// afterDeleteCommit is dispatched for each entity once the transaction
// committed (not inside a caller's transaction). An error from an
// afterDeleteCommit listener is returned with true, the rows being
// deleted; the listeners of the later entities do not run.
//
// Atomic(false) deletes without the transaction: a failure leaves the
// entities before it deleted.
//
// Inside a caller's transaction (ctx carries one of the table's
// connection) a failed entity never makes the caller's commit fail, as
// in CakePHP: with save points (database.Connection.EnableSavePoints)
// the list runs in one and its deletes are rolled back; without them the
// deletes before the failed entity stay in the caller's transaction, to
// be committed or rolled back with it.
//
// CakePHP commits the entities before a failed one (its transactional
// callback returns the failed entity, which is not false), although its
// documentation says the transaction is rolled back; gocake rolls back
// a list in its own transaction, as documented and as SaveMany does. CakePHP rejects an entity of
// another table; in Go the list's type does. A nil entity is an error,
// and nothing is deleted.
func (t *Table[E]) DeleteMany(ctx context.Context, entities []*E, opts ...DeleteOption) (bool, error) {
	failed, deleted, err := t.deleteMany(ctx, entities, newDeleteOptions(opts))
	return deleted && failed == nil, err
}

// DeleteManyOrFail is DeleteMany returning a *PersistenceFailedError
// (Operation "deleteMany", Entity the entity that could not be deleted)
// instead of false, Table::deleteManyOrFail.
func (t *Table[E]) DeleteManyOrFail(ctx context.Context, entities []*E, opts ...DeleteOption) error {
	failed, _, err := t.deleteMany(ctx, entities, newDeleteOptions(opts))
	if err != nil {
		return err
	}
	if failed != nil {
		return newPersistenceFailedError(failed, "deleteMany")
	}
	return nil
}

// deleteMany is Table::_deleteMany. It returns the entity that could not
// be deleted, or nil, and whether the entities were deleted; an error
// with deleted true comes from an afterDeleteCommit listener.
func (t *Table[E]) deleteMany(ctx context.Context, entities []*E, o Options) (failed *E, deleted bool, err error) {
	for i, e := range entities {
		if e == nil {
			return nil, false, fmt.Errorf("orm: DeleteMany on %s: entity %d is nil", t.alias, i)
		}
	}
	types, err := t.columnTypes(ctx)
	if err != nil {
		return nil, false, err
	}
	conn, err := t.Connection()
	if err != nil {
		return nil, false, err
	}
	atomic, primary := o.flag("atomic", true), o.flag("_primary", true)
	ctx = withCallbackState(ctx)
	process := func(ctx context.Context) error {
		for _, e := range entities {
			ok, err := t.deletable(e)
			if err != nil {
				return err
			}
			if ok {
				err = t.processDelete(ctx, conn, types, e, o)
			} else {
				err = errDeleteAborted
			}
			if errors.Is(err, errDeleteAborted) {
				failed = e
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	if atomic {
		err = transactionalList(ctx, conn, errDeleteAborted, process)
	} else {
		err = process(ctx)
	}
	if failed != nil && errors.Is(err, errDeleteAborted) {
		return failed, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !conn.InTransaction(ctx) && (atomic || primary) {
		after := detachOperation(ctx)
		for _, e := range entities {
			if _, err := t.dispatch(after, EventAfterDeleteCommit, map[string]any{"entity": e, "options": o}); err != nil {
				return nil, true, wrapAfterCommit(EventAfterDeleteCommit, err)
			}
		}
	}
	return nil, true, nil
}

// transactionalList runs fn in a transaction of conn, as Transactional
// does, for a list operation that CakePHP's transactional callback ends
// with a value other than false (_deleteMany returns the failed entity,
// HasMany::_unlink the result of deleteMany): fn's abort error inside a
// caller's transaction without save points is returned without marking
// that transaction rollback-only, so the caller's commit keeps what fn
// did before it. In its own transaction or a save point fn's abort rolls
// fn back, gocake's declared difference.
func transactionalList(ctx context.Context, conn *database.Connection, abort error, fn func(ctx context.Context) error) error {
	keep := conn.InTransaction(ctx) && !conn.SavePointsEnabled()
	var aborted error
	err := conn.Transactional(ctx, func(ctx context.Context) error {
		err := fn(ctx)
		if keep && errors.Is(err, abort) {
			aborted = err
			return nil
		}
		return err
	})
	if err == nil && aborted != nil {
		return aborted
	}
	return err
}
