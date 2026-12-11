package expressiontest

import (
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
)

// QueryExpression takes a key's operator from a whitelist and its field
// from a grammar, so a key cannot add a disjunction that widens a filter
// ({"1=1 OR id =": v} would select every row as CakePHP writes it).
func TestQueryExpressionRefusesSmuggledKeys(t *testing.T) {
	for _, key := range []string{"1=1 OR id =", "id = 1 OR id =", "id; DELETE FROM users;", "(1=1) OR id", "id # x", "id IN (1) OR"} {
		e := newExpr(map[string]any{key: 1})
		if _, err := e.SQL(new(database.ValueBinder)); !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("%q: err %v, want ErrInvalidExpression", key, err)
		}
	}
}

// Collations, date parts and interval units are written into the SQL
// unquoted: quotes must come in a matching pair (a lone one opens a
// literal), and a part or unit, which PostgreSQL writes inside a quoted
// interval literal, may hold no quote at all.
func TestSimpleStringsNeedMatchingQuotes(t *testing.T) {
	fb := database.FunctionsBuilder{}
	for name, err := range map[string]error{
		`DateAdd unit 'OR'`: fb.DateAdd("created", 5, "'OR'").Err(),
		`DateAdd unit day'`: fb.DateAdd("created", 5, "day'").Err(),
		`Extract part 'x'`:  fb.Extract("'x'", "created").Err(),
		`SetCollation 'x`:   database.NewIdentifierExpression("a").SetCollation("'x"),
		`SetCollation x"`:   database.NewIdentifierExpression("a").SetCollation(`x"`),
		`SetCollation 'x"`:  database.NewIdentifierExpression("a").SetCollation(`'x"`),
	} {
		if !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("%s: err %v, want ErrInvalidExpression", name, err)
		}
	}
	for _, ok := range []string{"utf8mb4_bin", "'utf8mb4_bin'", `"C"`} {
		if err := database.NewIdentifierExpression("a").SetCollation(ok); err != nil {
			t.Errorf("collation %s: %v", ok, err)
		}
	}
}

// Order fields given in a map nested in a list, and the keys of a plain
// OrderByExpression map, are checked as a string field is, so an ORDER BY
// map cannot carry SQL in its keys.
func TestOrderFieldKeysAreChecked(t *testing.T) {
	agg := database.NewStringAggExpression([]any{database.Literal("name"), ","}, nil, nil)
	agg.SetAggregateOrderBy([]any{map[string]any{"x) ; --": "ASC"}})
	if _, err := agg.SQL(new(database.ValueBinder)); !errors.Is(err, database.ErrInvalidExpression) {
		t.Errorf("nested map in SetAggregateOrderBy: err %v", err)
	}
	for _, key := range []string{"x) ; --", "id, (SELECT 1)", "id DESC, name", "(1)"} {
		o := database.NewOrderByExpression(map[string]any{key: "ASC"})
		if !errors.Is(o.Err(), database.ErrInvalidExpression) {
			t.Errorf("OrderByExpression key %q: err %v", key, o.Err())
		}
	}
	o := database.NewOrderByExpression([]any{map[string]any{"Articles.title": "DESC"}, map[string]any{"COUNT(id)": "asc"}})
	if sql, _ := dbtest.SQLOf(t, o); sql != "ORDER BY Articles.title DESC, COUNT(id) asc" {
		t.Errorf("valid keys: %q", sql)
	}
}

// MySQL's GROUP_CONCAT separator is written into the statement. Its
// byte-wise escaping is safe in UTF-8 only: in GBK or SJIS a backslash can
// hide in a multi-byte character, so there a separator with a backslash or
// a high byte is refused, and a plain one is still written.
func TestMysqlSeparatorNeedsSafeEncoding(t *testing.T) {
	gbk, err := database.NewDriver("Mysql", map[string]any{"database": "test", "encoding": "gbk"})
	if err != nil {
		t.Fatal(err)
	}
	utf, err := database.NewDriver("Mysql", map[string]any{"database": "test", "encoding": "utf8mb4"})
	if err != nil {
		t.Fatal(err)
	}
	agg := func(sep string) database.Expression {
		return database.NewStringAggExpression([]any{database.Literal("name"), sep}, nil, nil)
	}
	for _, sep := range []string{"\xbf\\", "\\", "é"} {
		if _, err := database.Translate(gbk, agg(sep)).SQL(new(database.ValueBinder)); !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("gbk %q: err %v", sep, err)
		}
		if _, err := database.Translate(utf, agg(sep)).SQL(new(database.ValueBinder)); err != nil {
			t.Errorf("utf8mb4 %q: %v", sep, err)
		}
	}
	if got, _ := dbtest.SQLOf(t, database.Translate(gbk, agg(", "))); got != "GROUP_CONCAT(name SEPARATOR ', ')" {
		t.Errorf("gbk plain separator: %q", got)
	}
}
