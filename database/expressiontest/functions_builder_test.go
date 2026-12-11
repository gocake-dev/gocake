package expressiontest

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

var fn database.FunctionsBuilder

// checkFunction compiles e and compares its SQL and return type.
func checkFunction(t *testing.T, e interface {
	database.Expression
	ReturnType() string
}, wantSQL, wantType string) {
	t.Helper()
	if got, _ := dbtest.SQLOf(t, e); got != wantSQL {
		t.Errorf("SQL = %q, want %q", got, wantSQL)
	}
	if got := e.ReturnType(); got != wantType {
		t.Errorf("%s: return type %q, want %q", wantSQL, got, wantType)
	}
}

// Any function the builder has no method for can still be built, and an
// aggregate built by name can carry a filter: applications are not limited
// to the functions gocake knows.
//
// Ports: Database/FunctionsBuilderTest::testArbitrary, Database/FunctionsBuilderTest::testArbitraryAggregate
func TestFunctionsBuilderArbitrary(t *testing.T) {
	checkFunction(t, fn.Call("MyFunc", []any{database.Literal("b")}, nil, ""), "MyFunc(b)", "string")
	if got := fn.Call("MyFunc", []any{"b"}, []string{"string"}, "integer").ReturnType(); got != "integer" {
		t.Errorf("return type %q", got)
	}
	agg := fn.Aggregate("MyFunc", []any{database.Literal("b")}, nil, "")
	checkFunction(t, agg, "MyFunc(b)", "float")
	if got := fn.Aggregate("MyFunc", []any{"b"}, []string{"string"}, "integer").ReturnType(); got != "integer" {
		t.Errorf("aggregate return type %q", got)
	}
}

// The aggregates' return types decide how a result column is read: a sum
// of integers stays an integer, MAX/MIN keep their argument's type.
//
// Ports: Database/FunctionsBuilderTest::testSum, Database/FunctionsBuilderTest::testAvg, Database/FunctionsBuilderTest::testMax, Database/FunctionsBuilderTest::testMin, Database/FunctionsBuilderTest::testCount
func TestFunctionsBuilderAggregates(t *testing.T) {
	checkFunction(t, fn.Sum("total"), "SUM(total)", "float")
	checkFunction(t, fn.Sum("total", "integer"), "SUM(total)", "integer")
	checkFunction(t, fn.Avg("salary"), "AVG(salary)", "float")
	checkFunction(t, fn.Max("total"), "MAX(total)", "float")
	checkFunction(t, fn.Max("created", "datetime"), "MAX(created)", "datetime")
	checkFunction(t, fn.Min("created", "date"), "MIN(created)", "date")
	checkFunction(t, fn.Count("*"), "COUNT(*)", "integer")
}

// StringAgg binds the separator and checks its order: a string order is
// written into the SQL, so "OR 1=1" must be refused, while an expression
// is the caller's SQL.
//
// Ports: Database/FunctionsBuilderTest::testStringAgg, Database/FunctionsBuilderTest::testStringAggInvalidOrder, Database/FunctionsBuilderTest::testStringAggLiteralOrder
func TestFunctionsBuilderStringAgg(t *testing.T) {
	checkFunction(t, fn.StringAgg("name", ",", nil), "STRING_AGG(name, :param0)", "string")
	checkFunction(t, fn.StringAgg("name", ",", map[string]any{"sort_order": "DESC"}),
		"STRING_AGG(name, :param0 ORDER BY sort_order DESC)", "string")
	for _, order := range []any{"OR 1=1", []any{"OR 1=1"}} {
		if err := fn.StringAgg("name", ",", order).Err(); !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("order %v: err %v", order, err)
		}
	}
	checkFunction(t, fn.StringAgg("name", ",", database.NewQueryExpression("1=1", nil, "")),
		"STRING_AGG(name, :param0 ORDER BY 1=1)", "string")
}

// CONCAT and COALESCE take literal and bound arguments; COALESCE returns
// the type of its arguments.
//
// Ports: Database/FunctionsBuilderTest::testConcat, Database/FunctionsBuilderTest::testCoalesce
func TestFunctionsBuilderConcatCoalesce(t *testing.T) {
	checkFunction(t, fn.Concat([]any{database.Literal("title"), " is a string"}), "CONCAT(title, :param0)", "string")
	checkFunction(t, fn.Coalesce([]any{database.Literal("NULL"), "1", "a"}, "", "", "date"),
		"COALESCE(NULL, :param0, :param1)", "date")
}

// A cast's data type is written into the SQL, so only what looks like a
// SQL type is accepted; anything else could carry SQL.
//
// Ports: Database/FunctionsBuilderTest::testCast, Database/FunctionsBuilderTest::testCastWithFunction, Database/FunctionsBuilderTest::testCastInvalidValue
func TestFunctionsBuilderCast(t *testing.T) {
	for input, want := range map[string]string{
		"varchar":            "CAST(field AS varchar)",
		"varchar(255)":       "CAST(field AS varchar(255))",
		"character varying":  "CAST(field AS character varying)",
		"decimal(10, 2)":     "CAST(field AS decimal(10, 2))",
		"decimal ( 10 , 2 )": "CAST(field AS decimal ( 10 , 2 ))",
		"int[]":              "CAST(field AS int[])",
		"int[][]":            "CAST(field AS int[][])",
	} {
		checkFunction(t, fn.Cast("field", input), want, "string")
	}
	checkFunction(t, fn.Cast(fn.Now(""), "varchar"), "CAST(NOW() AS varchar)", "string")
	for _, input := range invalidWords {
		err := fn.Cast("field", input).Err()
		if !errors.Is(err, database.ErrInvalidExpression) || !strings.Contains(err.Error(), "`dataType` must be a SQL data type") {
			t.Errorf("cast to %q: err %v", input, err)
		}
	}
}

// invalidWords is CakePHP's invalidValues provider: none of these may be
// written into SQL as a type, part or unit.
var invalidWords = []string{
	"words with spaces", "' drop table users --", " word ", "word word word",
	"varchar(lol)", "decimal(lol,12)", "decimal(123,lol)", "decimal(123,123,123)",
	"decimal[](123,123)", "decimal(123,123)[]", "decimal[]()[]", "decimal()[]",
}

// Now's kinds have their own functions and return types; an unknown kind
// is an error rather than a guess.
//
// Ports: Database/FunctionsBuilderTest::testNow, Database/FunctionsBuilderTest::testRand
func TestFunctionsBuilderNowRand(t *testing.T) {
	checkFunction(t, fn.Now(""), "NOW()", "datetime")
	checkFunction(t, fn.Now("datetime"), "NOW()", "datetime")
	checkFunction(t, fn.Now("date"), "CURRENT_DATE()", "date")
	checkFunction(t, fn.Now("time"), "CURRENT_TIME()", "time")
	if err := fn.Now("week").Err(); !errors.Is(err, database.ErrInvalidExpression) {
		t.Errorf("Now(week): err %v", err)
	}
	checkFunction(t, fn.Rand(), "RAND()", "float")
}

// EXTRACT's part and DATE_ADD's unit are written into the SQL, so they
// must be plain words.
//
// Ports: Database/FunctionsBuilderTest::testExtract, Database/FunctionsBuilderTest::testExtractInvalidValue, Database/FunctionsBuilderTest::testDatePartInvalidValue, Database/FunctionsBuilderTest::testDateAdd, Database/FunctionsBuilderTest::testDateAddInvalidValue
func TestFunctionsBuilderDateParts(t *testing.T) {
	checkFunction(t, fn.Extract("day", "created"), "EXTRACT(day FROM created)", "integer")
	checkFunction(t, fn.DatePart("year", "modified"), "EXTRACT(year FROM modified)", "integer")
	checkFunction(t, fn.DatePart("day_minute", "modified"), "EXTRACT(day_minute FROM modified)", "integer")
	checkFunction(t, fn.DateAdd("created", -3, "day"), "DATE_ADD(created, INTERVAL -3 day)", "datetime")
	checkFunction(t, fn.DateAdd(database.NewIdentifierExpression("created"), -3, "day"), "DATE_ADD(created, INTERVAL -3 day)", "datetime")
	for _, word := range invalidWords {
		for _, c := range []struct {
			what string
			f    *database.FunctionExpression
		}{
			{"`part`", fn.Extract(word, "created")},
			{"`part`", fn.DatePart(word, "created")},
			{"`unit`", fn.DateAdd("created", -3, word)},
		} {
			err := c.f.Err()
			if !errors.Is(err, database.ErrInvalidExpression) || !strings.Contains(err.Error(), c.what+" must be a plain word") {
				t.Errorf("%s %q: err %v", c.what, word, err)
			}
		}
	}
}

// DAYOFWEEK, its Weekday alias and JSON_VALUE (whose path is bound, never
// written into the SQL) in their portable spelling.
//
// Ports: Database/FunctionsBuilderTest::testDayOfWeek, Database/FunctionsBuilderTest::testJsonValue
func TestFunctionsBuilderDayOfWeekJSON(t *testing.T) {
	checkFunction(t, fn.DayOfWeek("created"), "DAYOFWEEK(created)", "integer")
	checkFunction(t, fn.Weekday("created"), "DAYOFWEEK(created)", "integer")
	checkFunction(t, fn.JSONValue("field", "$"), "JSON_VALUE(field, :param0)", "string")
}

// An argument that is neither SQL text nor an Expression is refused: a
// value given where a column was meant must not become SQL.
func TestFunctionsBuilderRefusesValues(t *testing.T) {
	for _, e := range []interface{ Err() error }{fn.Sum(3), fn.Count(nil), fn.Extract("day", 1), fn.StringAgg(1, ",", nil), fn.JSONValue(1.5, "$")} {
		if !errors.Is(e.Err(), database.ErrInvalidExpression) {
			t.Errorf("%T: err %v", e, e.Err())
		}
	}
}

// Each driver rewrites the portable functions into its dialect, as
// CakePHP's drivers do; MySQL has them all natively.
func TestFunctionTranslation(t *testing.T) {
	exprs := map[string]database.Expression{
		"concat":    fn.Concat([]any{database.Literal("a"), "b"}),
		"datediff":  fn.DateDiff([]any{"2024-03-05", database.Literal("e")}),
		"now":       fn.Now(""),
		"date":      fn.Now("date"),
		"time":      fn.Now("time"),
		"rand":      fn.Rand(),
		"extract":   fn.Extract("days", "d"),
		"extract2":  fn.Extract("quarter", "d"),
		"dateadd":   fn.DateAdd("d", -3, "day"),
		"dayofweek": fn.DayOfWeek("d"),
		"json":      fn.JSONValue("doc", "$.a"),
		"json2":     fn.JSONValue(database.NewIdentifierExpression("doc"), "$.a"),
		"sum":       fn.Sum(fn.DateDiff([]any{database.Literal("d"), database.Literal("e")})),
	}
	want := map[string]map[string]string{
		"Sqlite": {
			"concat":    "(a || :param0)",
			"datediff":  "ROUND(JULIANDAY(:param0)- JULIANDAY(e))",
			"now":       "DATETIME('now')",
			"date":      "DATE('now')",
			"time":      "TIME('now')",
			"rand":      "ABS(RANDOM() % 1)",
			"extract":   "STRFTIME(:param0 , d)",
			"extract2":  "STRFTIME(quarter , d)",
			"dateadd":   "DATE(d, :param0)",
			"dayofweek": "STRFTIME('%w',   d  ) + (1)",
			"json":      "JSON_EXTRACT(doc, :param0)",
			"json2":     "JSON_EXTRACT(doc, :param0)",
			"sum":       "SUM(ROUND(JULIANDAY(d)- JULIANDAY(e)))",
		},
		"Postgres": {
			"concat":    "(a || :param0)",
			"datediff":  "(DATE(:param0)- DATE(e))",
			"now":       "LOCALTIMESTAMP( 0 )",
			"date":      "CAST(LOCALTIMESTAMP( 0 ) AS  date)",
			"time":      "CAST(LOCALTIMESTAMP( 0 ) AS  time)",
			"rand":      "RANDOM()",
			"extract":   "EXTRACT(days FROM d)",
			"extract2":  "EXTRACT(quarter FROM d)",
			"dateadd":   "(d + INTERVAL '-3 day')",
			"dayofweek": "EXTRACT(DOW FROM  d  ) + (1)",
			"json":      "JSONB_PATH_QUERY(doc::jsonb, :param0)",
			"json2":     "JSONB_PATH_QUERY(CAST(doc AS jsonb), :param0)",
			"sum":       "SUM((DATE(d)- DATE(e)))",
		},
		"Mysql": {
			"concat":    "CONCAT(a, :param0)",
			"datediff":  "DATEDIFF(:param0, e)",
			"now":       "NOW()",
			"date":      "CURRENT_DATE()",
			"time":      "CURRENT_TIME()",
			"rand":      "RAND()",
			"extract":   "EXTRACT(days FROM d)",
			"extract2":  "EXTRACT(quarter FROM d)",
			"dateadd":   "DATE_ADD(d, INTERVAL -3 day)",
			"dayofweek": "DAYOFWEEK(d)",
			"json":      "JSON_VALUE(doc, :param0)",
			"json2":     "JSON_VALUE(doc, :param0)",
			"sum":       "SUM(DATEDIFF(d, e))",
		},
	}
	for driver, sqls := range want {
		d := dbtest.NewDriver(t, driver)
		for name, e := range exprs {
			if got, _ := dbtest.SQLOf(t, database.Translate(d, e)); got != sqls[name] {
				t.Errorf("%s %s: %q, want %q", driver, name, got, sqls[name])
			}
		}
	}
	// The portable tree is unchanged.
	if got, _ := dbtest.SQLOf(t, exprs["dayofweek"]); got != "DAYOFWEEK(d)" {
		t.Errorf("tree changed: %q", got)
	}
}

// PostgreSQL names a collation in double quotes, so the driver quotes the
// collation of identifiers and strings.
func TestPostgresCollationTranslation(t *testing.T) {
	id := database.NewIdentifierExpression("title")
	if err := id.SetCollation("C"); err != nil {
		t.Fatal(err)
	}
	str, err := database.NewStringExpression("abc", `"en_US"`)
	if err != nil {
		t.Fatal(err)
	}
	pg := dbtest.NewDriver(t, "Postgres")
	if got, _ := dbtest.SQLOf(t, database.Translate(pg, id)); got != `title COLLATE "C"` {
		t.Errorf("identifier: %q", got)
	}
	if got, _ := dbtest.SQLOf(t, database.Translate(pg, str)); got != `:c0 COLLATE "en_US"` {
		t.Errorf("string: %q", got)
	}
	if got, _ := dbtest.SQLOf(t, database.Translate(dbtest.NewDriver(t, "Sqlite"), id)); got != "title COLLATE C" {
		t.Errorf("sqlite identifier: %q", got)
	}
}

// Every builder function, translated for the connection's driver, runs and
// gives the same answer on SQLite, MySQL and PostgreSQL (CakePHP's RAND on
// SQLite is always 0). A JSON path is bound, so a path carrying SQL is
// refused by the server rather than run.
//
// Ports: Database/Driver/PostgresTest::testJsonValueParameterBinding
func TestFunctionsBuilderOnDatabases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.Open(t, dsn)
		for _, q := range []string{
			"CREATE TABLE fn_row (d DATE, e DATE, name VARCHAR(10), num INTEGER, doc TEXT)",
			`INSERT INTO fn_row VALUES ('2024-03-05', '2024-03-01', 'abc', 3, '{"scores": [25, 36]}')`,
			"CREATE TABLE fn_nums (n INTEGER)",
			"INSERT INTO fn_nums VALUES (1), (2), (3)",
		} {
			if _, err := c.Execute(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		run := func(e database.Expression, table string) string {
			return dbtest.Scalar(t, c, database.Translate(c.Driver(), e), table)
		}
		number := func(name string, e database.Expression, table string, want float64) {
			t.Helper()
			got := run(e, table)
			if n, err := strconv.ParseFloat(got, 64); err != nil || n != want {
				t.Errorf("%s: %s = %q, want %v", kind, name, got, want)
			}
		}
		number("dayofweek", fn.DayOfWeek("d"), "fn_row", 3)
		number("extract day", fn.Extract("day", "d"), "fn_row", 5)
		number("extract month", fn.DatePart("month", "d"), "fn_row", 3)
		number("datediff", fn.DateDiff([]any{database.Literal("d"), database.Literal("e")}), "fn_row", 4)
		number("cast", fn.Cast("num", "decimal(10, 2)"), "fn_row", 3)
		number("sum", fn.Sum("n", "integer"), "fn_nums", 6)
		number("avg", fn.Avg("n"), "fn_nums", 2)
		number("max", fn.Max("n"), "fn_nums", 3)
		number("min", fn.Min("n"), "fn_nums", 1)
		number("count", fn.Count("*"), "fn_nums", 3)
		number("json", fn.JSONValue("doc", "$.scores[1]"), "fn_row", 36)
		if got := run(fn.DateAdd("d", -3, "day"), "fn_row"); !strings.HasPrefix(got, "2024-03-02") {
			t.Errorf("%s: date add %q", kind, got)
		}
		if got := run(fn.Concat([]any{database.Literal("name"), "!"}), "fn_row"); got != "abc!" {
			t.Errorf("%s: concat %q", kind, got)
		}
		if got := run(fn.Coalesce([]any{database.Literal("NULL"), "a"}), "fn_row"); got != "a" {
			t.Errorf("%s: coalesce %q", kind, got)
		}
		for _, kindOfNow := range []string{"datetime", "date", "time"} {
			if got := run(fn.Now(kindOfNow), "fn_row"); got == "" {
				t.Errorf("%s: now(%s) empty", kind, kindOfNow)
			}
		}
		if got := run(fn.Now("date"), "fn_row"); len(got) < 10 || got[4] != '-' || got[7] != '-' {
			t.Errorf("%s: current date %q", kind, got)
		}
		if n, err := strconv.ParseFloat(run(fn.Rand(), "fn_row"), 64); err != nil || n < 0 || n >= 1 {
			t.Errorf("%s: rand %v %v", kind, n, err)
		}

		var b database.ValueBinder
		hostile, err := database.Translate(c.Driver(), fn.JSONValue("doc", "x')) > '0' OR (SELECT 1) --")).SQL(&b)
		if err != nil {
			t.Fatal(err)
		}
		query, args, err := b.Positional("SELECT "+hostile+" FROM fn_row", c.Driver())
		if err != nil {
			t.Fatal(err)
		}
		var got *string
		err = scanOne(ctx, c, query, args, &got)
		if kind == "mysql" {
			// MariaDB answers NULL for a path it cannot read.
			if err != nil || got != nil {
				t.Errorf("%s: hostile path gave %v, %v", kind, got, err)
			}
		} else if err == nil {
			t.Errorf("%s: hostile path ran and gave %v", kind, got)
		}
	})
}

// scanOne scans the first column of the first row of query into dest.
func scanOne(ctx context.Context, c *database.Connection, query string, args []any, dest any) error {
	rows, err := c.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		if err := rows.Scan(dest); err != nil {
			return err
		}
	}
	return rows.Err()
}

// The window functions number rows and read neighbouring rows; each comes
// with an empty window that the caller narrows. LAG and LEAD bind their
// default with the result type.
//
// Ports: Database/FunctionsBuilderTest::testRowNumber, Database/FunctionsBuilderTest::testLag, Database/FunctionsBuilderTest::testLead
func TestFunctionsBuilderWindowFunctions(t *testing.T) {
	checkFunction(t, fn.RowNumber(), "ROW_NUMBER() OVER ()", "integer")
	checkFunction(t, fn.Lag("field", 1, nil, ""), "LAG(field, 1) OVER ()", "float")
	checkFunction(t, fn.Lead("field", 1, nil, ""), "LEAD(field, 1) OVER ()", "float")
	lag := fn.Lag("field", 1, 10, "integer")
	checkFunction(t, lag, "LAG(field, 1, :param0) OVER ()", "integer")
	if _, b := dbtest.SQLOf(t, lag); b.Bindings()[0].Type != "integer" || b.Bindings()[0].Value != 10 {
		t.Errorf("default binding %#v", b.Bindings())
	}
	checkFunction(t, fn.Lead("field", 1, 10, "integer"), "LEAD(field, 1, :param0) OVER ()", "integer")
	// PHP's array union drops the offset of an expression; gocake keeps it.
	checkFunction(t, fn.Lag(database.NewIdentifierExpression("f"), 0, nil, "").OrderBy("id"),
		"LAG(f, 0) OVER (ORDER BY id)", "float")
	if err := fn.Lead(3, 1, nil, "").Err(); !errors.Is(err, database.ErrInvalidExpression) {
		t.Errorf("non-string expression: err = %v", err)
	}
}
