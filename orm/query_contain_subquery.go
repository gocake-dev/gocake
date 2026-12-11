package orm

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database"
)

// containSource is the query whose rows a contain loads associations
// into, as the subquery strategy needs it (SelectLoader's
// $options['query']): the alias of the table it reads, whether it has a
// limit, and filter, which builds it as a subquery selecting the key
// columns of the table joined (or read) as sourceAlias.
type containSource struct {
	alias   string
	limited bool
	filter  func(ctx context.Context, sourceAlias string, keys []string) (*database.SelectQuery, error)
	// selected are the aliases ("Authors__id") of what the query read,
	// when the sources are its own rows; nil for the targets of a joined
	// contain, whose keys are not checked (EagerLoader::loadExternal
	// skips dotted paths).
	selected map[string]bool
	// role is the connection role the source query ran with; the
	// queries reading its associations run with it too
	// (SelectLoader::_buildQuery copies getConnectionRole).
	role database.Role
	// castDisabled is whether the source query disabled results casting,
	// inherited by SelectLoader queries (SelectLoader::_buildQuery).
	castDisabled bool
}

// containSource returns q as the source of the associations it contains;
// st is the join state and sq is the already-built database.SelectQuery
// (cloned by filterSubquery so join builders and dummy beforeFind
// listeners do not run again per subquery-loaded contain).
func (q *Query[E]) containSource(st *joinState, sq *database.SelectQuery) *containSource {
	built := sq.Clone().(*database.SelectQuery)
	return &containSource{
		alias:   q.table.alias,
		limited: q.limit != nil,
		filter: func(ctx context.Context, sourceAlias string, keys []string) (*database.SelectQuery, error) {
			return q.filterSubquery(ctx, built, sourceAlias, keys)
		},
		selected:     st.selected,
		role:         q.role,
		castDisabled: q.castDisabled,
	}
}

// joinedNested is from as the source of the contains below a joined one:
// the same query, without the selection to check keys against.
func (from *containSource) joinedNested() *containSource {
	if from == nil {
		return nil
	}
	c := *from
	c.selected = nil
	return &c
}

// eagerFilter limits the query an association reads its targets with to
// the targets of its sources: with where, the select strategy's condition
// (columns IN keys, a TupleComparison when there are several columns,
// SelectLoader::_addFilteringCondition); with sub, an INNER JOIN of sub as
// alias ON each column = alias.<its key> (the subquery strategy,
// SelectLoader::_addFilteringJoin). columns are the target query's
// columns holding the sources' keys.
type eagerFilter struct {
	columns []string
	where   any
	sub     *database.SelectQuery
	alias   string
	subKeys []string
}

// applyTo adds the filter to sq.
func (f eagerFilter) applyTo(sq *database.SelectQuery) {
	if f.sub == nil {
		where := f.where
		if tc, ok := where.(*database.TupleComparison); ok && len(tc.Types()) == 0 && len(f.columns) > 0 {
			tm := sq.TypeMap()
			types := make([]string, len(f.columns))
			hasType := false
			for i, c := range f.columns {
				if t := tm.Type(c); t != "" {
					types[i] = t
					hasType = true
				}
			}
			if hasType {
				if typed, err := database.NewTupleComparison(tc.Field(), tc.Value(), types, tc.Operator()); err == nil {
					where = typed
				}
			}
		}
		sq.Where(where)
		return
	}
	on := make(map[string]any, len(f.columns))
	for i, c := range f.columns {
		on[c] = database.NewIdentifierExpression(f.alias + "." + f.subKeys[i])
	}
	sq.Join(database.JoinInner, f.sub, f.alias, on)
}

// keysCondition is columns IN keys: one column's, or the columns' tuple
// IN the key tuples (each key a []any).
func keysCondition(columns []string, keys []any) (any, error) {
	if len(columns) == 1 {
		return map[string]any{columns[0] + " IN": keys}, nil
	}
	return database.NewTupleComparison(columns, keys, nil, "IN")
}

// eagerFilters returns one filter for the subquery strategy, or one per
// chunk of keys (bounded by maxBindParams) for the select strategy.
func (l containLoad) eagerFilters(ctx context.Context, a association, sourceAlias, targetAlias string, sourceKeys, columns []string, keys []any) ([]eagerFilter, error) {
	strategy, err := l.options.strategyFor(a.Name(), a.Strategy())
	if err != nil {
		return nil, err
	}
	if strategy != StrategySubquery || l.source == nil || (l.source.limited && l.source.alias != sourceAlias) {
		chunks := chunkKeys(keys, len(columns))
		filters := make([]eagerFilter, len(chunks))
		for i, chunk := range chunks {
			where, err := keysCondition(columns, chunk)
			if err != nil {
				return nil, err
			}
			filters[i] = eagerFilter{columns: columns, where: where}
		}
		return filters, nil
	}
	sub, err := l.source.filter(ctx, sourceAlias, sourceKeys)
	if err != nil {
		return nil, err
	}
	alias := sourceAlias
	if alias == targetAlias {
		// A self-referential association: the derived table cannot take
		// the alias the target query reads its own table as.
		alias += "_subquery"
	}
	return []eagerFilter{{columns: columns, sub: sub, alias: alias, subKeys: qualify(sourceKeys, func(k string) string { return sourceAlias + "__" + k })}}, nil
}

// filterSubquery is q as the subquery the subquery strategy joins,
// SelectLoader::_buildSubquery: a clone of the already-built database
// query built (so join builders and dummy beforeFind listeners are not
// re-run per subquery-loaded contain) selecting each key column of
// sourceAlias as "<sourceAlias>__<key>", grouped by them so that each
// key is read once. A limited query keeps its order and limit, and
// groups by what it sorts on too; one without a limit loses its order
// and offset. On MariaDB an ungrouped query is made DISTINCT instead of
// grouped (its lateral GROUP BY optimisation can return wrong keys).
func (q *Query[E]) filterSubquery(ctx context.Context, built *database.SelectQuery, sourceAlias string, keys []string) (*database.SelectQuery, error) {
	sq := built.Clone().(*database.SelectQuery)
	limited := q.limit != nil
	if !limited {
		sq.Reset(database.ClauseOrder, database.ClauseOffset)
	}
	useDistinct, err := q.distinctFilter(ctx, sq)
	if err != nil {
		return nil, err
	}
	fields, group := subqueryFields(sq, sourceAlias, keys, limited, useDistinct)
	sq.Reset(database.ClauseSelect)
	for _, f := range fields {
		if f.alias == "" {
			sq.Select(f.value)
		} else {
			sq.SelectAs(f.alias, f.value)
		}
	}
	if useDistinct {
		sq.Distinct(true)
	} else {
		sq.GroupBy(group...)
	}
	return sq, nil
}

// distinctFilter reports whether the filter subquery sq is made DISTINCT
// rather than grouped: it is not grouped and runs on MariaDB.
func (q *Query[E]) distinctFilter(ctx context.Context, sq *database.SelectQuery) (bool, error) {
	if group, _ := sq.Clause(database.ClauseGroup); len(group.([]database.QueryPart)) > 0 {
		return false, nil
	}
	conn, err := q.table.Connection()
	if err != nil {
		return false, err
	}
	mysql, ok := conn.Driver().(*database.Mysql)
	if !ok {
		return false, nil
	}
	version, err := conn.ServerVersion(ctx)
	if err != nil {
		return false, err
	}
	return mysql.IsMariadb(version), nil
}

// subqueryFields returns what the filter subquery selects and groups by,
// SelectLoader::_subqueryFields: the key columns; with a limit, what the
// query orders by joins the GROUP BY (a selected alias it orders by stays
// selected, under its alias; with includeOrder, as on MariaDB, every
// ordered column is selected); the selected aliases the HAVING clause
// names stay selected, and grouped unless they aggregate.
func subqueryFields(sq *database.SelectQuery, sourceAlias string, keys []string, limited, includeOrder bool) ([]selectField, []any) {
	fields := make([]selectField, len(keys))
	group := make([]any, len(keys))
	for i, key := range keys {
		fields[i] = selectField{alias: sourceAlias + "__" + key, value: sourceAlias + "." + key}
		group[i] = sourceAlias + "." + key
	}
	clause, _ := sq.Clause(database.ClauseSelect)
	columns := clause.([]database.QueryPart)
	if order, _ := sq.Clause(database.ClauseOrder); limited && order.(*database.OrderByExpression) != nil {
		order.(*database.OrderByExpression).EachPart(func(field string, value any) {
			var column any
			switch v := value.(type) {
			case *database.OrderClauseExpression:
				if field == "" {
					column = v.Field()
				}
			case database.Expression:
				if field == "" {
					column = v
				}
			}
			if field != "" {
				column = field
			}
			if colStr, ok := column.(string); ok {
				if i := slices.IndexFunc(columns, func(p database.QueryPart) bool { return p.Alias == colStr }); i >= 0 {
					column = columns[i].Value
					if s, ok := column.(string); ok && phpNumeric.MatchString(s) {
						// Numeric literals (e.g. SelectAs("score", 100)) are exported by
						// Clause(ClauseSelect) as strings; wrap as a raw expression so
						// SelectAs does not quote them as column identifiers, and do not
						// add a constant to GROUP BY.
						if !hasSelectAlias(fields, colStr) {
							fields = append(fields, selectField{alias: colStr, value: database.NewQueryExpression(s, nil, "AND")})
						}
						return
					}
					if !hasSelectAlias(fields, colStr) {
						fields = append(fields, selectField{alias: colStr, value: column})
					}
				}
			}
			switch column.(type) {
			case string, database.Expression:
			default:
				// SQL text with its direction, or a constant: not a column.
				return
			}
			if includeOrder && !slices.ContainsFunc(fields, func(f selectField) bool { return sameColumn(f.value, column) }) {
				fields = append(fields, selectField{value: column})
			}
			if !isAggregate(column) && !slices.ContainsFunc(group, func(g any) bool { return sameColumn(g, column) }) {
				group = append(group, column)
			}
		})
	}
	having, _ := sq.Clause(database.ClauseHaving)
	if h, _ := having.(*database.QueryExpression); h != nil && h.Count() > 0 {
		sql, err := h.SQL(&database.ValueBinder{})
		if err != nil {
			return fields, group
		}
		for _, p := range columns {
			if p.Alias == "" || hasSelectAlias(fields, p.Alias) {
				continue
			}
			clean := strings.Trim(p.Alias, "`\"[]")
			if slices.ContainsFunc(keys, func(key string) bool { return strings.EqualFold(clean, key) }) || !hasWord(sql, clean) {
				continue
			}
			fields = append(fields, selectField{alias: p.Alias, value: p.Value})
			if !isAggregate(p.Value) {
				group = append(group, p.Value)
			}
		}
	}
	return fields, group
}

// hasSelectAlias reports whether fields select something as alias.
func hasSelectAlias(fields []selectField, alias string) bool {
	return slices.ContainsFunc(fields, func(f selectField) bool { return f.alias == alias })
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// hasWord reports whether word appears in s bounded by ASCII word
// boundaries (equivalent to `\b`+regexp.QuoteMeta(word)+`\b`) without
// compiling a regexp.
func hasWord(s, word string) bool {
	if word == "" {
		return false
	}
	startWord := isWordByte(word[0])
	endWord := isWordByte(word[len(word)-1])
	for off := 0; off <= len(s)-len(word); {
		i := strings.Index(s[off:], word)
		if i < 0 {
			return false
		}
		pos := off + i
		var leftOK bool
		if startWord {
			leftOK = pos == 0 || !isWordByte(s[pos-1])
		} else {
			leftOK = pos > 0 && isWordByte(s[pos-1])
		}
		end := pos + len(word)
		var rightOK bool
		if endWord {
			rightOK = end == len(s) || !isWordByte(s[end])
		} else {
			rightOK = end < len(s) && isWordByte(s[end])
		}
		if leftOK && rightOK {
			return true
		}
		off = pos + 1
	}
	return false
}

// sameColumn compares two selected or ordered columns as PHP's strict
// in_array does: equal strings, or the same expression.
func sameColumn(a, b any) bool {
	if a == nil || b == nil {
		return false
	}
	ta := reflect.TypeOf(a)
	return ta == reflect.TypeOf(b) && ta.Comparable() && a == b
}

// isAggregate reports whether a column is or contains an aggregate
// function call, which cannot be grouped by (SelectLoader::isAggregate).
func isAggregate(column any) bool {
	e, ok := column.(database.Expression)
	if !ok {
		return false
	}
	if _, ok := e.(*database.AggregateExpression); ok {
		return true
	}
	found := false
	e.Traverse(func(sub database.Expression) {
		if _, ok := sub.(*database.AggregateExpression); ok {
			found = true
		}
	})
	return found
}
