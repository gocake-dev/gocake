package migrations

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// HasPrimaryKey implements Adapter as the plugin's SQLite adapter does: the
// key's columns and columns are the same set, compared case-insensitively
// (so no columns match a table without a key). SQLite has no named
// constraints: a constraint name is an error wrapping ErrNamedConstraint.
func (a *SqliteAdapter) HasPrimaryKey(ctx context.Context, table string, columns []string, constraint string) (bool, error) {
	if constraint != "" {
		return false, fmt.Errorf("%w: cannot look up primary key %q", ErrNamedConstraint, constraint)
	}
	pk, _, err := primaryKey(ctx, a.dialect, table)
	if err != nil {
		return false, err
	}
	asked, have := lowerAll(columns), lowerAll(pk.Columns)
	return subsetOf(asked, have) && subsetOf(have, asked), nil
}

// changePrimaryKeyInstructions copies the table without its primary key
// (on its first column, as the plugin does), then copies it again with the
// key on the one new column. A key on several columns is an error wrapping
// ErrInvalidArgument: the plugin's SQLite adapter takes only a column name.
func (a *SqliteAdapter) changePrimaryKeyInstructions(ctx context.Context, table string, columns []string) (alterInstructions, error) {
	if len(columns) > 1 {
		js, _ := json.Marshal(columns)
		return alterInstructions{}, fmt.Errorf("%w: Invalid value for primary key: %s", ErrInvalidArgument, js)
	}
	var ins alterInstructions
	pk, _, err := primaryKey(ctx, a.dialect, table)
	if err != nil {
		return ins, err
	}
	if len(pk.Columns) > 0 {
		drop, err := a.dropPrimaryKeyInstructions(ctx, table, pk.Columns[0])
		if err != nil {
			return ins, err
		}
		ins.merge(drop)
	}
	if len(columns) == 1 {
		add, err := a.addPrimaryKeyInstructions(ctx, table, columns[0])
		if err != nil {
			return ins, err
		}
		ins.merge(add)
	}
	return ins, nil
}

// addPrimaryKeyInstructions copies the table with column declared NOT NULL
// PRIMARY KEY (AUTOINCREMENT when its type is INTEGER).
func (a *SqliteAdapter) addPrimaryKeyInstructions(ctx context.Context, table, column string) (alterInstructions, error) {
	q := regexp.QuoteMeta(column)
	pattern := regexp.MustCompile("(`" + q + "`|\"" + q + `"|\[` + q + `\])\s+(\w+(\(\d+\))?)(\s+(NOT )?NULL)?`)
	ins := a.beginAlterByCopyTable(table)
	ins.step(func(ctx context.Context, st *alterState) error {
		sql := replaceFirstOutsideStrings(pattern, st.createSQL, func(m []string) string {
			if m[2] == "INTEGER" {
				return m[1] + " INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT"
			}
			return m[1] + " " + m[2] + " NOT NULL PRIMARY KEY"
		})
		_, err := a.conn.Execute(ctx, sql)
		return err
	})
	ins.step(func(ctx context.Context, st *alterState) error {
		rows, err := fetchAll(ctx, a.conn, "PRAGMA table_info("+a.QuoteTableName(st.tmpTableName)+")")
		if err != nil {
			return err
		}
		st.selectColumns, st.writeColumns = nil, nil
		for _, row := range rows {
			name := a.QuoteColumnName(row["name"].String)
			st.selectColumns = append(st.selectColumns, name)
			st.writeColumns = append(st.writeColumns, name)
		}
		return nil
	})
	return a.endAlterByCopyTable(ctx, ins, table, "", "", true)
}

var sqlitePrimaryKeyClause = regexp.MustCompile(`(,?\s*PRIMARY KEY\s*\([^\)]*\)|\s+PRIMARY KEY(\s+AUTOINCREMENT)?)`)

// dropPrimaryKeyInstructions copies the table without the first PRIMARY KEY
// clause of its CREATE statement (outside its string literals). The children's foreign keys are not
// checked after this copy (they may reference the key's column until the
// next step declares a key again); the check before commit still runs.
func (a *SqliteAdapter) dropPrimaryKeyInstructions(ctx context.Context, table, column string) (alterInstructions, error) {
	ins := a.beginAlterByCopyTable(table)
	ins.step(func(ctx context.Context, st *alterState) error {
		loc := sqlitePrimaryKeyClause.FindStringIndex(maskSQLStrings(st.createSQL))
		sql := st.createSQL
		if loc != nil {
			sql = sql[:loc[0]] + sql[loc[1]:]
		}
		_, err := a.conn.Execute(ctx, sql)
		return err
	})
	ins.step(func(ctx context.Context, st *alterState) error {
		return a.calculateNewTableColumns(ctx, st, st.tmpTableName, column, column)
	})
	return a.endAlterByCopyTable(ctx, ins, table, "", "", false)
}

// getColumns returns the table's columns as the plugin's SQLite adapter
// reads them: name, CakePHP's abstract type (such as "integer" or "char"),
// whether it takes NULL, its default (see parseSqliteDefault), length as
// the limit, precision as the scale, comment, and whether it is the
// table's lone primary key column (identity). A table that does not exist
// has none.
func (a *SqliteAdapter) getColumns(ctx context.Context, table string) ([]*Column, error) {
	described, err := a.dialect.DescribeColumns(ctx, table)
	if err != nil {
		return nil, err
	}
	columns := make([]*Column, len(described))
	for i, c := range described {
		columns[i] = NewColumn().
			SetName(c.Name).
			SetType(c.Type).
			SetNull(c.Null == nil || *c.Null).
			SetDefault(parseSqliteDefault(c.Default, c.Type)).
			SetLimit(c.Length).
			SetScale(c.Precision).
			SetComment(c.Comment).
			SetIdentity(c.AutoIncrement)
	}
	return columns, nil
}

// sqliteDefaultToken splits a default expression into string literals,
// quoted identifiers, comments and the text between them (the plugin's
// tokenizer).
var sqliteDefaultToken = regexp.MustCompile("(?s)'(?:[^']|'')*'" + `|"(?:[^"]|"")*"` + "|`(?:[^`]|``)*`" +
	`|\[[^\]]*\]|--[^\r\n]*|/\*[^*]*\*+(?:[^/*][^*]*\*+)*/|[^/\-]+|.`)

var (
	sqliteDefaultCurrent = regexp.MustCompile(`(?i)^CURRENT_(?:DATE|TIME|TIMESTAMP)$`)
	sqliteDefaultInteger = regexp.MustCompile(`^[+-]?\d+$`)
	sqliteDefaultFloat   = regexp.MustCompile(`(?i)^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$`)
	sqliteDefaultHex     = regexp.MustCompile(`(?i)^0x[0-9a-f]+$`)
	sqliteDefaultNull    = regexp.MustCompile(`(?i)^null$`)
	// As in the plugin, the pattern is "starts with true or ends with
	// false".
	sqliteDefaultBool = regexp.MustCompile(`(?i)^true|false$`)
)

// parseSqliteDefault is the plugin's SqliteAdapter::parseDefaultValue: a
// default the schema dialect reported as text becomes a Literal for a text
// or string column, the upper-cased name of CURRENT_DATE/TIME/TIMESTAMP,
// an int (a bool for a boolean column's 0 or 1), a float64, the value of a
// hexadecimal literal, nil for NULL, a bool for TRUE/FALSE, and a
// Literal otherwise (the plugin's Expression). Comments and enclosing
// parentheses are ignored when looking for NULL and booleans.
func parseSqliteDefault(def any, columnType string) any {
	s, ok := def.(string)
	if !ok {
		return def
	}
	var b strings.Builder
	for _, token := range sqliteDefaultToken.FindAllString(s, -1) {
		if strings.HasPrefix(token, "/*") || strings.HasPrefix(token, "--") {
			token = " "
		}
		b.WriteString(token)
	}
	const space = " \t\n\r\x00\x0B"
	clean := strings.Trim(b.String(), space)
	bare := strings.TrimRight(strings.TrimLeft(clean, space+"("), space+")")
	switch {
	case columnType == TypeText || columnType == TypeString:
		return Literal(s)
	case sqliteDefaultCurrent.MatchString(s):
		return strings.ToUpper(s)
	case sqliteDefaultInteger.MatchString(s):
		n := phpIntCast(s)
		if columnType == TypeBoolean && (n == 0 || n == 1) {
			return n == 1
		}
		return n
	case sqliteDefaultFloat.MatchString(s):
		f, _ := strconv.ParseFloat(s, 64)
		return f
	case sqliteDefaultHex.MatchString(s):
		return hexdec(s[2:])
	case sqliteDefaultNull.MatchString(bare):
		return nil
	case sqliteDefaultBool.MatchString(bare):
		return slices.Contains([]string{"1", "true", "on", "yes"}, strings.ToLower(clean))
	}
	return Literal(s)
}

// phpIntCast converts a run of digits with an optional sign as PHP's (int)
// does, saturating at the int range.
func phpIntCast(s string) int {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		if strings.HasPrefix(s, "-") {
			return math.MinInt64
		}
		return math.MaxInt64
	}
	return int(n)
}

// hexdec is PHP's hexdec: an int, or a float64 when the value is past the
// int range.
func hexdec(digits string) any {
	if n, err := strconv.ParseInt(digits, 16, 64); err == nil {
		return int(n)
	}
	f := 0.0
	for _, c := range strings.ToLower(digits) {
		d := strings.IndexRune("0123456789abcdef", c)
		f = f*16 + float64(d)
	}
	return f
}
