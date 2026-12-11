package orm

import (
	"context"
	"fmt"
	"maps"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
)

// AllRows runs the query and returns its rows as maps instead of
// entities, SelectQuery::disableHydration (or Table::unhydratedFind)
// followed by all(). A row holds what the query selected, keyed by column
// (or by the alias SelectAs gave), the values converted with the
// columns' types as an entity's fields are (an integer column reads as
// int64, text as string, a date-time column as time.Time); another table's
// "<Alias>__<column>" goes into a map under Alias (a table an association
// join joined, under "_matchingData" first, typed by its columns), and
// SQL selected without an alias is left out. Contained associations are rows too,
// under their property: a map (nil when there is none) for belongsTo and
// hasOne, a []map[string]any for hasMany and belongsToMany, whose rows
// hold the junction row under the junction property ("_joinData"). The
// same query can be run with All too: Go picks the result's shape by the
// method, not by a flag on the query. FormatResults formatters work on
// entities, so AllRows does not run them; a result a Model.beforeFind
// listener set (SetResult) is returned as ToArray gives each entity.
func (q *Query[E]) AllRows(ctx context.Context) ([]map[string]any, error) {
	out, _, err := q.runRows(ctx)
	return out, err
}

// FirstRow returns the first row the query finds as a map (see AllRows),
// or nil when it finds none. It sets Limit(1) on the query itself and
// runs it, as SelectQuery::first does on a query switched to arrays
// (enableHydration(false) leaves the query changed), so a later All on
// the same query finds one entity at most.
func (q *Query[E]) FirstRow(ctx context.Context) (map[string]any, error) {
	q.Limit(1)
	rows, err := q.AllRows(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// FirstRowOrFail is FirstRow that returns a
// *datasource.RecordNotFoundError when the query finds no row, as
// FirstOrFail does.
func (q *Query[E]) FirstRowOrFail(ctx context.Context) (map[string]any, error) {
	row, err := q.FirstRow(ctx)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, &datasource.RecordNotFoundError{Table: q.table.table}
	}
	return row, nil
}

// runRows is AllRows, also returning the values of the q.extra columns
// build added to each row (none for a result set by SetResult).
func (q *Query[E]) runRows(ctx context.Context) ([]map[string]any, [][]any, error) {
	if q.err != nil {
		return nil, nil, q.err
	}
	preSet := q.hasRes
	if !preSet {
		if cached, hit, err := fetchCached[[]map[string]any](ctx, q); err != nil || hit {
			return cached, nil, err
		}
		if err := q.triggerBeforeFind(ctx); err != nil {
			return nil, nil, err
		}
	}
	if q.hasRes {
		out := make([]map[string]any, len(q.result))
		for i := range q.result {
			out[i] = ToArray(&q.result[i])
		}
		return out, nil, nil
	}
	sq, targets, st, err := q.selectQuery(ctx)
	if err != nil {
		return nil, nil, err
	}
	types, err := q.table.columnTypes(ctx)
	if err != nil {
		return nil, nil, err
	}
	stmt, err := sq.Execute(ctx)
	if err != nil {
		return nil, nil, err
	}
	out, extras, err := scanRows(stmt, targets, types, q.extra, q.table.alias, q.autoFieldsOff(), q.castDisabled, st.translateOverlays)
	if err != nil {
		return nil, nil, err
	}
	sources := make([]any, len(out))
	for i := range out {
		sources[i] = out[i]
	}
	if err := q.table.loadContained(ctx, sources, st.contain, q.containSource(st, sq)); err != nil {
		return nil, nil, err
	}
	for i := len(st.formats) - 1; i >= 0; i-- {
		if err := st.formats[i](ctx, sources, q.Any()); err != nil {
			return nil, nil, err
		}
	}
	for _, fn := range q.postLoad {
		if err := fn(ctx, sources); err != nil {
			return nil, nil, err
		}
	}
	storeCached(ctx, q, out)
	return out, extras, nil
}

// scanRows reads rows as maps from a statement whose first columns go to
// targets; the extra columns after them are returned beside each row.
func scanRows(stmt *database.Statement, targets []selectTarget, types *columnTypes, extra int, alias string, keepNullJoins, castDisabled bool, overlays []*translateOverlay) ([]map[string]any, [][]any, error) {
	defer func() { _ = stmt.Close() }()
	contained, err := planContained(targets, keepNullJoins)
	if err != nil {
		return nil, nil, err
	}
	out := []map[string]any{}
	var extras [][]any
	for {
		values, err := stmt.FetchNum()
		if err != nil {
			return nil, nil, err
		}
		if values == nil {
			return out, extras, nil
		}
		if len(values) != len(targets)+extra {
			return nil, nil, fmt.Errorf("%s: %d columns read, want %d", alias, len(values), len(targets)+extra)
		}
		row := make(map[string]any, len(targets))
		for i, t := range targets {
			if t.key == "" || t.join != nil || t.translate {
				continue
			}
			if t.match != nil {
				var mt *columnTypes
				if !castDisabled {
					mt = t.match.types
				}
				v, err := rowValue(mt, t.key, values[i])
				if err != nil {
					return nil, nil, fmt.Errorf("%s: %s column %s: %w", alias, t.nest, t.key, err)
				}
				matching, _ := row[MatchingProperty].(map[string]any)
				if matching == nil {
					matching = map[string]any{}
					row[MatchingProperty] = matching
				}
				nested, _ := matching[t.nest].(map[string]any)
				if nested == nil {
					nested = map[string]any{}
					matching[t.nest] = nested
				}
				nested[t.key] = v
				continue
			}
			if t.nest != "" {
				nested, _ := row[t.nest].(map[string]any)
				if nested == nil {
					nested = map[string]any{}
					row[t.nest] = nested
				}
				nested[t.key], _ = rowValue(nil, "", values[i])
				continue
			}
			var v any
			var err error
			if !castDisabled && t.typ != nil && values[i] != nil {
				v, err = t.typ.ToGo(values[i], types.driver)
			} else if castDisabled {
				v, err = rowValue(nil, "", values[i])
			} else {
				v, err = rowValue(types, t.column, values[i])
			}
			if err != nil {
				return nil, nil, fmt.Errorf("%s: column %s: %w", alias, t.column, err)
			}
			row[t.key] = v
		}
		if err := fillContainedRow(row, contained, targets, values, castDisabled); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", alias, err)
		}
		if len(overlays) > 0 {
			if err := applyTranslateOverlaysRow(row, overlays, values, types); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", alias, err)
			}
		}
		out = append(out, row)
		if extra > 0 {
			extras = append(extras, values[len(targets):])
		}
	}
}

// rowValue converts a value read from the database for a row: with the
// type of column when types has one, as ResultSetFactory casts with the
// query's type map; otherwise as the driver read it, text as string and
// sized numbers widened.
func rowValue(types *columnTypes, column string, value any) (any, error) {
	if value == nil {
		return nil, nil
	}
	if types != nil {
		if typ, ok := types.types[column]; ok {
			v, err := typ.ToGo(value, types.driver)
			if err != nil {
				return nil, fmt.Errorf("%w %T to %s: %w", errConvert, value, typ.Name(), err)
			}
			return v, nil
		}
	}
	if b, ok := value.([]byte); ok {
		return string(b), nil
	}
	return normalize(value), nil
}

// eagerRows reports whether an association loads into rows (AllRows)
// rather than into entities.
func eagerRows(sources []any) bool {
	if len(sources) == 0 {
		return false
	}
	_, ok := sources[0].(map[string]any)
	return ok
}

// sourceValue reads column of a source an association loads into: a row,
// or a pointer to an entity.
func sourceValue(src any, column string) any {
	if row, ok := src.(map[string]any); ok {
		return row[column]
	}
	v, _ := ColumnValue(src, column)
	return v
}

// eagerTargets runs q, the query an association reads its targets with,
// as rows (map[string]any elements) or as entities (*T elements), with
// the values of the q.extra columns beside each.
func eagerTargets[T any](ctx context.Context, q *Query[T], rows bool) ([]any, [][]any, error) {
	if rows {
		r, extras, err := q.runRows(ctx)
		out := make([]any, len(r))
		for i := range r {
			out[i] = r[i]
		}
		return out, extras, err
	}
	es, extras, err := q.run(ctx)
	out := make([]any, len(es))
	for i := range es {
		out[i] = &es[i]
	}
	return out, extras, err
}

// setOne puts target, an element of eagerTargets or nil, into the
// property of src (a row's key property, or the entity field slot gives).
// A target put into another source before is copied first, so that no two
// sources share one.
func setOne[T any](table *Table[T], src any, property string, slot func(any) **T, target any, reused bool) {
	if row, ok := src.(map[string]any); ok {
		if target == nil {
			row[property] = nil
			return
		}
		m := target.(map[string]any)
		if reused {
			m = cloneRow(m)
		}
		row[property] = m
		return
	}
	if target == nil {
		*slot(src) = nil
		return
	}
	e := *target.(*T)
	if reused {
		cloneEntityState(&e)
		table.cloneAssociated(&e)
	}
	*slot(src) = &e
}

// setMany puts targets, elements of eagerTargets, into the property of
// src as a list; clone copies a list whose targets another source holds
// too.
func setMany[T any](src any, property string, slot func(any) *[]T, targets []any, reused bool, clone func(*[]T)) {
	if row, ok := src.(map[string]any); ok {
		list := make([]map[string]any, len(targets))
		for i, t := range targets {
			m := t.(map[string]any)
			if reused {
				m = cloneRow(m)
			}
			list[i] = m
		}
		row[property] = list
		return
	}
	list := make([]T, len(targets))
	for i, t := range targets {
		list[i] = *t.(*T)
	}
	*slot(src) = list
	if reused {
		clone(slot(src))
	}
}

// cloneRow copies a row and the rows nested in it, as PHP copies arrays.
func cloneRow(row map[string]any) map[string]any {
	out := maps.Clone(row)
	for k, v := range out {
		switch v := v.(type) {
		case map[string]any:
			out[k] = cloneRow(v)
		case []map[string]any:
			list := make([]map[string]any, len(v))
			for i := range v {
				list[i] = cloneRow(v[i])
			}
			out[k] = list
		}
	}
	return out
}
