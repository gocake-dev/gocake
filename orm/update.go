package orm

import (
	"context"
	"fmt"
)

// UpdateAll sets fields (column name to value) on the rows matching
// conditions (the form Query.Where takes; nil updates every row) and
// returns how many rows the database changed, Table::updateAll: the short
// form of UpdateQuery, so the conditions bind through the table's column
// types as a query's do, and each value is bound with its column's type,
// as Save writes it (date-time types in the session zone, specs/orm.md);
// a database.Expression (a SelectQuery counting rows, say) is written as
// SQL, unconverted. No rules, callbacks or cascades run.
func (t *Table[E]) UpdateAll(ctx context.Context, fields, conditions map[string]any) (int64, error) {
	return t.updateWhere(ctx, fields, []queryCond{{conditions: conditions}})
}

// updateWhere is UpdateAll with the conditions of a query's where clause
// (each Where call's conditions and types), what an association's
// UpdateAll passes on (Association::updateAll).
func (t *Table[E]) updateWhere(ctx context.Context, fields map[string]any, where []queryCond) (int64, error) {
	if len(fields) == 0 {
		return 0, fmt.Errorf("%s: UpdateAll needs at least one field to set", t.alias)
	}
	q, err := t.UpdateQuery(ctx)
	if err != nil {
		return 0, err
	}
	q.SetValues(fields)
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
