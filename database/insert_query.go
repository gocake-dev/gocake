package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrEmptyInsert is returned when an INSERT has no table or no columns.
var ErrEmptyInsert = errors.New("an insert query needs a table and columns")

// InsertQuery builds an INSERT statement, CakePHP's
// Database\Query\InsertQuery: common table expressions, optimizer hints,
// modifiers, the table and columns, the values (a ValuesExpression: rows
// keyed by column, or a query whose rows are inserted) and an epilog.
type InsertQuery struct {
	queryCommon
	table   string
	columns []any             // names (strings) and Expressions; nil until Insert
	values  *ValuesExpression // nil until Insert; typed by the query's type map
}

// InsertQuery returns an INSERT into table for c, Connection::insertQuery;
// "" leaves the table to Into.
func (c *Connection) InsertQuery(table string) *InsertQuery {
	return &InsertQuery{queryCommon: queryCommon{conn: c, typeMap: NewTypeMap(nil)}, table: table}
}

// Insert sets the columns the values are given for, replacing earlier
// ones (InsertQuery::insert): names, Expressions, or integers (written as
// names, as PHP's insert([123])). At least one column is required. A
// name must be a column name ("title", "Table.long name", a quoted name):
// anything else, which CakePHP would write as it is, is ErrInvalidQuery.
func (q *InsertQuery) Insert(columns ...any) *InsertQuery {
	if len(columns) == 0 {
		q.fail(fmt.Errorf("%w: at least 1 column is required to perform an insert", ErrEmptyInsert))
		return q
	}
	cols := make([]any, len(columns))
	for i, c := range columns {
		switch v := c.(type) {
		case string:
			if !columnName(v) {
				q.fail(fmt.Errorf("%w: column `%s` of an insert is not a column name", ErrInvalidQuery, v))
				return q
			}
			cols[i] = v
		case Expression:
			cols[i] = v
		case int:
			cols[i] = strconv.Itoa(v)
		case int64:
			cols[i] = strconv.FormatInt(v, 10)
		default:
			q.fail(fmt.Errorf("%w: a column of an insert must be a string or an Expression, got %T", ErrInvalidQuery, c))
			return q
		}
	}
	q.columns = cols
	if q.values == nil {
		q.values = NewValuesExpression(cols, q.typeMap)
	} else {
		q.values.SetColumns(cols)
	}
	return q
}

// Types sets the types the columns' values are bound with, the $types of
// CakePHP's insert($columns, $types).
func (q *InsertQuery) Types(types map[string]string) *InsertQuery {
	q.typeMap.SetTypes(types)
	return q
}

// SetDefaultTypes sets the default types of the query's type map on a new
// map, TypeMapTrait::setDefaultTypes: the types a column's values are
// bound with when Types names none. Set them before Insert, which gives
// the values the map in place then.
func (q *InsertQuery) SetDefaultTypes(types map[string]string) *InsertQuery {
	q.setDefaultTypes(types)
	return q
}

// DefaultTypes returns a copy of the default types of the query's type
// map, TypeMapTrait::getDefaultTypes.
func (q *InsertQuery) DefaultTypes() map[string]string { return q.defaultTypes() }

// SetTypeBuilder sets the function that builds, by name, the types the
// query's bound values are converted with when it runs; nil means
// BuildType. The ORM gives its queries one whose date-time types write
// in the connection's session zone. A subquery's values are bound by
// the query that runs it, with that query's builder.
func (q *InsertQuery) SetTypeBuilder(build func(name string) Type) *InsertQuery {
	q.typeBuilder = build
	return q
}

// Into sets the table, a name quoted when the SQL is built.
func (q *InsertQuery) Into(table string) *InsertQuery {
	q.table = table
	return q
}

// Values adds a row (a map of column to value; columns it leaves out are
// inserted as NULL), sets a query whose rows are inserted (a SelectQuery),
// or replaces the values with a *ValuesExpression, which is given the
// query's type map so that Types keeps applying to it. Values before
// Insert, and rows mixed with a query, are ErrInvalidQuery when the SQL is
// built.
func (q *InsertQuery) Values(data any) *InsertQuery {
	if q.columns == nil {
		q.fail(fmt.Errorf("%w: you cannot add values before defining columns to use", ErrInvalidQuery))
		return q
	}
	if v, ok := data.(*ValuesExpression); ok {
		q.values = v.SetTypeMap(q.typeMap)
		return q
	}
	if err := q.values.Add(data); err != nil {
		q.fail(err)
	}
	return q
}

// ValuesExpression returns the values, nil before Insert (the "values"
// clause).
func (q *InsertQuery) ValuesExpression() *ValuesExpression { return q.values }

// With adds common table expressions written before INSERT, as
// SelectQuery.With. MySQL and MariaDB accept none before an INSERT; a
// SelectQuery given to Values may have its own.
func (q *InsertQuery) With(ctes ...any) *InsertQuery {
	q.addWith(ctes)
	return q
}

// Modifier adds words written after INSERT, such as MySQL's IGNORE, as
// SelectQuery.Modifier.
func (q *InsertQuery) Modifier(modifiers ...any) *InsertQuery {
	q.addModifiers(modifiers)
	return q
}

// OptimizerHint adds optimizer hints written after INSERT, as
// SelectQuery.OptimizerHint.
func (q *InsertQuery) OptimizerHint(hints ...string) *InsertQuery {
	q.hints = append(q.hints, hints...)
	return q
}

// Comment sets the comment written before the statement, as
// SelectQuery.Comment.
func (q *InsertQuery) Comment(text string) *InsertQuery {
	q.comment = text
	return q
}

// Epilog sets SQL written at the end of the statement, such as
// "RETURNING id" on PostgreSQL and SQLite, as SelectQuery.Epilog.
func (q *InsertQuery) Epilog(expression any) *InsertQuery {
	q.setEpilog(expression)
	return q
}

// Reset empties the given clauses (comment, with, optimizer hints,
// modifiers, insert (table and columns), values, epilog). Any other
// clause makes SQL return ErrInvalidQuery.
func (q *InsertQuery) Reset(clauses ...Clause) *InsertQuery {
	for _, c := range clauses {
		if q.reset(c) {
			continue
		}
		switch c {
		case ClauseInsert:
			q.table, q.columns = "", nil
			if q.values != nil {
				q.values.SetColumns(nil)
			}
		case ClauseValues:
			q.values = nil
			if q.columns != nil {
				q.values = NewValuesExpression(q.columns, q.typeMap)
			}
		default:
			q.fail(fmt.Errorf("%w: an insert query has no %q clause", ErrInvalidQuery, c))
		}
	}
	return q
}

// Clone returns a copy of q whose parts are copies, so changing one does
// not change the other. The copy's values are typed by the copy's own type
// map, so Types on the copy reaches them as it does on q.
func (q *InsertQuery) Clone() *InsertQuery {
	c := &InsertQuery{queryCommon: q.cloneCommon(), table: q.table}
	c.typeMap = q.typeMap.Clone()
	if q.columns != nil {
		c.columns = make([]any, len(q.columns))
		for i, col := range q.columns {
			c.columns[i] = cloneOperand(col)
		}
	}
	if q.values != nil {
		c.values = q.values.Clone().(*ValuesExpression).SetTypeMap(c.typeMap)
	}
	return c
}

// SQL returns the statement with CakePHP's named placeholders (":c0"),
// its values bound to b: comment, WITH, INSERT with optimizer hints and
// modifiers, INTO the table and columns, the values and the epilog
// (_insertParts). Names are quoted on a copy, so q is not changed.
func (q *InsertQuery) SQL(b *ValueBinder) (string, error) {
	if b == nil {
		b = q.ownBinder()
	}
	if q.err != nil {
		return "", q.err
	}
	if q.table == "" {
		return "", fmt.Errorf("%w: could not compile insert query, no table was specified; use Into to define a table", ErrEmptyInsert)
	}
	if len(q.columns) == 0 {
		return "", fmt.Errorf("%w: no columns were specified; use Insert to define them", ErrEmptyInsert)
	}
	p := q.prepare(q.conn.Driver())
	var sql strings.Builder
	if err := p.compileHead(&sql, b); err != nil {
		return "", err
	}
	sql.WriteString("INSERT")
	if err := p.compileKeywordTail(&sql, b); err != nil {
		return "", err
	}
	columns := make([]string, len(p.columns))
	for i, c := range p.columns {
		s, err := stringifyPart(c, b)
		if err != nil {
			return "", err
		}
		columns[i] = s
	}
	sql.WriteString(" INTO " + p.table + " (" + strings.Join(columns, ", ") + ")")
	if p.values != nil {
		values, err := p.values.SQL(b)
		if err != nil {
			return "", err
		}
		sql.WriteString(values)
	}
	if err := p.compileEpilog(&sql, b); err != nil {
		return "", err
	}
	q.propagateBindings(sql.String(), b)
	return sql.String(), nil
}

// prepare returns a copy of q quoted and translated for d: the table and
// the name columns quoted (IdentifierQuoter::_quoteInsert), the values'
// expressions and query prepared. The values keep the plain column names,
// so rows are matched to columns without unquoting them. On PostgreSQL a
// query without an epilog gets "RETURNING *" (_insertQueryTranslator), so
// the inserted rows can be read back.
func (q *InsertQuery) prepare(d Driver) *InsertQuery {
	c := &InsertQuery{
		queryCommon: q.prepareCommon(d),
		table:       d.QuoteIdentifier(q.table),
		columns:     make([]any, len(q.columns)),
	}
	for i, col := range q.columns {
		switch v := col.(type) {
		case string:
			c.columns[i] = d.QuoteIdentifier(v)
		case Expression:
			c.columns[i] = prepareTree(d, v)
		}
	}
	if q.values != nil {
		c.values = prepareTree(d, q.values).(*ValuesExpression)
	}
	if d.InsertIDReturning() && isEmptyValue(c.epilog) {
		c.epilog = "RETURNING *"
	}
	return c
}

// Statement returns the statement as the connection runs it: "?"
// placeholders and the values bound to them, converted through their
// types.
func (q *InsertQuery) Statement() (string, []any, error) {
	b := q.ownBinder()
	query, err := q.SQL(b)
	if err != nil {
		return "", nil, err
	}
	return b.positional(query, q.conn.Driver(), q.typeBuilderOrDefault())
}

// ErrNoRowInserted is ExecuteID's error for a statement that ran and
// inserted no row, so that there is no id to return: a BEFORE trigger or
// a rule skipped the row. A save treats it as Table::_insert treats a
// row count of zero: the save fails without an error of the database.
var ErrNoRowInserted = errors.New("the statement inserted no row")

// Execute runs the statement; Result.RowsAffected counts the rows
// inserted (on PostgreSQL the rows RETURNING * gives are discarded).
func (q *InsertQuery) Execute(ctx context.Context) (sql.Result, error) {
	query, args, err := q.Statement()
	if err != nil {
		return nil, err
	}
	res, err := q.conn.Execute(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	q.markRan(query, args)
	return res, nil
}

// ExecuteID runs the statement, which must insert one row of values, and
// returns the value of the row's auto-increment column idColumn: the
// driver's last insert id, or on PostgreSQL the column read from the row
// RETURNING * gives back (so the query may have no epilog there). A
// statement that inserts no row (a trigger or rule skipped it) is
// ErrNoRowInserted.
func (q *InsertQuery) ExecuteID(ctx context.Context, idColumn string) (int64, error) {
	if q.values == nil || q.values.query != nil || len(q.values.rows) != 1 {
		return 0, fmt.Errorf("%w: ExecuteID inserts one row of values", ErrInvalidQuery)
	}
	if q.conn.driver.InsertIDReturning() && !isEmptyValue(q.epilog) {
		return 0, fmt.Errorf("%w: ExecuteID reads the id from RETURNING *; the query has an epilog", ErrInvalidQuery)
	}
	query, args, err := q.Statement()
	if err != nil {
		return 0, err
	}
	if !q.conn.driver.InsertIDReturning() {
		res, err := q.conn.Execute(ctx, query, args...)
		if err != nil {
			return 0, err
		}
		q.markRan(query, args)
		if n, err := res.RowsAffected(); err == nil && n == 0 {
			return 0, ErrNoRowInserted
		}
		id, err := res.LastInsertId()
		if err != nil {
			return 0, newQueryError(q.conn.driver, query, args, err)
		}
		return id, nil
	}
	rows, err := q.conn.Query(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	q.markRan(query, args)
	defer func() { _ = rows.Close() }()
	columns := rows.Columns()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return 0, newQueryError(q.conn.driver, query, args, err)
		}
		return 0, ErrNoRowInserted
	}
	var id sql.NullInt64
	found := false
	dest := make([]any, len(columns))
	for i, c := range columns {
		if c == idColumn && !found {
			dest[i], found = &id, true
			continue
		}
		dest[i] = new(any)
	}
	if !found {
		return 0, newQueryError(q.conn.driver, query, args, fmt.Errorf("the row returned has no column %q", idColumn))
	}
	if err := rows.Scan(dest...); err != nil {
		return 0, newQueryError(q.conn.driver, query, args, err)
	}
	if !id.Valid {
		return 0, newQueryError(q.conn.driver, query, args, fmt.Errorf("the column %q returned is NULL", idColumn))
	}
	return id.Int64, rows.Err()
}
