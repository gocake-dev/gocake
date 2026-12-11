package database_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// An aggregate's name is written unquoted, like any function's, so it must
// not be able to carry a condition.
//
// Ports: Database/Expression/AggregateExpressionTest::testInvalidName
func TestAggregateExpressionInvalidName(t *testing.T) {
	f := database.NewAggregateExpression("OR 1 = 1", nil, nil, "")
	if _, err := f.SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatalf("SQL err = %v", err)
	}
}

// FILTER (WHERE ...) restricts the rows one aggregate sees, so several
// differently filtered counts fit in one query; conditions added later are
// ANDed with the earlier ones, and a func builds them like Where's.
//
// Ports: Database/Expression/AggregateExpressionTest::testFilter
func TestAggregateExpressionFilter(t *testing.T) {
	f := database.NewAggregateExpression("MyFunction", nil, nil, "").
		Filter(map[string]any{"this": database.NewIdentifierExpression("that")}, nil)
	if sql, _ := dbtest.SQLOf(t, f); sql != "MyFunction() FILTER (WHERE this = that)" {
		t.Fatalf("one condition: %q", sql)
	}
	f.Filter(func(q, _ *database.QueryExpression) any {
		return q.Add(map[string]any{"this2": database.NewIdentifierExpression("that2")}, nil)
	}, nil)
	if sql, _ := dbtest.SQLOf(t, f); sql != "MyFunction() FILTER (WHERE (this = that AND this2 = that2))" {
		t.Fatalf("two conditions: %q", sql)
	}
	f.Over("")
	if sql, _ := dbtest.SQLOf(t, f); sql != "MyFunction() FILTER (WHERE (this = that AND this2 = that2)) OVER ()" {
		t.Fatalf("filter and window: %q", sql)
	}
	g := database.NewAggregateExpression("COUNT", []any{database.Literal("*")}, nil, "integer").
		Filter(map[string]any{"published": true}, map[string]string{"published": "boolean"})
	sql, b := dbtest.SQLOf(t, g)
	if sql != "COUNT(*) FILTER (WHERE published = :c0)" || b.Bindings()[0].Type != "boolean" {
		t.Fatalf("bound filter: %q %v", sql, b.Bindings())
	}
}

// The ORM and the drivers walk a tree to rewrite it, so the filter and the
// window must be reached; a copy must not share either with the original.
//
// Ports: Database/Expression/AggregateExpressionTest::testTraverse, Database/Expression/AggregateExpressionTest::testCloning
func TestAggregateExpressionTraverseAndClone(t *testing.T) {
	a := database.NewAggregateExpression("MyFunction", nil, nil, "").Filter(map[string]any{"this": true}, nil).Over("")
	visited := dbtest.VisitAll(a)
	if len(visited) != 4 || visited[0] != a.FilterExpression() || visited[2] != a.Window() {
		t.Fatalf("visited %#v", visited)
	}
	if _, ok := visited[1].(*database.ComparisonExpression); !ok {
		t.Fatalf("second visit %T", visited[1])
	}
	if id, ok := visited[3].(*database.IdentifierExpression); !ok || id.Identifier() != "" {
		t.Fatalf("fourth visit %#v", visited[3])
	}
	c := a.Clone().(*database.AggregateExpression).Filter(map[string]any{"new": 1}, nil)
	first, _ := dbtest.SQLOf(t, a)
	second, _ := dbtest.SQLOf(t, c)
	if first == second || first != "MyFunction() FILTER (WHERE this = :c0) OVER ()" {
		t.Fatalf("original %q, copy %q", first, second)
	}

	p := database.NewAggregateExpression("MyFunction", nil, nil, "").Partition("test")
	q := p.Clone().(*database.AggregateExpression).Partition("new")
	if dbtest.MustSQL(t, p) != "MyFunction() OVER (PARTITION BY test)" || dbtest.MustSQL(t, q) != "MyFunction() OVER (PARTITION BY test, new)" {
		t.Fatalf("window copy: original %q, copy %q", dbtest.MustSQL(t, p), dbtest.MustSQL(t, q))
	}
}

// OVER () makes an aggregate a window function over the whole result; a
// name refers to a window defined on the query and is written bare.
//
// Ports: Database/Expression/AggregateExpressionTest::testEmptyWindow
func TestAggregateExpressionEmptyWindow(t *testing.T) {
	f := database.NewAggregateExpression("MyFunction", nil, nil, "").Over("")
	dbtest.CheckSQL(t, f, "MyFunction() OVER ()")
	if f.Count() != 2 {
		t.Errorf("Count = %d, want 2 (the call and its window)", f.Count())
	}
	dbtest.CheckSQL(t, database.NewAggregateExpression("MyFunction", nil, nil, "").Over("name"), "MyFunction() OVER name")
	dbtest.CheckInvalid(t, "window name", database.NewAggregateExpression("MyFunction", nil, nil, "").Over("a b"))
}

// The window methods on an aggregate build its window, so a running total
// reads as one chain.
//
// Ports: Database/Expression/AggregateExpressionTest::testWindowInterface
func TestAggregateExpressionWindowMethods(t *testing.T) {
	agg := func() *database.AggregateExpression {
		return database.NewAggregateExpression("MyFunction", nil, nil, "")
	}
	u := database.Unbounded
	cases := []struct {
		e    *database.AggregateExpression
		want string
	}{
		{agg().Partition("test"), "PARTITION BY test"},
		{agg().OrderBy("test"), "ORDER BY test"},
		{agg().Range(nil, 0), "RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW"},
		{agg().Range(nil, nil), "RANGE BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING"},
		{agg().Rows(u, 0), "ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW"},
		{agg().Rows(u, u), "ROWS BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING"},
		{agg().Groups(u, 0), "GROUPS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW"},
		{agg().Groups(u, u), "GROUPS BETWEEN UNBOUNDED PRECEDING AND UNBOUNDED FOLLOWING"},
		{agg().Frame(database.FrameRange, 2, database.Preceding, 1, database.Preceding), "RANGE BETWEEN 2 PRECEDING AND 1 PRECEDING"},
		{agg().ExcludeCurrent(), ""},
		{agg().Range(nil, 0).ExcludeCurrent(), "RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW EXCLUDE CURRENT ROW"},
		{agg().Range(nil, 0).ExcludeGroup(), "RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW EXCLUDE GROUP"},
		{agg().Range(nil, 0).ExcludeTies(), "RANGE BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW EXCLUDE TIES"},
	}
	for _, c := range cases {
		dbtest.CheckSQL(t, c.e, "MyFunction() OVER ("+c.want+")")
	}
	bad := agg().Partition("a; DROP")
	if !errors.Is(bad.Err(), database.ErrInvalidExpression) {
		t.Errorf("Err() = %v", bad.Err())
	}
}

// ORDER BY inside an aggregate takes fields and directions; a direction in
// map form must be ASC or DESC, so a map cannot smuggle SQL.
func TestOrderByExpression(t *testing.T) {
	o := database.NewOrderByExpression([]any{"a", map[string]any{"b": "desc"}, database.NewIdentifierExpression("c")})
	if sql, _ := dbtest.SQLOf(t, o); sql != "ORDER BY a, b desc, c" {
		t.Fatalf("order: %q", sql)
	}
	bad := database.NewOrderByExpression(map[string]any{"a": "ASC, (SELECT 1)"})
	if _, err := bad.SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatalf("bad direction err = %v", err)
	}
}

// EachPart tells a map entry's field from a positional part, so that the
// ORM's subquery strategy can find the columns a query sorts on.
func TestOrderByExpressionEachPart(t *testing.T) {
	c := database.NewOrderClauseExpression("Authors.name", "asc")
	o := database.NewOrderByExpression([]any{"a DESC", map[string]any{"b": "desc"}, c})
	var got []string
	o.EachPart(func(field string, value any) {
		got = append(got, fmt.Sprintf("%s=%v", field, value))
	})
	want := []string{"=a DESC", "b=desc", fmt.Sprintf("=%v", c)}
	if !slices.Equal(got, want) {
		t.Fatalf("parts %q, want %q", got, want)
	}
}

// String aggregation is spelled differently by every database; the
// expression holds the parts and each syntax writes them in its own order.
// Fields of its order must be plain names, since they are not quoted.
func TestStringAggExpressionSyntaxes(t *testing.T) {
	s := database.NewStringAggExpression([]any{database.Literal("name"), ","}, nil, map[string]any{"sort_order": "DESC"})
	want := map[database.StringAggSyntax]string{
		database.SyntaxStandard:    "STRING_AGG(name, :param0 ORDER BY sort_order DESC)",
		database.SyntaxWithinGroup: "STRING_AGG(name, :param0) WITHIN GROUP (ORDER BY sort_order DESC)",
		database.SyntaxGroupConcat: "STRING_AGG(name ORDER BY sort_order DESC SEPARATOR :param0)",
	}
	for syntax, sql := range want {
		if got, _ := dbtest.SQLOf(t, s.SetSyntax(syntax)); got != sql {
			t.Errorf("%s: %q, want %q", syntax, got, sql)
		}
	}
	if s.Count() != 4 {
		t.Errorf("Count = %d", s.Count())
	}
	unordered := database.NewStringAggExpression([]any{database.Literal("name"), ","}, nil, nil)
	if got, _ := dbtest.SQLOf(t, unordered); got != "STRING_AGG(name, :param0)" {
		t.Errorf("no order: %q", got)
	}
	for _, order := range []any{"a; DROP", []any{"x y"}, map[string]any{"a) OR (1": "ASC"}} {
		bad := database.NewStringAggExpression([]any{database.Literal("name"), ","}, nil, order)
		if _, err := bad.SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("order %#v: err = %v", order, err)
		}
	}
	if _, err := unordered.SetSyntax("other").SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
		t.Errorf("unknown syntax: err = %v", err)
	}
}

// Each driver writes string aggregation in its server's syntax: STRING_AGG
// on PostgreSQL and SQLite 3.44+, GROUP_CONCAT before SQLite 3.44 and on
// MySQL, where a string separator is a quoted literal because the server
// refuses a placeholder after SEPARATOR. Translate works on a copy, so the portable tree can be reused.
//
// Ports: Database/Driver/SqliteTest::testStringAggTranslation, Database/Driver/MysqlTest::testStringAggTranslationForMysql, Database/Driver/PostgresTest::testStringAggTranslation
func TestStringAggTranslation(t *testing.T) {
	agg := database.NewStringAggExpression([]any{database.Literal("name"), ","}, nil, map[string]any{"sort_order": "DESC"})
	old := dbtest.NewDriver(t, "Sqlite").(*database.Sqlite)
	database.SetSqliteVersion(old, "3.43.0")
	cases := []struct {
		driver database.Driver
		want   string
	}{
		{old, "GROUP_CONCAT(name, :param0 ORDER BY sort_order DESC)"},
		{dbtest.NewDriver(t, "Sqlite"), "STRING_AGG(name, :param0 ORDER BY sort_order DESC)"},
		{dbtest.NewDriver(t, "Mysql"), "GROUP_CONCAT(name ORDER BY sort_order DESC SEPARATOR ',')"},
		{dbtest.NewDriver(t, "Postgres"), "STRING_AGG(name, :param0 ORDER BY sort_order DESC)"},
	}
	for _, c := range cases {
		if got, _ := dbtest.SQLOf(t, database.Translate(c.driver, agg)); got != c.want {
			t.Errorf("%s: %q, want %q", c.driver.Name(), got, c.want)
		}
	}
	if got, _ := dbtest.SQLOf(t, agg); got != "STRING_AGG(name, :param0 ORDER BY sort_order DESC)" {
		t.Errorf("original changed: %q", got)
	}
	nested := database.NewFunctionExpression("UPPER", []any{agg}, nil, "")
	if got, _ := dbtest.SQLOf(t, database.Translate(dbtest.NewDriver(t, "Mysql"), nested)); got != "UPPER(GROUP_CONCAT(name ORDER BY sort_order DESC SEPARATOR ','))" {
		t.Errorf("nested: %q", got)
	}
}

// The translated aggregation, its bound separator and a FILTER clause run on
// each server. MySQL and MariaDB have no FILTER clause (CakePHP leaves it to
// the application to know), so it is run where the database has it.
func TestStringAggOnDatabases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.Open(t, dsn)
		if _, err := c.Execute(ctx, "CREATE TABLE agg_names (name VARCHAR(10), sort_order INTEGER)"); err != nil {
			t.Fatal(err)
		}
		for i, name := range []string{"b", "a", "c"} {
			if _, err := c.Execute(ctx, "INSERT INTO agg_names (name, sort_order) VALUES (?, ?)", name, i); err != nil {
				t.Fatal(err)
			}
		}
		agg := database.NewStringAggExpression([]any{database.Literal("name"), "'|"}, nil, map[string]any{"sort_order": "DESC"})
		if got := dbtest.Scalar(t, c, database.Translate(c.Driver(), agg), "agg_names"); got != "c'|a'|b" {
			t.Fatalf("%s: string agg %q", kind, got)
		}
		if kind == "mysql" {
			return
		}
		count := database.NewAggregateExpression("COUNT", []any{database.Literal("*")}, nil, "integer").
			Filter(map[string]any{"sort_order >": 0}, nil)
		if got := dbtest.Scalar(t, c, database.Translate(c.Driver(), count), "agg_names"); got != "2" {
			t.Fatalf("%s: filtered count %q", kind, got)
		}
	})
}

// MySQL and MariaDB have no IS [NOT] DISTINCT FROM; the driver writes the
// null-safe <=> instead, so a null-safe comparison runs on every server.
func TestDistinctComparisonTranslation(t *testing.T) {
	same := database.NewDistinctComparisonExpression(database.NewIdentifierExpression("a"), nil, "", "IS NOT DISTINCT FROM")
	differ := database.NewDistinctComparisonExpression(database.NewIdentifierExpression("a"), nil, "", "is distinct from")
	mysql := dbtest.NewDriver(t, "Mysql")
	if got, _ := dbtest.SQLOf(t, database.Translate(mysql, same)); got != "a <=> :c0" {
		t.Fatalf("IS NOT DISTINCT FROM: %q", got)
	}
	if got, _ := dbtest.SQLOf(t, database.Translate(mysql, differ)); got != "NOT (a <=> :c0)" {
		t.Fatalf("IS DISTINCT FROM: %q", got)
	}
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.Open(t, dsn)
		if _, err := c.Execute(ctx, "CREATE TABLE dist_vals (a INTEGER)"); err != nil {
			t.Fatal(err)
		}
		for _, v := range []any{1, nil, nil} {
			if _, err := c.Execute(ctx, "INSERT INTO dist_vals (a) VALUES (?)", v); err != nil {
				t.Fatal(err)
			}
		}
		count := database.NewFunctionExpression("COUNT", []any{database.Literal("*")}, nil, "integer")
		for e, want := range map[database.Expression]string{same: "2", differ: "1"} {
			var b database.ValueBinder
			where, err := database.Translate(c.Driver(), e).SQL(&b)
			if err != nil {
				t.Fatal(err)
			}
			sel, err := count.SQL(&b)
			if err != nil {
				t.Fatal(err)
			}
			if got := dbtest.QueryOne(t, c, &b, "SELECT "+sel+" FROM dist_vals WHERE "+where); got != want {
				t.Fatalf("%s: %s matched %s rows, want %s", kind, where, got, want)
			}
		}
	})
}
