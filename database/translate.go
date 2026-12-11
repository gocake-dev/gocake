package database

import (
	"fmt"
	"strings"

	sqlite3 "modernc.org/sqlite/lib"
)

// Translate returns a copy of e rewritten into d's dialect: each node of the
// copy, e itself first, is passed to d.TranslateExpression (CakePHP's
// _expressionTranslators, run by the driver before compiling). e is not
// changed, so one tree can be compiled for several drivers.
func Translate(d Driver, e Expression) Expression {
	c := e.Clone()
	d.TranslateExpression(c)
	c.Traverse(d.TranslateExpression)
	return c
}

// prepareTree returns a copy of e with its names quoted and its nodes
// translated for d, as the driver's transformQuery does before compiling:
// each node, e first, is quoted (quoteExpression) and then translated. A
// SelectQuery in the tree is prepared by the same pass.
func prepareTree(d Driver, e Expression) Expression {
	c := e.Clone()
	visit := func(e Expression) {
		if s, ok := e.(*SelectQuery); ok {
			s.quoteParts(d)
			return
		}
		quoteExpression(d, e)
		d.TranslateExpression(e)
	}
	visit(c)
	c.Traverse(visit)
	return c
}

// functionNode is a FunctionExpression or an expression that embeds one
// (every aggregate): CakePHP's `instanceof FunctionExpression`, so the
// function translations apply to aggregates too.
type functionNode interface{ function() *FunctionExpression }

func (f *FunctionExpression) function() *FunctionExpression { return f }

func (d *Sqlite) supportsDistinctOn() bool { return false }
func (d *Mysql) supportsDistinctOn() bool  { return false }

// supportsDistinctOn: only PostgreSQL has DISTINCT ON (Postgres
// overrides Driver::_transformDistinct to keep it).
func (d *Postgres) supportsDistinctOn() bool { return true }

func (d *Sqlite) havingWithoutAliases() bool { return false }
func (d *Mysql) havingWithoutAliases() bool  { return false }

// havingWithoutAliases: PostgreSQL does not accept select aliases in
// HAVING (postgresHaving).
func (d *Postgres) havingWithoutAliases() bool { return true }

// TranslateExpression implements Driver: string aggregation is STRING_AGG
// from SQLite 3.44 on, GROUP_CONCAT before, in the standard syntax; the
// portable functions become SQLite's (translateSqliteFunction); a tuple
// comparison of several fields is rewritten (translateTupleComparison).
func (d *Sqlite) TranslateExpression(e Expression) {
	if t, ok := e.(*TupleComparison); ok {
		translateTupleComparison(t)
	}
	if s, ok := e.(*StringAggExpression); ok {
		name := "GROUP_CONCAT"
		if d.Supports(FeatureStringAgg, d.version) {
			name = "STRING_AGG"
		}
		s.SetName(name)
		s.SetSyntax(SyntaxStandard)
	}
	if f, ok := e.(functionNode); ok {
		translateSqliteFunction(f.function())
	}
}

// sqliteDateParts maps EXTRACT's parts to strftime's formats.
var sqliteDateParts = map[string]string{
	"day": "d", "hour": "H", "month": "m", "minute": "M",
	"second": "S", "week": "W", "year": "Y",
}

// translateSqliteFunction is CakePHP's Sqlite::_transformFunctionExpression.
// SQLite has no DATEDIFF, NOW, EXTRACT, DATE_ADD or DAYOFWEEK, so each is
// written with julianday/strftime/date. As in CakePHP, RAND() becomes
// ABS(RANDOM() % 1), which is always 0, and DATE_ADD keeps only the date.
func translateSqliteFunction(f *FunctionExpression) {
	switch f.name {
	case "CONCAT":
		f.SetName("").SetConjunction(" ||")
	case "DATEDIFF":
		f.SetName("ROUND").SetConjunction("-")
		for i, p := range f.params {
			f.params[i] = wrapParam("JULIANDAY", p)
		}
	case "NOW":
		f.SetName("DATETIME").Add([]any{Literal("'now'")}, nil)
	case "RAND":
		f.SetName("ABS").Prepend([]any{Literal("RANDOM() % 1")}, nil)
	case "CURRENT_DATE":
		f.SetName("DATE").Add([]any{Literal("'now'")}, nil)
	case "CURRENT_TIME":
		f.SetName("TIME").Add([]any{Literal("'now'")}, nil)
	case "EXTRACT":
		f.SetName("STRFTIME").SetConjunction(" ,")
		if len(f.params) > 0 {
			if part, ok := f.params[0].(string); ok {
				if format, ok := sqliteDateParts[strings.TrimRight(strings.ToLower(part), "s")]; ok {
					f.params[0] = functionParam{value: "%" + format}
				}
			}
		}
	case "DATE_ADD":
		f.SetName("DATE").SetConjunction(",")
		if len(f.params) > 1 {
			if interval, ok := f.params[1].(string); ok {
				f.params[1] = functionParam{value: interval}
			}
		}
	case "DAYOFWEEK":
		// strftime's %w counts from 0 for Sunday; DAYOFWEEK from 1.
		f.SetName("STRFTIME").SetConjunction(" ").
			Prepend([]any{Literal("'%w', ")}, nil).
			Add([]any{Literal(") + (1")}, nil)
	case "JSON_VALUE":
		f.SetName("JSON_EXTRACT")
	}
}

// wrapParam returns name(p) for an argument p of another function, as it
// is stored there (SQL text, an Expression or a bound value).
func wrapParam(name string, p any) *FunctionExpression {
	return &FunctionExpression{name: name, params: []any{p}, conjunction: ",", returnType: "string"}
}

// sqliteVersion is the version of the SQLite library linked in: it is the
// server, so it is known without connecting.
const sqliteVersion = sqlite3.SQLITE_VERSION

// TranslateExpression implements Driver: string aggregation is
// GROUP_CONCAT(... SEPARATOR ...) with a string separator written as a
// quoted literal (the server refuses a placeholder there), and IS [NOT]
// DISTINCT FROM, which MySQL and MariaDB lack, is the null-safe <=>
// (negated for IS DISTINCT FROM).
// CakePHP writes STRING_AGG on MariaDB 10.5+, which MariaDB (11.4
// checked) does not have.
func (d *Mysql) TranslateExpression(e Expression) {
	switch e := e.(type) {
	case *StringAggExpression:
		e.SetName("GROUP_CONCAT")
		e.SetSyntax(SyntaxGroupConcat)
		e.inlineSeparator(d.quoteLiteral)
	case *DistinctComparisonExpression:
		switch strings.ToUpper(e.Operator()) {
		case "IS NOT DISTINCT FROM":
			e.SetOperator("<=>")
		case "IS DISTINCT FROM":
			e.SetOperator("<=>")
			e.SetNot(!e.not)
		}
	}
}

// TranslateExpression implements Driver: string aggregation is STRING_AGG
// in the standard syntax, a collation is a quoted name, and the portable
// functions become PostgreSQL's (translatePostgresFunction).
func (d *Postgres) TranslateExpression(e Expression) {
	switch e := e.(type) {
	case *StringAggExpression:
		e.SetName("STRING_AGG")
		e.SetSyntax(SyntaxStandard)
	case *IdentifierExpression:
		if e.collation != "" {
			e.collation = `"` + strings.Trim(e.collation, `"`) + `"`
		}
	case *StringExpression:
		e.collation = `"` + strings.Trim(e.collation, `"`) + `"`
	}
	if f, ok := e.(functionNode); ok {
		translatePostgresFunction(f.function())
	}
}

// translatePostgresFunction is CakePHP's
// Postgres::_transformFunctionExpression. JSON_VALUE's document, when it is
// not a column name, is cast with CAST(... AS jsonb) (CakePHP appends
// ::jsonb to whatever it is, which only works for SQL text).
func translatePostgresFunction(f *FunctionExpression) {
	switch f.name {
	case "CONCAT":
		f.SetName("").SetConjunction(" ||")
	case "DATEDIFF":
		f.SetName("").SetConjunction("-")
		for i, p := range f.params {
			f.params[i] = wrapParam("DATE", p)
		}
	case "CURRENT_DATE", "CURRENT_TIME":
		kind := "date"
		if f.name == "CURRENT_TIME" {
			kind = "time"
		}
		now := wrapParam("LOCALTIMESTAMP", " 0 ")
		f.SetName("CAST").SetConjunction(" AS ").Add([]any{now, Literal(kind)}, nil)
	case "NOW":
		f.SetName("LOCALTIMESTAMP").Add([]any{Literal(" 0 ")}, nil)
	case "RAND":
		f.SetName("RANDOM")
	case "DATE_ADD":
		f.SetName("").SetConjunction(" + INTERVAL")
		if len(f.params) > 1 {
			if interval, ok := f.params[1].(string); ok {
				f.params[1] = "'" + interval + "'"
			}
		}
	case "DAYOFWEEK":
		// EXTRACT(DOW ...) counts from 0 for Sunday; DAYOFWEEK from 1.
		f.SetName("EXTRACT").SetConjunction(" ").
			Prepend([]any{Literal("DOW FROM")}, nil).
			Add([]any{Literal(") + (1")}, nil)
	case "JSON_VALUE":
		f.SetName("JSONB_PATH_QUERY")
		if len(f.params) > 0 {
			if document, ok := f.params[0].(string); ok {
				f.params[0] = document + "::jsonb"
			} else {
				f.params[0] = &FunctionExpression{name: "CAST", params: []any{f.params[0], "jsonb"}, conjunction: " AS", returnType: "string"}
			}
		}
	}
}

// translateTupleComparison is CakePHP's
// TupleComparisonTranslatorTrait::_transformTupleComparison, which SQLite
// uses: SQLite compares row values, but takes only a subquery on the
// right of a row IN, so "(a, b) IN ((1, 2), (3, 4))" cannot run there.
//
// With a SelectQuery value, "(a, b) IN (SELECT c, d FROM t WHERE w)"
// becomes "(1) = (SELECT (1) FROM t WHERE w AND a = c AND b = d)", the
// subquery changed in place. With a list of tuples (or one, for =) the
// comparison is written as the conditions themselves, "((a = :c0 AND
// b = :c1) OR (a = :c2 AND b = :c3))", the values bound with the types
// of their positions (CakePHP wraps them in "1 = (SELECT 1 WHERE ...)",
// which selects the same rows; specs/database-expressions.md).
//
// Only IN and = can be rewritten: any other operator is
// ErrInvalidExpression when the comparison is compiled. A comparison of
// one field, of another kind of Expression, or of no tuples is left as it
// is.
func translateTupleComparison(e *TupleComparison) {
	if err := e.SetValue(e.value); err != nil {
		e.translateErr = err
		return
	}
	if !e.fieldList || e.translated != nil || e.translateErr != nil {
		return
	}
	operator := strings.ToUpper(e.operator)
	if operator != "IN" && operator != "=" {
		e.translateErr = fmt.Errorf("%w: tuple comparison transform only supports the `IN` and `=` operators, `%s` given", ErrInvalidExpression, operator)
		return
	}
	one := func() *QueryExpression { return NewQueryExpression("1", nil, "AND") }
	switch value := e.value.(type) {
	case *SelectQuery:
		if len(value.fields) < len(e.fields) {
			e.translateErr = fmt.Errorf("%w: the subquery of a tuple comparison selects %d fields for %d", ErrInvalidExpression, len(value.fields), len(e.fields))
			return
		}
		for i, field := range e.fields {
			selected := value.fields[i].value
			if s, ok := selected.(string); ok {
				selected = NewIdentifierExpression(s)
			}
			value.Where(NewComparisonExpression(field, selected, "", "="))
		}
		value.fields = []queryPart{{value: one()}}
		e.fields, e.fieldList, e.operator = []any{one()}, false, "="
	case []any:
		tuples := value
		if !e.IsMulti() {
			tuples = []any{value}
		}
		if len(tuples) == 0 {
			return
		}
		either := NewQueryExpression(nil, nil, "OR")
		for _, item := range tuples {
			tuple, ok := item.([]any)
			if !ok {
				// An Expression standing for a whole tuple cannot be
				// split into fields.
				e.translateErr = fmt.Errorf("%w: a tuple comparison with an Expression for a tuple cannot be rewritten for SQLite", ErrInvalidExpression)
				return
			}
			if len(tuple) != len(e.fields) {
				// One condition per value would drop the fields without
				// one and widen the filter; MySQL and PostgreSQL refuse
				// the mismatch, so SQLite does too.
				e.translateErr = fmt.Errorf("%w: a tuple of %d values compared with %d fields", ErrInvalidExpression, len(tuple), len(e.fields))
				return
			}
			all := NewQueryExpression(nil, nil, "AND")
			for i, v := range tuple {
				typ := ""
				if i < len(e.types) {
					typ = e.types[i]
				}
				if name, ok := e.fields[i].(string); ok {
					all.Add(map[string]any{name: v}, map[string]string{name: typ})
				} else {
					all.Add(NewComparisonExpression(e.fields[i], v, typ, "="), nil)
				}
			}
			either.Add(all, nil)
		}
		e.translated = either
	}
}
