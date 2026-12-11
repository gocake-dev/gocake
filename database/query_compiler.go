package database

import (
	"fmt"
	"strconv"
	"strings"
)

// compileSelect writes q as SQL, CakePHP's QueryCompiler::compile for a
// select: the parts in the order comment, with, select (with optimizer
// hints, modifiers and DISTINCT), from, join, where, group, having,
// window, order, limit, offset, union, except, intersect, epilog, each
// left out when empty. It
// writes the names as q holds them; SelectQuery.SQL quotes a copy first,
// as CakePHP's driver transforms the query before compiling it.
func compileSelect(q *SelectQuery, b *ValueBinder) (string, error) {
	if q.err != nil {
		return "", q.err
	}
	if len(q.fields) == 0 {
		return "", ErrEmptySelect
	}
	if n, ok := q.limit.(int); ok && n < 0 {
		return "", fmt.Errorf("%w: a negative limit (%d)", ErrInvalidQuery, n)
	}
	if n, ok := q.offset.(int); ok && n < 0 {
		return "", fmt.Errorf("%w: a negative offset (%d)", ErrInvalidQuery, n)
	}
	if hasOffset(q.offset) && q.limit == nil {
		return "", fmt.Errorf("%w: an offset needs a limit", ErrInvalidQuery)
	}
	var sql strings.Builder
	if err := q.compileHead(&sql, b); err != nil {
		return "", err
	}
	sets := len(q.union) > 0 || len(q.except) > 0 || len(q.intersect) > 0
	parenthesize := sets && q.conn.Driver().Supports(FeatureSetOperationsOrderBy, "")
	if parenthesize {
		sql.WriteString("(")
	}
	sql.WriteString("SELECT")
	if err := q.compileKeywordTail(&sql, b); err != nil {
		return "", err
	}
	sql.WriteString(" ")
	if len(q.distinctOn) > 0 {
		on, err := stringifyParts(q.distinctOn, b, "")
		if err != nil {
			return "", err
		}
		sql.WriteString("DISTINCT ON (" + strings.Join(on, ", ") + ") ")
	} else if q.distinct {
		sql.WriteString("DISTINCT ")
	}
	fields, err := stringifyParts(q.fields, b, " AS ")
	if err != nil {
		return "", err
	}
	sql.WriteString(strings.Join(fields, ", "))
	if len(q.from) > 0 {
		from, err := stringifyParts(q.from, b, " ")
		if err != nil {
			return "", err
		}
		sql.WriteString(" FROM " + strings.Join(from, ", "))
	}
	for _, j := range q.joins {
		join, err := compileJoin(j, b)
		if err != nil {
			return "", err
		}
		sql.WriteString(join)
	}
	if q.where != nil {
		where, err := q.where.SQL(b)
		if err != nil {
			return "", err
		}
		if where != "" {
			sql.WriteString(" WHERE " + where)
		}
	}
	if len(q.group) > 0 {
		group, err := stringifyParts(q.group, b, "")
		if err != nil {
			return "", err
		}
		sql.WriteString(" GROUP BY " + strings.Join(group, ", "))
	}
	if q.having != nil {
		having, err := q.having.SQL(b)
		if err != nil {
			return "", err
		}
		if having != "" {
			if q.conn.Driver().havingWithoutAliases() {
				if having, err = postgresHaving(q, having, b); err != nil {
					return "", err
				}
			}
			sql.WriteString(" HAVING " + having)
		}
	}
	if len(q.windows) > 0 {
		windows := make([]string, len(q.windows))
		for i, w := range q.windows {
			name, err := w.name.SQL(b)
			if err != nil {
				return "", err
			}
			window, err := w.window.SQL(b)
			if err != nil {
				return "", err
			}
			windows[i] = name + " AS (" + window + ")"
		}
		sql.WriteString(" WINDOW " + strings.Join(windows, ", "))
	}
	if q.order != nil && (len(q.order.parts) > 0 || q.order.err != nil) {
		order, err := q.order.SQL(b)
		if err != nil {
			return "", err
		}
		sql.WriteString(" " + order)
	}
	if q.limit != nil {
		limit, err := boundSQL(q.limit, b)
		if err != nil {
			return "", err
		}
		sql.WriteString(" LIMIT " + limit)
	}
	if hasOffset(q.offset) {
		offset, err := boundSQL(q.offset, b)
		if err != nil {
			return "", err
		}
		sql.WriteString(" OFFSET " + offset)
	}
	if parenthesize {
		sql.WriteString(")")
	}
	for _, set := range []struct {
		operation string
		queries   []setOperand
	}{{"UNION", q.union}, {"EXCEPT", q.except}, {"INTERSECT", q.intersect}} {
		for _, o := range set.queries {
			s, err := compileSetOperand(set.operation, o, parenthesize, b)
			if err != nil {
				return "", err
			}
			sql.WriteString(s)
		}
	}
	if err := q.compileEpilog(&sql, b); err != nil {
		return "", err
	}
	return sql.String(), nil
}

// compileSetOperand writes one query of a UNION, EXCEPT or INTERSECT,
// QueryCompiler::_buildSetOperationPart: "\nUNION [ALL ]query", the query
// in parentheses for a driver that accepts ORDER BY in each query of a
// set operation. A query that starts with a parenthesis (one with set
// operations of its own) loses its outer pair first, so that its parts
// join the list.
func compileSetOperand(operation string, o setOperand, parenthesize bool, b *ValueBinder) (string, error) {
	query, err := compileOperand("a set operation query", o.query, b)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(query, "(") && strings.HasSuffix(query, ")") {
		query = query[1 : len(query)-1]
	}
	all := ""
	if o.all {
		all = "ALL "
	}
	if parenthesize {
		query = "(" + query + ")"
	}
	return "\n" + operation + " " + all + query, nil
}

// compileOptimizerHint writes " /*+ hints */" for a driver that reads
// optimizer hint comments, QueryCompiler::_buildOptimizerHintPart, and
// nothing for one that does not.
func compileOptimizerHint(hints []string, d Driver) (string, error) {
	if len(hints) == 0 || !d.Supports(FeatureOptimizerHintComment, "") {
		return "", nil
	}
	for _, h := range hints {
		if err := checkComment("an optimizer hint", h); err != nil {
			return "", err
		}
	}
	return " /*+ " + strings.Join(hints, " ") + " */", nil
}

// postgresHaving replaces each alias of a function field in the HAVING
// conditions with the function, PostgresCompiler::_buildHavingPart, since
// PostgreSQL does not accept select aliases there. The alias is matched as
// a whole word, quoted or not, regardless of case. CakePHP also removes
// every double quote from the conditions, unquoting the other names in
// them; gocake keeps those (specs/database.md).
func postgresHaving(q *SelectQuery, having string, b *ValueBinder) (string, error) {
	for _, f := range q.fields {
		fn, _ := f.value.(Expression)
		if _, isFunction := f.value.(functionNode); !isFunction || f.alias == "" {
			continue
		}
		alias := strings.Trim(f.alias, `"`)
		function, err := fn.SQL(b)
		if err != nil {
			return "", err
		}
		var out strings.Builder
		splitSQL(having, "'\"", func(code bool, part string) {
			if !code {
				if part == "\""+alias+"\"" {
					out.WriteString(function)
				} else {
					out.WriteString(part)
				}
				return
			}
			for i := 0; i < len(part); {
				if isNameByte(part[i]) {
					j := i + 1
					for j < len(part) && isNameByte(part[j]) {
						j++
					}
					if (i == 0 || part[i-1] != ':') && strings.EqualFold(part[i:j], alias) {
						out.WriteString(function)
					} else {
						out.WriteString(part[i:j])
					}
					i = j
				} else {
					out.WriteByte(part[i])
					i++
				}
			}
		})
		having = out.String()
	}
	return having, nil
}

// stringifyParts writes fields or tables, an Expression in parentheses,
// each followed by sep and its alias when it has one
// (QueryCompiler::_stringifyExpressions and the select and from parts).
func stringifyParts(parts []queryPart, b *ValueBinder, sep string) ([]string, error) {
	out := make([]string, len(parts))
	for i, p := range parts {
		s, err := stringifyPart(p.value, b)
		if err != nil {
			return nil, err
		}
		if p.alias != "" {
			s += sep + p.alias
		}
		out[i] = s
	}
	return out, nil
}

// stringifyPart writes a string as it is and an Expression in parentheses.
func stringifyPart(v any, b *ValueBinder) (string, error) {
	if n, ok := v.(number); ok {
		return string(n), nil
	}
	e, ok := v.(Expression)
	if !ok {
		return compileOperand("a query part", v, b)
	}
	s, err := e.SQL(b)
	if err != nil {
		return "", err
	}
	return "(" + s + ")", nil
}

// compileJoin writes one join, QueryCompiler::_buildJoinPart; a join
// without conditions is ON 1 = 1.
func compileJoin(j joinPart, b *ValueBinder) (string, error) {
	switch j.kind {
	case JoinInner, JoinLeft, JoinRight:
	default:
		return "", fmt.Errorf("%w: unknown join type `%s`", ErrInvalidQuery, j.kind)
	}
	table, err := stringifyPart(j.table.value, b)
	if err != nil {
		return "", err
	}
	join := " " + string(j.kind) + " JOIN " + table
	if j.table.alias != "" {
		join += " " + j.table.alias
	}
	on, err := j.conditions.SQL(b)
	if err != nil {
		return "", err
	}
	if on == "" {
		on = "1 = 1"
	}
	return join + " ON " + on, nil
}

// compileWith writes the WITH clause and the space after it,
// QueryCompiler::_buildWithPart: WITH RECURSIVE when any common table
// expression is recursive.
func compileWith(ctes []*CommonTableExpression, b *ValueBinder) (string, error) {
	recursive := ""
	parts := make([]string, len(ctes))
	for i, c := range ctes {
		if c.IsRecursive() {
			recursive = "RECURSIVE "
		}
		s, err := c.SQL(b)
		if err != nil {
			return "", err
		}
		parts[i] = s
	}
	return "WITH " + recursive + strings.Join(parts, ", ") + " ", nil
}

// hasOffset reports whether an OFFSET value writes a clause: an
// Expression, or an int above 0.
func hasOffset(v any) bool {
	switch x := v.(type) {
	case int:
		return x > 0
	case Expression:
		return true
	}
	return false
}

// boundSQL writes a LIMIT or OFFSET value: an int as its digits, an
// Expression as its SQL (QueryCompiler's "%s" of the part).
func boundSQL(v any, b *ValueBinder) (string, error) {
	if e, ok := v.(Expression); ok {
		return e.SQL(b)
	}
	return strconv.Itoa(v.(int)), nil
}
