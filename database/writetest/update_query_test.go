package writetest

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// updateSQL returns q's SQL with named placeholders and without quotes.
func updateSQL(t *testing.T, q *database.UpdateQuery) string {
	t.Helper()
	sql, err := q.SQL(nil)
	if err != nil {
		t.Fatalf("SQL: %v", err)
	}
	return strings.NewReplacer(`"`, "", "`", "").Replace(sql)
}

// execUpdate runs q and returns the number of rows it changed.
func execUpdate(t *testing.T, q *database.UpdateQuery) int64 {
	t.Helper()
	res, err := q.Execute(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Ports: Database/Query/UpdateQueryTest::testUpdateSimple, Database/Query/UpdateQueryTest::testUpdateMultipleFields, Database/QueryCompilerTest::testUpdate
// An update sets fields of the rows its conditions select, each value a
// placeholder (so data never becomes SQL), and changes one row here on
// every database.
func TestUpdateSimple(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.UpdateQuery("authors").Set("name", "mark").Where(map[string]any{"id": 1})
		if got, want := updateSQL(t, q), "UPDATE authors SET name = :c0 WHERE id = :c1"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		if n := execUpdate(t, q); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
		q = c.UpdateQuery("articles").Set("title", "mark", "string").Set("body", "some text'); DROP", "string").Where(map[string]any{"id": 1})
		if got, want := updateSQL(t, q), "UPDATE articles SET title = :c0 , body = :c1 WHERE id = :c2"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		if n := execUpdate(t, q); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
		rows := dbtest.FetchAll(t, c.SelectQuery().Select("title", "body").From("articles").Where(map[string]any{"id": 1}))
		dbtest.WantRows(t, "updated", rows, []map[string]any{{"title": "mark", "body": "some text'); DROP"}})
		if _, err := c.UpdateQuery("articles").SQL(nil); !errors.Is(err, database.ErrEmptyUpdate) {
			t.Errorf("nothing to set: %v", err)
		}
		if _, err := c.UpdateQuery("").Set("a", 1).SQL(nil); !errors.Is(err, database.ErrEmptyUpdate) {
			t.Errorf("no table: %v", err)
		}
	})
}

// Ports: Database/Query/UpdateQueryTest::testUpdateSpaceColumnNames, Database/Query/UpdateQueryTest::testUpdateMultipleFieldsArray
// A map of values sets each column as named, never parsed for an
// operator, so a column name with spaces is quoted whole. Go maps have no
// order, so the columns are written sorted.
func TestUpdateSetValues(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.UpdateQuery("example").SetValues(map[string]any{"Column with spaces": "1", "Column_without_spaces": "1"}).Where(map[string]any{"id": 1})
		sql, err := q.SQL(nil)
		if err != nil {
			t.Fatal(err)
		}
		qi := c.QuoteIdentifier
		if want := "UPDATE " + qi("example") + " SET " + qi("Column with spaces") + " = :c0 , " + qi("Column_without_spaces") + " = :c1"; !strings.HasPrefix(sql, want) {
			t.Errorf("SQL = %s, want prefix %s", sql, want)
		}
		q = c.UpdateQuery("articles").
			SetValues(map[string]any{"title": "mark", "body": "some text"}, map[string]string{"title": "string", "body": "string"}).
			Where(map[string]any{"id": 1})
		if got, want := updateSQL(t, q), "UPDATE articles SET body = :c0 , title = :c1 WHERE id = :c2"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		if n := execUpdate(t, q); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
	})
}

// Ports: Database/Query/UpdateQueryTest::testUpdateArrayFields, Database/ConnectionTest::testUpdateQueryWithConditionsAndTypes
// Values are bound through their types, so a time given for a date
// column is stored as that date on every database, and a string id given
// for an integer column is bound as one.
func TestUpdateTypedValues(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		ctx := context.Background()
		date := time.Date(2012, 1, 1, 15, 30, 0, 0, time.UTC)
		q := c.UpdateQuery("comments").
			SetValues(map[string]any{"comment": "mark", "created": date}, map[string]string{"created": "date"}).
			Where(map[string]any{"id": 1})
		if got, want := updateSQL(t, q), "UPDATE comments SET comment = :c0 , created = :c1 WHERE id = :c2"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		if n := execUpdate(t, q); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
		n, err := c.SelectQuery().Select("id").From("comments").
			Where(map[string]any{"id": 1, "comment": "mark", "created": date}, map[string]string{"created": "date"}).Count(ctx)
		if err != nil || n != 1 {
			t.Errorf("rows with the new date = %d, %v; want 1", n, err)
		}

		if _, err := c.Execute(ctx, "CREATE TABLE things (id INTEGER PRIMARY KEY, title VARCHAR(50), body DATE)"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Execute(ctx, "INSERT INTO things (id, title, body) VALUES (1, 'a title', '2010-05-05')"); err != nil {
			t.Fatal(err)
		}
		types := map[string]string{"body": "date", "id": "integer"}
		values := map[string]any{"title": "changed the title!", "body": time.Date(2012, 1, 1, 0, 0, 0, 0, time.UTC)}
		if _, err := c.UpdateQuery("things").SetValues(values, types).Where(map[string]any{"id": "1"}, types).Execute(ctx); err != nil {
			t.Fatal(err)
		}
		n, err = c.SelectQuery().Select("id").From("things").Where(values, types).Count(ctx)
		if err != nil || n != 1 {
			t.Errorf("rows updated = %d, %v; want 1", n, err)
		}
	})
}

// Ports: Database/Query/UpdateQueryTest::testUpdateWithExpression, Database/Query/UpdateQueryTest::testUpdateExpression
// An assignment can be an expression: one column set from another, or
// SQL text computing the new value from the old.
func TestUpdateSetExpression(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		expr := database.NewQueryExpression(nil, nil, "AND").EqualFields("article_id", "user_id")
		q := c.UpdateQuery("comments").SetExpression(expr).Where(map[string]any{"id": 1})
		if got, want := updateSQL(t, q), "UPDATE comments SET article_id = user_id WHERE id = :c0"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		if n := execUpdate(t, q); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
		q = c.UpdateQuery("counter_cache_users").
			SetExpression(database.NewQueryExpression([]any{"post_count = post_count + 10"}, nil, "AND")).
			Where(map[string]any{"id": 1})
		if got := updateSQL(t, q); !strings.Contains(got, "SET post_count = post_count + 10") {
			t.Errorf("SQL = %s", got)
		}
	})
}

// Ports: Database/Query/UpdateQueryTest::testUpdateSubquery
// A column can be set from a subquery reading the same table, written in
// parentheses. MySQL refuses a subquery on the table being updated
// (CakePHP skips it there; the refusal is asserted), MariaDB runs it.
func TestUpdateSubquery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		sub := c.SelectQuery().Select("created").FromAs("c", "comments").
			Where(map[string]any{"c.id": database.NewIdentifierExpression("comments.id")})
		q := c.UpdateQuery("comments").Set("updated", sub)
		if got, want := updateSQL(t, q), "UPDATE comments SET updated = (SELECT created FROM comments c WHERE c.id = comments.id)"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		if kind == "mysql" && !dbtest.IsMariaDB(t, c) {
			if _, err := q.Execute(context.Background()); err == nil {
				t.Error("MySQL ran an UPDATE reading its own table; want an error")
			}
			return
		}
		if n := execUpdate(t, q); n != 6 {
			t.Errorf("RowsAffected = %d, want 6", n)
		}
		for _, row := range dbtest.FetchAll(t, c.SelectQuery().Select("created", "updated").From("comments")) {
			if !reflect.DeepEqual(row["created"], row["updated"]) {
				t.Errorf("created %v != updated %v", row["created"], row["updated"])
			}
		}
	})
}

// Ports: Database/Query/UpdateQueryTest::testUpdateSetCallable
// A func builds several assignments on an expression joined by commas,
// and they are written as one SET list.
func TestUpdateSetCallable(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		date := time.Date(2013, 4, 5, 0, 0, 0, 0, time.UTC)
		q := c.UpdateQuery("comments").
			SetExpression(func(exp, _ *database.QueryExpression) any {
				return exp.Eq("comment", "mark").Eq("created", date, "date")
			}).
			Where(map[string]any{"id": 1})
		if got, want := updateSQL(t, q), "UPDATE comments SET comment = :c0 , created = :c1 WHERE id = :c2"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		if n := execUpdate(t, q); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
	})
}

// Ports: Database/Query/UpdateQueryTest::testUpdateStripAliasesFromConditions
// Most databases accept no alias in an UPDATE, so "alias." goes from
// every comparison and identifier of the conditions, however deeply
// nested, but a subquery keeps its own.
func TestUpdateStripAliasesFromConditions(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	q := c.UpdateQuery("authors").SetValues(map[string]any{"name": "name"})
	q.Where(map[string]any{"OR": []any{
		map[string]any{"a.id": 1},
		map[string]any{"a.name IS": nil},
		map[string]any{"a.email IS NOT": nil},
		map[string]any{"AND": []any{
			map[string]any{"b.name NOT IN": []string{"foo", "bar"}},
			map[string]any{"OR": []any{
				database.NewQueryExpression(nil, nil, "AND").Eq(database.NewIdentifierExpression("c.name"), "zap"),
				map[string]any{"d.name": "baz"},
				c.SelectQuery().Select("e.name").Where(map[string]any{"e.name": "oof"}),
			}},
		}},
	}})
	want := "UPDATE authors SET name = :c0 WHERE (" +
		"id = :c1 OR (name) IS NULL OR (email) IS NOT NULL OR (" +
		"name NOT IN (:c2,:c3) AND (" +
		"name = :c4 OR name = :c5 OR (SELECT e.name WHERE e.name = :c6)" +
		")))"
	if got := updateSQL(t, q); got != want {
		t.Errorf("SQL =\n%s\nwant\n%s", got, want)
	}
}

// Ports: Database/Query/UpdateQueryTest::testUpdateRemovingAliasesCanBreakJoins
// Stripping aliases would break the references to a joined table, so an
// update with a join is refused rather than written wrong.
func TestUpdateRemovingAliasesCanBreakJoins(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	q := c.UpdateQuery("authors").SetValues(map[string]any{"name": "name"}).
		Join(database.JoinInner, "articles", "", nil).Where(map[string]any{"a.id": 1})
	_, err := q.SQL(nil)
	if !errors.Is(err, database.ErrInvalidQuery) || !strings.Contains(err.Error(), "this can break references to joined tables") {
		t.Errorf("err = %v", err)
	}
	if _, err := q.Reset(database.ClauseJoin).SQL(nil); err != nil {
		t.Errorf("after Reset(ClauseJoin): %v", err)
	}
}

// Ports: Database/Query/UpdateQueryTest::testAppendUpdate
// The epilog ends the statement, so a RETURNING clause can follow the
// conditions.
func TestUpdateEpilog(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	sql := updateSQL(t, c.UpdateQuery("articles").SetValues(map[string]any{"title": "foo"}).Where(map[string]any{"id": 1}).Epilog("RETURNING id"))
	if !strings.HasPrefix(sql, "UPDATE") || !strings.Contains(sql, "SET") || !strings.Contains(sql, "WHERE") || !strings.HasSuffix(sql, " RETURNING id") {
		t.Errorf("SQL = %s", sql)
	}
}

// Ports: Database/Query/UpdateQueryTest::testUpdateModifiers, Database/QueryCompilerTest::testUpdateWithOptimizer, Database/QueryCompilerTest::testUpdateWitOptimizerhHint
// Modifiers and optimizer hints follow UPDATE and a comment precedes the
// statement, so MySQL's LOW_PRIORITY or a hint can be asked for; SQLite
// has no hints and they are left out there. Each statement runs.
func TestUpdateModifiers(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		for q, want := range map[*database.UpdateQuery]string{
			c.UpdateQuery("authors").Set("name", "mark").Modifier("TOP 10 PERCENT"):                                       "UPDATE TOP 10 PERCENT authors SET name = :c0",
			c.UpdateQuery("authors").Set("name", "mark").Modifier("TOP 10 PERCENT", "FOO"):                                "UPDATE TOP 10 PERCENT FOO authors SET name = :c0",
			c.UpdateQuery("authors").Set("name", "mark").Modifier(database.NewQueryExpression("TOP 10 PERCENT", nil, "")): "UPDATE TOP 10 PERCENT authors SET name = :c0",
		} {
			if got := updateSQL(t, q); got != want {
				t.Errorf("SQL = %s, want %s", got, want)
			}
		}
		q := c.UpdateQuery("articles").Set("title", "mark").Where(map[string]any{"id": 1}).Comment("This is a test")
		if got, want := updateSQL(t, q), "/* This is a test */ UPDATE articles SET title = :c0 WHERE id = :c1"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		execUpdate(t, q)
		q = c.UpdateQuery("articles").Set("title", "mark").Where(map[string]any{"id": 1}).
			OptimizerHint("NO_RANGE_OPTIMIZATION(articles)", "BKA(articles)")
		want := "UPDATE /*+ NO_RANGE_OPTIMIZATION(articles) BKA(articles) */ articles SET title = :c0 WHERE id = :c1"
		if kind == "sqlite" {
			want = "UPDATE articles SET title = :c0 WHERE id = :c1"
		}
		if got := updateSQL(t, q); got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		execUpdate(t, q)
		if _, err := q.Reset(database.ClauseOrder).SQL(nil); !errors.Is(err, database.ErrInvalidQuery) {
			t.Errorf("Reset(ClauseOrder) on an update query: %v", err)
		}
	})
}

// Ports: Database/Query/UpdateQueryTest::testCloneUpdateExpression, Database/Query/UpdateQueryTest::testCloneSetExpression
// A clone holds copies of the table expression and the assignments, so
// changing the clone leaves the original's SQL as it was.
func TestUpdateClone(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	q := c.UpdateQuery("").Update(database.NewQueryExpression("articles", nil, "")).
		SetValues(map[string]any{"column": database.NewQueryExpression("value", nil, "")})
	before := updateSQL(t, q)
	clone := q.Clone()
	if got := updateSQL(t, clone); got != before {
		t.Errorf("clone SQL = %s, want %s", got, before)
	}
	clone.Set("other", 1).Update("comments").Where(map[string]any{"id": 1})
	if got := updateSQL(t, q); got != before {
		t.Errorf("original changed with its clone: %s, want %s", got, before)
	}
	if got, want := updateSQL(t, clone), "UPDATE comments SET column = (value) , other = :c0 WHERE id = :c1"; got != want {
		t.Errorf("clone SQL = %s, want %s", got, want)
	}
}

// Ports: Database/Query/UpdateQueryTest::testSymmetricJsonType, Database/Query/UpdateQueryTest::testJsonValue
// A value set with the json type is stored as JSON text that decodes to
// the same value, and the database can read inside it with JSON_VALUE.
func TestUpdateJSON(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		value := map[string]any{"a": "b", "c": true}
		execUpdate(t, c.UpdateQuery("comments").Set("comment", value, "json").Where(map[string]any{"id": 1}))
		rows := dbtest.FetchAll(t, c.SelectQuery().Select("comment").From("comments").Where(map[string]any{"id": 1}))
		var got map[string]any
		if err := json.Unmarshal([]byte(rows[0]["comment"].(string)), &got); err != nil || !reflect.DeepEqual(got, value) {
			t.Errorf("comment = %v (%v), want %v", rows[0]["comment"], err, value)
		}

		value = map[string]any{"a": map[string]any{"a1": "b1"}, "c": true, "scores": []any{25, 36, 48}}
		execUpdate(t, c.UpdateQuery("comments").Set("comment", value, "json").Where(map[string]any{"id": 1}))
		sq := c.SelectQuery()
		rows = dbtest.Numbers(dbtest.FetchAll(t, sq.SelectAs("score", sq.Func().JSONValue("comment", "$.scores[1]")).From("comments").Where(map[string]any{"id": 1})))
		dbtest.WantRows(t, "score", rows, []map[string]any{{"score": int64(36)}})
	})
}

// Ports: Database/QueryTests/CommonTableExpressionQueryTest::testWithInUpdateQuery
// A common table expression is written before UPDATE, so the rows to
// change can be chosen through it; the conditions lose their alias but
// the CTE and the subquery keep theirs. MariaDB has no CTE in an UPDATE
// and refuses the statement (CakePHP skips it there).
func TestWithInUpdateQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		ctx := context.Background()
		published := func() int64 {
			n, err := c.SelectQuery().Select("id").From("articles").Where(map[string]any{"published": "Y"}).Count(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		if n := published(); n != 3 {
			t.Fatalf("published before = %d, want 3", n)
		}
		q := c.UpdateQuery("").
			With(func(cte *database.CommonTableExpression, sq *database.SelectQuery) *database.CommonTableExpression {
				sq.Select("articles.id").From("articles").Where(map[string]any{"articles.id !=": 1})
				return cte.Name("cte").Query(sq)
			}).
			Update("articles").
			Set("published", "N").
			Where(func(exp, _ *database.QueryExpression) any {
				return exp.In("articles.id", c.SelectQuery().Select("cte.id").From("cte"))
			})
		want := "WITH cte AS (SELECT articles.id FROM articles WHERE articles.id != :c0) " +
			"UPDATE articles SET published = :c1 WHERE id IN (SELECT cte.id FROM cte)"
		if got := updateSQL(t, q); got != want {
			t.Errorf("SQL =\n%s\nwant\n%s", got, want)
		}
		_, err := q.Execute(ctx)
		if kind == "mysql" && dbtest.IsMariaDB(t, c) {
			if err == nil {
				t.Error("MariaDB ran an UPDATE with a CTE; want an error")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if n := published(); n != 1 {
			t.Errorf("published after = %d, want 1", n)
		}
	})
}

// Ports: Database/QueryTests/CaseExpressionQueryTest::testUpdateFromCase
// A CASE expression can be the new value, so one statement flips a flag
// on every row according to its old value.
func TestUpdateFromCase(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		ctx := context.Background()
		count := func(flag string) int64 {
			n, err := c.SelectQuery().Select("id").From("comments").Where(map[string]any{"comments.published": flag}).Count(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		if y, n := count("Y"), count("N"); y != 5 || n != 1 {
			t.Fatalf("before: Y %d, N %d; want 5, 1", y, n)
		}
		flip := database.NewQueryExpression(nil, nil, "AND").Case().
			When(map[string]any{"published": "Y"}).Then("N").Else("Y")
		execUpdate(t, c.UpdateQuery("comments").SetValues(map[string]any{"published": flip}).Where([]any{"1 = 1"}))
		if y, n := count("Y"), count("N"); y != 1 || n != 5 {
			t.Errorf("after: Y %d, N %d; want 1, 5", y, n)
		}
	})
}
