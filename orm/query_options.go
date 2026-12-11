package orm

import (
	"context"
	"fmt"
	"maps"
	"math"

	"github.com/gocake-dev/gocake/database"
)

// FindOptions are a query's clauses given at once, the options array of
// CakePHP's SelectQuery::applyOptions. A field left at its zero value
// (nil, empty) is not applied, as PHP skips null options. CakePHP has two
// keys for several clauses ('fields'/'select', 'conditions'/'where',
// 'order'/'orderBy', 'group'/'groupBy'); here each clause has one field.
// Custom holds every other option: it changes nothing in the SQL and is
// kept for Options, where a Model.beforeFind listener or a finder reads
// it.
type FindOptions struct {
	// Fields is Select's arguments.
	Fields []any
	// Conditions is Where's argument.
	Conditions any
	// Join are raw joins, Join's arguments.
	Join []QueryJoin
	// Order is OrderBy's argument.
	Order any
	// Limit, Offset and Page are applied when not nil; Page comes after
	// Limit, so it pages by the limit given beside it.
	Limit  *int
	Offset *int
	Page   *int
	// Group is GroupBy's arguments.
	Group []any
	// Having is Having's argument.
	Having any
	// Contain is Contain's arguments.
	Contain []string
	// Custom are the options that are not clauses.
	Custom map[string]any
}

// QueryJoin is one raw join of FindOptions.Join: Query.Join's arguments.
// Type defaults to database.JoinInner; Alias defaults to the table when
// that is a string.
type QueryJoin struct {
	Type       database.JoinType
	Table      any
	Alias      string
	Conditions any
	Types      map[string]string
	// typesFor adds the types of a joined table's columns when the query
	// is built (a belongsToMany's junction joined by its Find, whose
	// schema needs a context to read).
	typesFor func(ctx context.Context) (map[string]string, error)
}

// ApplyOptions applies the clauses of options to the query through the
// builder methods and keeps its Custom options, SelectQuery::applyOptions.
// Clauses add to what the query has, as the methods do; custom options
// replace earlier ones of the same name. Like the methods, the strings
// in Fields, Conditions, Join, Order, Group and Having are SQL: they must
// come from code, never from request input.
//
//	q.ApplyOptions(orm.FindOptions{
//		Conditions: map[string]any{"Articles.published": true},
//		Limit:      &limit,
//		Custom:     map[string]any{"withDrafts": false},
//	})
func (q *Query[E]) ApplyOptions(options FindOptions) *Query[E] {
	// In the order PHP's ksort puts the keys, which keeps page after
	// limit.
	if options.Conditions != nil {
		q.Where(options.Conditions)
	}
	if len(options.Contain) > 0 {
		q.Contain(options.Contain...)
	}
	if len(options.Fields) > 0 {
		q.Select(options.Fields...)
	}
	if len(options.Group) > 0 {
		q.GroupBy(options.Group...)
	}
	if options.Having != nil {
		q.Having(options.Having)
	}
	for _, j := range options.Join {
		q.Join(j.Type, j.Table, j.Alias, j.Conditions, j.Types)
	}
	if options.Limit != nil {
		q.Limit(*options.Limit)
	}
	if options.Offset != nil {
		q.Offset(*options.Offset)
	}
	if options.Order != nil {
		q.OrderBy(options.Order)
	}
	if options.Page != nil {
		q.Page(*options.Page)
	}
	if len(options.Custom) > 0 {
		if q.options == nil {
			q.options = make(map[string]any, len(options.Custom))
		}
		maps.Copy(q.options, options.Custom)
	}
	return q
}

// Options returns a copy of the custom options ApplyOptions kept,
// SelectQuery::getOptions: the clauses it applied are not among them.
func (q *Query[E]) Options() map[string]any {
	out := make(map[string]any, len(q.options))
	maps.Copy(out, q.options)
	return out
}

// Join joins table under alias with conditions (any database.Where form,
// with types for its values), SelectQuery::join: an INNER join when kind
// is empty, the alias defaulting to the table's name when the table is a
// string. A second join under the same alias replaces the first. The
// joined table's columns are not read unless selected. Raw joins come
// before the joins of InnerJoinWith, Matching and the other association
// methods.
//
//	q.Join(database.JoinLeft, "comments", "c", "c.article_id = Articles.id")
func (q *Query[E]) Join(kind database.JoinType, table any, alias string, conditions any, types ...map[string]string) *Query[E] {
	q.dirty()
	if kind == "" {
		kind = database.JoinInner
	}
	if name, ok := table.(string); ok && alias == "" {
		alias = name
	}
	var typ map[string]string
	for _, m := range types {
		if len(m) > 0 && typ == nil {
			typ = make(map[string]string)
		}
		maps.Copy(typ, m)
	}
	q.rawJoins = append(q.rawJoins, QueryJoin{Type: kind, Table: table, Alias: alias, Conditions: conditions, Types: typ})
	return q
}

// Page sets the offset for page num (from 1) of the query's limit,
// SelectQuery::page: an optional limit replaces the query's, and a query
// without a limit gets database.DefaultPageLimit. A page below 1, or
// more than one limit, makes the query fail with
// database.ErrInvalidQuery when it runs. An offset beyond the largest int
// is the largest int.
func (q *Query[E]) Page(num int, limit ...int) *Query[E] {
	q.dirty()
	switch {
	case num < 1:
		q.fail(fmt.Errorf("%w: pages must start at 1", database.ErrInvalidQuery))
		return q
	case len(limit) > 1:
		q.fail(fmt.Errorf("%w: Page takes one limit, got %d", database.ErrInvalidQuery, len(limit)))
		return q
	case len(limit) == 1:
		q.Limit(limit[0])
	case q.limit == nil:
		q.Limit(database.DefaultPageLimit)
	}
	n := *q.limit
	if n > 0 && num-1 > math.MaxInt/n {
		q.offset = math.MaxInt
	} else {
		q.offset = (num - 1) * n
	}
	return q
}

// fail keeps the query's first error, returned when it runs.
func (q *Query[E]) fail(err error) {
	if q.err == nil {
		q.err = err
	}
}

// addRawJoins adds the query's raw joins to sq, before the association
// joins, as CakePHP's join parts come before those its eager loader
// attaches when the query is compiled.
func (q *Query[E]) addRawJoins(ctx context.Context, sq *database.SelectQuery) error {
	for _, j := range q.rawJoins {
		types := j.Types
		if j.typesFor != nil {
			more, err := j.typesFor(ctx)
			if err != nil {
				return err
			}
			types = maps.Clone(types)
			if types == nil {
				types = make(map[string]string, len(more))
			}
			maps.Copy(types, more)
		}
		if types != nil {
			sq.Join(j.Type, j.Table, j.Alias, j.Conditions, types)
		} else {
			sq.Join(j.Type, j.Table, j.Alias, j.Conditions)
		}
	}
	return nil
}
