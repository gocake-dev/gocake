package orm

import (
	"context"

	"github.com/gocake-dev/gocake/database"
)

// The operations an association proxies to its target table, with the
// association's conditions and finder applied (Association::find,
// exists, updateAll and deleteAll). Each association kind has methods of
// the same names that call these.

// assocWhere returns the where clause of the association's query with
// conditions added (nil adds none): Association::find()->where()
// ->clause('where'). Only the where clause is kept, so a finder's joins,
// order and limit do not apply. A finder that fails, or does not exist,
// is the error.
func assocWhere[T any](target *Table[T], assoc assocFind, conditions any) ([]queryCond, error) {
	q := assocQuery(target, assoc)
	if conditions != nil {
		q.Where(conditions)
	}
	if q.err != nil {
		return nil, q.err
	}
	return q.where, nil
}

// assocExists reports whether a target row meets the association's
// conditions and conditions, Association::exists.
func assocExists[T any](ctx context.Context, target *Table[T], assoc assocFind, conditions any) (bool, error) {
	where, err := assocWhere(target, assoc, conditions)
	if err != nil {
		return false, err
	}
	q := target.Find().SelectAs("existing", database.NewQueryExpression("1", nil, "AND")).Limit(1)
	for _, w := range where {
		q.Where(w.conditions, w.types...)
	}
	rows, err := q.AllRows(ctx)
	if err != nil {
		return false, err
	}
	return len(rows) > 0, nil
}

// assocUpdateAll is Association::updateAll: fields set on the target rows
// that meet the association's conditions and conditions.
func assocUpdateAll[T any](ctx context.Context, target *Table[T], assoc assocFind, fields map[string]any, conditions any) (int64, error) {
	where, err := assocWhere(target, assoc, conditions)
	if err != nil {
		return 0, err
	}
	return target.updateWhere(ctx, fields, where)
}

// assocDeleteAll is Association::deleteAll: the target rows that meet the
// association's conditions and conditions are deleted.
func assocDeleteAll[T any](ctx context.Context, target *Table[T], assoc assocFind, conditions any) (int64, error) {
	where, err := assocWhere(target, assoc, conditions)
	if err != nil {
		return 0, err
	}
	return target.deleteWhere(ctx, where)
}
