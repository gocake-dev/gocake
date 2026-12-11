package querytest

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// sqlExpr is the query expression of SQL text, CakePHP's $query->expr($sql).
func sqlExpr(s string) *database.QueryExpression { return database.NewQueryExpression(s, nil, "") }

// matchQuoted checks q's SQL against pattern, where <name> matches a name
// quoted for any of the three drivers.
func matchQuoted(t *testing.T, q *database.SelectQuery, pattern string) string {
	t.Helper()
	sql, err := q.SQL(&database.ValueBinder{})
	re := strings.NewReplacer("<", "[`\"]", ">", "[`\"]").Replace(pattern)
	if err != nil || !regexp.MustCompile(re).MatchString(sql) {
		t.Errorf("SQL = %q, %v; want it to match %s", sql, err, pattern)
	}
	return sql
}

// Ports: Database/Query/SelectQueryTest::testSelectClosure, Database/Query/SelectQueryTest::testSQLFunctions
// A SelectFieldsFunc is given the query itself, so fields can be built
// with its function builder; and the builder's functions (CONCAT,
// DATEDIFF, NOW, EXTRACT, DAYOFWEEK, DATE_ADD) are translated so that each
// database computes the same values.
func TestSelectFieldsFuncAndSQLFunctions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)

		q := c.SelectQuery()
		q.Select(func(got *database.SelectQuery) []any {
			if got != q {
				t.Error("the func was not given the query")
			}
			return []any{sqlExpr("1 + 2"), sqlExpr("1 + 5")}
		})
		var a, b int
		if err := scanFirstRow(q, &a, &b); err != nil || a != 3 || b != 6 {
			t.Errorf("1 + 2, 1 + 5 = %d, %d, %v", a, b, err)
		}

		q = c.SelectQuery().Select(func(q *database.SelectQuery) []any {
			q.SelectAs("total", q.Func().Count("*"))
			return nil
		}).From("comments")
		dbtest.WantRows(t, "count", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"total": int64(6)}})

		q = c.SelectQuery()
		q.SelectAs("c", q.Func().Concat([]any{database.Literal("comment"), " is appended"})).
			From("comments").OrderBy(map[string]any{"c": "ASC"}).Limit(1)
		dbtest.WantRows(t, "concat", dbtest.FetchAll(t, q), []map[string]any{{"c": "First Comment for First Article is appended"}})

		q = c.SelectQuery()
		q.SelectAs("d", q.Func().DateDiff([]any{"2012-01-05", "2012-01-02"}))
		var days int
		if err := scanFirstRow(q, &days); err != nil || (days != 3 && days != -3) {
			t.Errorf("DATEDIFF = %d, %v; want 3 days either way", days, err)
		}

		q = c.SelectQuery()
		q.SelectAs("d", q.Func().Now("date"))
		date := text(t, scalarOf(t, q))
		utc, local := time.Now().UTC().Format(time.DateOnly), time.Now().Format(time.DateOnly)
		if date[:10] != utc && date[:10] != local {
			t.Errorf("CURRENT_DATE = %q, want today", date)
		}
		for _, kindOf := range []string{"time", ""} {
			q = c.SelectQuery()
			q.SelectAs("d", q.Func().Now(kindOf))
			if !nearNow(text(t, scalarOf(t, q))) {
				t.Errorf("Now(%q) is not within 10 seconds of now", kindOf)
			}
		}

		q = c.SelectQuery()
		fn := q.Func()
		for _, f := range []struct {
			alias string
			expr  database.Expression
		}{
			{"d", fn.DatePart("day", "created")}, {"m", fn.DatePart("month", "created")}, {"y", fn.DatePart("year", "created")},
			{"de", fn.Extract("day", "created")}, {"me", fn.Extract("month", "created")}, {"ye", fn.Extract("year", "created")},
			{"wd", fn.Weekday("created")}, {"dow", fn.DayOfWeek("created")},
			{"addDays", fn.DateAdd("created", 2, "day")}, {"substractYears", fn.DateAdd("created", -2, "year")},
		} {
			q.SelectAs(f.alias, f.expr)
		}
		rows := dbtest.FetchAll(t, q.From("comments").Where(map[string]any{"created": "2007-03-18 10:45:23"}))
		if len(rows) != 1 {
			t.Fatalf("rows = %v", rows)
		}
		got := map[string]string{}
		for k, v := range rows[0] {
			got[k] = text(t, v)
		}
		got["addDays"], got["substractYears"] = got["addDays"][:10], got["substractYears"][:10]
		want := map[string]string{"d": "18", "m": "3", "y": "2007", "de": "18", "me": "3", "ye": "2007",
			"wd": "1", "dow": "1", "addDays": "2007-03-20", "substractYears": "2005-03-18"}
		if kind == "sqlite" {
			// SQLite's strftime keeps the leading zero, as in CakePHP's test.
			want["m"], want["me"] = "03", "03"
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s = %q, want %q", k, got[k], v)
			}
		}
	})
}

// scanFirstRow runs q and stores its first row's values in dest.
func scanFirstRow(q *database.SelectQuery, dest ...any) error {
	stmt, err := q.Execute(context.Background())
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	row, err := stmt.FetchNum()
	if err != nil {
		return err
	}
	if row == nil {
		return errors.New("no rows")
	}
	if err := dbtest.ScanValues(row, dest...); err != nil {
		return err
	}
	return stmt.Close()
}

// scalarOf runs q and returns the first column of its first row as the
// driver gives it.
func scalarOf(t *testing.T, q *database.SelectQuery) any {
	t.Helper()
	var v any
	if err := scanFirstRow(q, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// text writes a value a driver returned as text: times as
// "2006-01-02 15:04:05", numbers without trailing zeros.
func text(t *testing.T, v any) string {
	t.Helper()
	switch v := v.(type) {
	case time.Time:
		return v.Format(time.DateTime)
	case []byte:
		return string(v)
	case string:
		return v
	case int64, float64:
		return fmt.Sprint(v)
	}
	t.Fatalf("unexpected value %T %v", v, v)
	return ""
}

// nearNow reports whether s, a time of day or a date and time as a
// database writes it, is within 10 seconds of now in UTC or local time
// (SQLite's clock is UTC; the servers use their own zone).
func nearNow(s string) bool {
	if len(s) >= 19 && s[4] == '-' {
		s = s[11:19]
	} else if len(s) >= 8 {
		s = s[:8]
	}
	clock, err := time.Parse(time.TimeOnly, s)
	if err != nil {
		return false
	}
	at := clock.Hour()*3600 + clock.Minute()*60 + clock.Second()
	for _, now := range []time.Time{time.Now().UTC(), time.Now()} {
		d := at - (now.Hour()*3600 + now.Minute()*60 + now.Second())
		if d < 0 {
			d = -d
		}
		if d <= 10 || d >= 86400-10 {
			return true
		}
	}
	return false
}

// Ports: Database/Query/SelectQueryTest::testSelectWithJoinsConditions, Database/Query/SelectQueryTest::testSelectJoinWithCallback, Database/Query/SelectQueryTest::testSelectJoinWithCallback2
// Join conditions may be an expression, a list holding one, a typed map,
// or a SelectQueryFunc that is given a new expression and the query and
// returns the conditions; typed values in it are converted.
func TestSelectJoinConditionForms(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		want := []map[string]any{{"title": "First Article", "name": "mariano"}, {"title": "Second Article", "name": "larry"}}

		q := c.SelectQuery()
		q.Select("title", "name").From("articles").
			Join(database.JoinInner, "authors", "a", []any{sqlExpr("").EqualFields("author_id ", "a.id")}).
			OrderBy(map[string]any{"title": "asc"})
		dbtest.WantRows(t, "list of an expression", dbtest.FetchAll(t, q)[:2], want)

		q = c.SelectQuery().Select("title", "name").From("articles").
			Join(database.JoinInner, "authors", "a", sqlExpr("").EqualFields("author_id", "a.id")).
			OrderBy(map[string]any{"title": "asc"})
		dbtest.WantRows(t, "expression", dbtest.FetchAll(t, q)[:2], want)

		at := time.Date(2007, 3, 18, 10, 45, 23, 0, time.UTC)
		types := map[string]string{"created": "datetime"}
		q = c.SelectQuery().Select("title").SelectAs("comment", "c.comment").From("articles").
			Join(database.JoinInner, "comments", "c", map[string]any{"created": at}, types).OrderByAsc("articles.id")
		dbtest.WantRows(t, "typed", dbtest.FetchAll(t, q)[:1], []map[string]any{{"title": "First Article", "comment": "First Comment for First Article"}})

		q = c.SelectQuery()
		q.Select("title").SelectAs("name", "c.comment").From("articles").
			Join(database.JoinInner, "comments", "c", func(exp *database.QueryExpression, got *database.SelectQuery) any {
				if got != q {
					t.Error("the join func was not given the query")
				}
				return exp.Add(map[string]any{"created <": at}, types)
			})
		if rows := dbtest.FetchAll(t, q); len(rows) != 0 {
			t.Errorf("callback join rows = %v, want none", rows)
		}

		q = c.SelectQuery()
		q.Select("name").SelectAs("commentary", "comments.comment").From("authors").
			Join(database.JoinInner, "comments", "", func(exp *database.QueryExpression, got *database.SelectQuery) any {
				if got != q {
					t.Error("the join func was not given the query")
				}
				return exp.Add(map[string]any{"created": at.Add(2 * time.Minute)}, types)
			}).OrderByAsc("authors.id")
		dbtest.WantRows(t, "callback join", dbtest.FetchAll(t, q)[:1], []map[string]any{{"name": "mariano", "commentary": "Second Comment for First Article"}})
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectOrderBy, Database/Query/SelectQueryTest::testSelectOrderByString, Database/Query/SelectQueryTest::testSelectOrderByAssociativeArrayContainingExtraExpressions
// ORDER BY grows with each call and Reset(ClauseOrder) starts it again;
// an expression with a bound placeholder orders too, SQL text is written
// as it is, and a map direction that carries more SQL is refused, so a
// map cannot smuggle SQL into the clause.
func TestSelectOrderByForms(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		ctx := context.Background()
		first3 := func(q *database.SelectQuery) []int { return ids(t, ctx, q)[:3] }
		check := func(what string, got []int, want ...int) {
			t.Helper()
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("%s: ids = %v, want %v", what, got, want)
			}
		}

		q := c.SelectQuery().Select("id").From("comments").OrderBy(map[string]any{"id": "desc"})
		check("id desc", first3(q), 6, 5, 4)
		check("then id asc", first3(q.OrderBy(map[string]any{"id": "asc"})), 1, 2, 3)
		check("then comment", first3(q.OrderBy(map[string]any{"comment": "asc"})), 1, 2, 3)
		check("comment only", first3(q.Reset(database.ClauseOrder).OrderBy(map[string]any{"comment": "asc"})), 1, 5, 4)
		check("user_id, created desc", first3(q.Reset(database.ClauseOrder).
			OrderBy([]any{map[string]any{"user_id": "asc"}, map[string]any{"created": "desc"}})), 5, 4, 3)

		expression := sqlExpr("(id + :offset) % 2")
		q.Reset(database.ClauseOrder).OrderBy([]any{expression, map[string]any{"id": "desc"}}).Bind(":offset", 1)
		check("expression, id desc", first3(q), 5, 3, 1)
		q.Reset(database.ClauseOrder).OrderBy(expression).OrderBy(map[string]any{"id": "asc"}).Bind(":offset", 1)
		check("expression, id asc", first3(q), 1, 3, 5)

		check("string", ids(t, ctx, c.SelectQuery().Select("id").From("articles").OrderBy("id asc")), 1, 2, 3)

		_, err := c.SelectQuery().Select("id").From("articles").OrderBy(map[string]any{"id": "desc -- Comment"}).SQL(nil)
		if !errors.Is(err, database.ErrInvalidExpression) || !strings.Contains(err.Error(), "not allowed to avoid SQL injection") {
			t.Errorf("extra SQL in a map direction: err = %v", err)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectOrderByClosure, Database/Query/SelectQueryTest::testSelectOrderByAsc, Database/Query/SelectQueryTest::testSelectOrderByDesc
// OrderBy, OrderByAsc and OrderByDesc take a SelectQueryFunc that is given
// a new expression and the query and returns what to order by, so an
// ORDER BY can be a CASE built with the query's own helpers.
func TestSelectOrderByFuncs(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		ctx := context.Background()

		q := c.SelectQuery()
		q.Select("*").From("articles").OrderBy(func(exp *database.QueryExpression, got *database.SelectQuery) any {
			if exp == nil || got != q {
				t.Error("the order func was not given a new expression and the query")
			}
			return map[string]any{"id": "ASC"}
		})
		matchQuoted(t, q, `^SELECT \* FROM <articles> ORDER BY <id> ASC$`)
		matchQuoted(t, c.SelectQuery().Select("*").From("articles").OrderBy(func(exp *database.QueryExpression, _ *database.SelectQuery) any {
			return []any{exp.Add("id % 2 = 0", nil), map[string]any{"title": "ASC"}}
		}), `^SELECT \* FROM <articles> ORDER BY id % 2 = 0, <title> ASC$`)
		matchQuoted(t, c.SelectQuery().Select("*").From("articles").OrderBy(func(exp *database.QueryExpression, _ *database.SelectQuery) any {
			return exp.Add("a + b", nil)
		}), `^SELECT \* FROM <articles> ORDER BY a \+ b$`)
		matchQuoted(t, c.SelectQuery().Select("*").From("articles").OrderBy(func(_ *database.QueryExpression, q *database.SelectQuery) any {
			return q.Func().Sum("a")
		}), `^SELECT \* FROM <articles> ORDER BY SUM\(a\)$`)

		for _, dir := range []struct {
			name  string
			by    func(*database.SelectQuery, any) *database.SelectQuery
			plain []int
			cased []int
		}{
			{"ASC", (*database.SelectQuery).OrderByAsc, []int{1, 2, 3}, []int{1, 3, 2}},
			{"DESC", (*database.SelectQuery).OrderByDesc, []int{3, 2, 1}, []int{2, 3, 1}},
		} {
			q := dir.by(c.SelectQuery().Select("id").From("articles"), "id")
			matchQuoted(t, q, `^SELECT <id> FROM <articles> ORDER BY <id> `+dir.name+`$`)
			if got := ids(t, ctx, q); fmt.Sprint(got) != fmt.Sprint(dir.plain) {
				t.Errorf("%s by id = %v, want %v", dir.name, got, dir.plain)
			}
			q = c.SelectQuery().Select("id").From("articles")
			q = dir.by(q, q.Func().Concat([]any{database.NewIdentifierExpression("id"), "3"}))
			if got := ids(t, ctx, q); fmt.Sprint(got) != fmt.Sprint(dir.plain) {
				t.Errorf("%s by CONCAT(id, 3) = %v, want %v", dir.name, got, dir.plain)
			}
			q = c.SelectQuery()
			q.Select("id").From("articles")
			q = dir.by(dir.by(q, func(exp *database.QueryExpression, got *database.SelectQuery) any {
				if got != q {
					t.Error("the order func was not given the query")
				}
				return exp.Case().When(map[string]any{"author_id": 1}).Then(1).Else(database.NewIdentifierExpression("id"))
			}), "id")
			matchQuoted(t, q, `^SELECT <id> FROM <articles> ORDER BY CASE WHEN <author_id> = :c0 THEN :c1 ELSE <id> END `+dir.name+`, <id> `+dir.name+`$`)
			if got := ids(t, ctx, q); fmt.Sprint(got) != fmt.Sprint(dir.cased) {
				t.Errorf("%s by CASE = %v, want %v", dir.name, got, dir.cased)
			}
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testOrderBySubquery, Database/Query/SelectQueryTest::testReusingExpressions
// A subquery orders the rows, and one used both as a field and in ORDER BY
// binds its values once for each place it is written, so the statement
// runs with every placeholder filled.
func TestSelectOrderBySubqueries(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		ctx := context.Background()
		if _, err := c.UpdateQuery("articles").Set("published", "N").Where(map[string]any{"id": 3}).Execute(ctx); err != nil {
			t.Fatal(err)
		}

		sub := c.SelectQuery().
			Select(sqlExpr("").Case().When(map[string]any{"a.published": "N"}).Then(1).Else(0)).
			FromAs("a", "articles").Where([]any{"a.id = articles.id"})
		q := c.SelectQuery().Select("id").From("articles").OrderByDesc(sub).OrderByAsc("id")
		matchQuoted(t, q, `^SELECT <id> FROM <articles> ORDER BY \(SELECT \(CASE WHEN <a>\.<published> = :c0 THEN :c1 ELSE :c2 END\) `+
			`FROM <articles> <a> WHERE a\.id = articles\.id\) DESC, <id> ASC$`)
		if got := ids(t, ctx, q); fmt.Sprint(got) != "[3 1 2]" {
			t.Errorf("ordered by a subquery: %v, want [3 1 2]", got)
		}

		count := func(alias, published string) *database.SelectQuery {
			return c.SelectQuery().Select("count(*)").FromAs(alias, "articles").
				Where([]any{alias + ".id = articles.id", map[string]any{alias + ".published": published}})
		}
		subB := count("b", "N")
		q = c.SelectQuery().Select("id").SelectAs("computedA", count("a", "Y")).SelectAs("computedB", subB).
			From("articles").OrderByDesc(subB).OrderByAsc("id")
		matchQuoted(t, q, `^SELECT <id>, `+
			`\(SELECT count\(\*\) FROM <articles> <a> WHERE \(a\.id = articles\.id AND <a>\.<published> = :c0\)\) AS <computedA>, `+
			`\(SELECT count\(\*\) FROM <articles> <b> WHERE \(b\.id = articles\.id AND <b>\.<published> = :c1\)\) AS <computedB> `+
			`FROM <articles> ORDER BY \(SELECT count\(\*\) FROM <articles> <b> WHERE \(b\.id = articles\.id AND <b>\.<published> = :c2\)\) DESC, <id> ASC$`)
		_, args, err := q.Statement()
		if err != nil || fmt.Sprint(args) != "[Y N N]" {
			t.Errorf("values = %v, %v; want [Y N N]", args, err)
		}
		dbtest.WantRows(t, "reused subquery", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{
			{"id": int64(3), "computedA": int64(0), "computedB": int64(1)},
			{"id": int64(1), "computedA": int64(1), "computedB": int64(0)},
			{"id": int64(2), "computedA": int64(1), "computedB": int64(0)},
		})
	})
}

// Ports: Database/Query/SelectQueryTest::testQuotingExpressions, Database/Query/SelectQueryTest::testToString, Database/Query/SelectQueryTest::testQuotedFunctionAliasCompiledTwice
// Condition fields are quoted, a query's SQL is its text form, and a
// "FUNC(field) AS alias" field is quoted once however often the query is
// compiled, so compiling for a log line does not change what runs.
func TestSelectQuotingAndText(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)

		matchQuoted(t, c.SelectQuery().Select("*").Where(map[string]any{"something": "value"}), `WHERE <something> = :c0`)
		sql := matchQuoted(t, c.SelectQuery().Select("*").Where([]any{
			map[string]any{"something": "value"},
			map[string]any{"OR": []any{map[string]any{"foo": "bar"}, map[string]any{"baz": "cake"}}},
		}), `<something> = :c0 AND`)
		if !regexp.MustCompile(strings.NewReplacer("<", "[`\"]", ">", "[`\"]").Replace(`\(<foo> = :c1 OR <baz> = :c2\)`)).MatchString(sql) {
			t.Errorf("OR group not quoted: %s", sql)
		}

		matchQuoted(t, c.SelectQuery().Select("title").From("articles"), `^SELECT <title> FROM <articles>$`)

		q := c.SelectQuery().Select("COUNT(id) AS total", "COUNT(DISTINCT author_id) AS authors").From("articles")
		first := matchQuoted(t, q, `^SELECT COUNT\(<id>\) AS <total>, COUNT\(DISTINCT <author_id>\) AS <authors>`)
		if again, err := q.SQL(&database.ValueBinder{}); err != nil || again != first {
			t.Errorf("compiled twice: %q, %v; first %q", again, err, first)
		}
		dbtest.WantRows(t, "counts", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"total": int64(3), "authors": int64(2)}})
	})
}

// collationFor is a collation each test database has (CakePHP's test uses
// en_US.utf8 on PostgreSQL, which not every server has; "C" always exists).
func collationFor(kind string) string {
	switch kind {
	case "mysql":
		return "utf8mb4_general_ci"
	case "postgres":
		return "C"
	}
	return "BINARY"
}

// Ports: Database/Query/SelectQueryTest::testStringExpression, Database/Query/SelectQueryTest::testIdentifierCollation
// A string value and a column can carry a collation, written for each
// database (quoted on PostgreSQL), and the database accepts it.
func TestSelectCollations(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		collation := collationFor(kind)
		quotedCollation := regexp.QuoteMeta(collation)
		if kind == "postgres" {
			quotedCollation = `"` + quotedCollation + `"`
		}

		s, err := database.NewStringExpression("testString", collation)
		if err != nil {
			t.Fatal(err)
		}
		q := c.SelectQuery()
		if kind == "postgres" {
			q.SelectAs("test_string", q.Func().Cast(s, "text"))
			matchQuoted(t, q, `^SELECT \(CAST\(:c0 COLLATE `+quotedCollation+` AS text\)\) AS <test_string>$`)
		} else {
			q.SelectAs("test_string", s)
			matchQuoted(t, q, `^SELECT \(:c0 COLLATE `+quotedCollation+`\) AS <test_string>$`)
		}
		if got := text(t, scalarOf(t, q)); got != "testString" {
			t.Errorf("string with a collation = %q", got)
		}

		id := database.NewIdentifierExpression("title")
		if err := id.SetCollation(collation); err != nil {
			t.Fatal(err)
		}
		q = c.SelectQuery().SelectAs("test_string", id).From("articles").Where(map[string]any{"id": 1})
		matchQuoted(t, q, `^SELECT \(<title> COLLATE `+quotedCollation+`\) AS <test_string>`)
		if got := text(t, scalarOf(t, q)); got != "First Article" {
			t.Errorf("column with a collation = %q", got)
		}
	})
}
