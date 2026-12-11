package writetest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// insertFixtures creates CakePHP's core Authors and Articles fixtures with
// an auto-increment article id and published defaulting to 'N', so new
// articles get the ids 4, 5, ... on every database.
func insertFixtures(t *testing.T, c *database.Connection, kind string) {
	t.Helper()
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE authors (id INTEGER PRIMARY KEY, name VARCHAR(50))",
		"INSERT INTO authors (id, name) VALUES (1, 'mariano'), (2, 'nate'), (3, 'larry'), (4, 'garrett')",
		"CREATE TABLE articles (id " + pk + ", author_id INTEGER, title VARCHAR(255), body TEXT, published CHAR(1) DEFAULT 'N')",
		"INSERT INTO articles (author_id, title, body, published) VALUES " +
			"(1, 'First Article', 'First Article Body', 'Y'), " +
			"(3, 'Second Article', 'Second Article Body', 'Y'), " +
			"(1, 'Third Article', 'Third Article Body', 'Y')",
	} {
		if _, err := c.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
}

// insertSQL returns q's SQL with named placeholders and without quotes.
// On PostgreSQL it checks that the SQL ends in the RETURNING * the driver
// adds, and cuts it (CakePHP's assertions match the start only).
func insertSQL(t *testing.T, kind string, q *database.InsertQuery) string {
	t.Helper()
	sql, err := q.SQL(nil)
	if err != nil {
		t.Fatalf("SQL: %v", err)
	}
	if kind == "postgres" {
		trimmed, ok := strings.CutSuffix(sql, " RETURNING *")
		if !ok {
			t.Errorf("SQL = %s, want RETURNING * at the end on PostgreSQL", sql)
		}
		sql = trimmed
	}
	return strings.NewReplacer(`"`, "", "`", "").Replace(sql)
}

// execInsert runs q and returns the number of rows it inserted.
func execInsert(t *testing.T, q *database.InsertQuery) int64 {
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

// newArticles returns the articles with an id of 4 or more.
func newArticles(t *testing.T, c *database.Connection) []map[string]any {
	t.Helper()
	return dbtest.Numbers(dbtest.FetchAll(t, c.SelectQuery().Select("id", "author_id", "title", "body", "published").
		From("articles").Where(map[string]any{"id >=": 4}).OrderBy("id")))
}

// Ports: Database/Query/InsertQueryTest::testInsertSimple, Database/Query/InsertQueryTest::testInsertOverwritesValues, Database/Query/InsertQueryTest::testInsertQuoteColumns, Database/QueryCompilerTest::testInsert
// An insert names its columns and binds each value, so data never becomes
// SQL; a later Insert replaces the columns, and an integer column is a
// name. The row is in the table afterwards on every database.
func TestInsertSimple(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		insertFixtures(t, c, kind)
		q := c.InsertQuery("").Insert("title", "body").Insert("title").Into("articles").Values(map[string]any{"title": "mark"})
		if got, want := insertSQL(t, kind, q), "INSERT INTO articles (title) VALUES (:c0)"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		q = c.InsertQuery("").Insert(123).Into("articles").Values(map[string]any{"123": "mark"})
		if got, want := insertSQL(t, kind, q), "INSERT INTO articles (123) VALUES (:c0)"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		q = c.InsertQuery("").Insert("title", "body").Into("articles").Values(map[string]any{"title": "mark", "body": "test insert'); DROP"})
		if got, want := insertSQL(t, kind, q), "INSERT INTO articles (title, body) VALUES (:c0, :c1)"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		if n := execInsert(t, q); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
		dbtest.WantRows(t, "inserted", newArticles(t, c), []map[string]any{
			{"id": int64(4), "author_id": nil, "title": "mark", "body": "test insert'); DROP", "published": "N"},
		})
	})
}

// Ports: Database/Query/InsertQueryTest::testInsertSparseRow, Database/Query/InsertQueryTest::testInsertMultipleRowsSparse
// A row that leaves a column out inserts NULL there, so rows with
// different fields can go in one statement.
func TestInsertSparseRows(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		insertFixtures(t, c, kind)
		q := c.InsertQuery("articles").Insert("title", "body").Values(map[string]any{"title": "mark"})
		if got, want := insertSQL(t, kind, q), "INSERT INTO articles (title, body) VALUES (:c0, :c1)"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		if n := execInsert(t, q); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
		dbtest.WantRows(t, "sparse row", newArticles(t, c), []map[string]any{
			{"id": int64(4), "author_id": nil, "title": "mark", "body": nil, "published": "N"},
		})
		q = c.InsertQuery("articles").Insert("title", "body").
			Values(map[string]any{"body": "test insert"}).
			Values(map[string]any{"title": "jose"})
		if n := execInsert(t, q); n != 2 {
			t.Errorf("RowsAffected = %d, want 2", n)
		}
		dbtest.WantRows(t, "sparse rows", newArticles(t, c)[1:], []map[string]any{
			{"id": int64(5), "author_id": nil, "title": nil, "body": "test insert", "published": "N"},
			{"id": int64(6), "author_id": nil, "title": "jose", "body": nil, "published": "N"},
		})
	})
}

// Ports: Database/Query/InsertQueryTest::testInsertFromSelect
// INSERT ... SELECT copies the rows a query selects, with typed columns;
// the select is written after the columns, without VALUES.
func TestInsertFromSelect(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		insertFixtures(t, c, kind)
		sel := c.SelectQuery().Select("name", database.NewQueryExpression("'some text'", nil, ""), 99).
			From("authors").Where(map[string]any{"id": 1})
		q := c.InsertQuery("").Insert("title", "body", "author_id").
			Types(map[string]string{"title": "string", "body": "string", "author_id": "integer"}).
			Into("articles").Values(sel)
		got := insertSQL(t, kind, q)
		if !strings.HasPrefix(got, "INSERT INTO articles (title, body, author_id) SELECT") ||
			!strings.Contains(got, "SELECT name, ('some text'), 99 FROM authors") {
			t.Errorf("SQL = %s", got)
		}
		if n := execInsert(t, q); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
		dbtest.WantRows(t, "copied", newArticles(t, c), []map[string]any{
			{"id": int64(4), "author_id": int64(99), "title": "mariano", "body": "some text", "published": "N"},
		})
	})
}

// Ports: Database/Query/InsertQueryTest::testInsertValuesBeforeInsertFailure, Database/Query/InsertQueryTest::testInsertNothing, Database/Query/InsertQueryTest::testInsertNoInto, Database/Query/InsertQueryTest::testInsertFailureMixingTypesArrayFirst, Database/Query/InsertQueryTest::testInsertFailureMixingTypesQueryFirst
// Mistakes in building an insert are reported, not turned into SQL that
// inserts something else: values before columns, no columns, no table,
// and rows mixed with a query.
func TestInsertRefused(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		sub := c.SelectQuery().Select("name").From("authors")
		for name, tc := range map[string]struct {
			q    *database.InsertQuery
			want error
			msg  string
		}{
			"values before insert": {c.InsertQuery("articles").Values(map[string]any{"id": 1, "title": "mark"}), database.ErrInvalidQuery, "before defining columns"},
			"nothing":              {c.InsertQuery("articles").Insert(), database.ErrEmptyInsert, "At least 1 column"},
			"no into":              {c.InsertQuery("").Insert("title", "body"), database.ErrEmptyInsert, "no table was specified"},
			"array first":          {c.InsertQuery("articles").Insert("name").Values(map[string]any{"name": "mark"}).Values(sub), database.ErrInvalidQuery, "cannot mix"},
			"query first":          {c.InsertQuery("articles").Insert("name").Values(sub).Values(map[string]any{"name": "mark"}), database.ErrInvalidQuery, "cannot mix"},
		} {
			_, err := tc.q.SQL(nil)
			if !errors.Is(err, tc.want) || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.msg)) {
				t.Errorf("%s: err = %v, want %v (%s)", name, err, tc.want, tc.msg)
			}
		}
	})
}

// Ports: Database/Query/InsertQueryTest::testInsertExpressionValues
// A value may be an expression or a subquery, written in parentheses and
// run by the database, beside bound values.
func TestInsertExpressionValues(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		insertFixtures(t, c, kind)
		q := c.InsertQuery("articles").Insert("title", "author_id").
			Values(map[string]any{"title": database.NewQueryExpression("SELECT 'jose'", nil, ""), "author_id": 99})
		if got, want := insertSQL(t, kind, q), "INSERT INTO articles (title, author_id) VALUES ((SELECT 'jose'), :c0)"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		if n := execInsert(t, q); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
		sub := c.SelectQuery().Select("name").From("authors").Where(map[string]any{"id": 1})
		q = c.InsertQuery("articles").Insert("title", "author_id").Values(map[string]any{"title": sub, "author_id": 100})
		if n := execInsert(t, q); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
		dbtest.WantRows(t, "inserted", newArticles(t, c), []map[string]any{
			{"id": int64(4), "author_id": int64(99), "title": "jose", "body": nil, "published": "N"},
			{"id": int64(5), "author_id": int64(100), "title": "mariano", "body": nil, "published": "N"},
		})
	})
}

// Ports: Database/Query/InsertQueryTest::testInsertModifiers, Database/Query/InsertQueryTest::testAppendInsert, Database/Query/InsertQueryTest::testQuotingInsert, Database/Query/InsertQueryTest::testCloneValuesExpression, Database/Driver/PostgresTest::testInsertReturning
// Modifiers follow INSERT and an epilog ends the statement, both as
// given, replacing the RETURNING * PostgreSQL otherwise gets; names are
// quoted for the database and an expression column is written in
// parentheses; a clone's values are a copy.
func TestInsertParts(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		q := c.InsertQuery("articles").Insert("title").Values(map[string]any{"title": "foo"}).Modifier("IGNORE")
		if got := insertSQL(t, kind, q); !strings.HasPrefix(got, "INSERT IGNORE INTO articles (title)") {
			t.Errorf("SQL = %s", got)
		}
		q = c.InsertQuery("articles").Insert("title").Values(map[string]any{"title": "foo"}).Modifier("IGNORE", "LOW_PRIORITY")
		if got := insertSQL(t, kind, q); !strings.HasPrefix(got, "INSERT IGNORE LOW_PRIORITY INTO articles (title)") {
			t.Errorf("SQL = %s", got)
		}
		// testAppendInsert: a list's keys are not the column names, so
		// its values match no column (PHP's values([1, 'a title'])).
		sql, err := c.InsertQuery("articles").Insert("id", "title").Values(map[string]any{"0": 1, "1": "a title"}).Epilog("RETURNING id").SQL(nil)
		if err != nil || !strings.HasSuffix(sql, ") VALUES (:c0, :c1) RETURNING id") {
			t.Errorf("SQL = %s, %v", sql, err)
		}
		qi := c.QuoteIdentifier
		returning := map[string]string{"postgres": " RETURNING *"}[kind]
		sql, err = c.InsertQuery("foo").Insert("bar", "baz").SQL(nil)
		if want := "INSERT INTO " + qi("foo") + " (" + qi("bar") + ", " + qi("baz") + ")" + returning; err != nil || sql != want {
			t.Errorf("SQL = %s, %v; want %s", sql, err, want)
		}
		sql, err = c.InsertQuery("foo").Insert(database.NewQueryExpression("bar", nil, "")).SQL(nil)
		if want := "INSERT INTO " + qi("foo") + " ((bar))" + returning; err != nil || sql != want {
			t.Errorf("SQL = %s, %v; want %s", sql, err, want)
		}
		q = c.InsertQuery("table").Insert("column").Values(map[string]any{"column": database.NewQueryExpression("value", nil, "")})
		clone := q.Clone()
		if q.ValuesExpression() == clone.ValuesExpression() {
			t.Error("the clone shares the values")
		}
		a, _ := q.ValuesExpression().Values()
		b, _ := clone.ValuesExpression().Values()
		if a[0]["column"] == b[0]["column"] {
			t.Error("the clone shares the value expression")
		}
		if insertSQL(t, kind, q) != insertSQL(t, kind, clone) {
			t.Errorf("clone SQL = %s, want %s", insertSQL(t, kind, clone), insertSQL(t, kind, q))
		}
	})
}

// Ports: Database/ExpressionTypeCastingTest::testValuesExpression
// The values of a column whose type writes expressions become those
// expressions, each in parentheses, and are reached by Traverse, so the
// driver's translations apply to them.
func TestValuesExpressionTypeCasting(t *testing.T) {
	dbtest.MapExpressionTypes(t)
	values := database.NewValuesExpression([]any{"title"}, database.NewTypeMap(map[string]string{"title": "test"}))
	for _, row := range []string{"foo", "bar"} {
		if err := values.Add(map[string]any{"title": row}); err != nil {
			t.Fatal(err)
		}
	}
	b := &database.ValueBinder{}
	sql, err := values.SQL(b)
	if want := " VALUES ((CONCAT(:param0, :param1))), ((CONCAT(:param2, :param3)))"; err != nil || sql != want {
		t.Fatalf("SQL = %q, %v; want %q", sql, err, want)
	}
	if v := dbtest.BoundValue(t, b, ":param0"); v != "foo" {
		t.Errorf(":param0 = %v", v)
	}
	if v := dbtest.BoundValue(t, b, ":param2"); v != "bar" {
		t.Errorf(":param2 = %v", v)
	}
	functions := 0
	values.Traverse(func(e database.Expression) {
		if _, ok := e.(*database.FunctionExpression); ok {
			functions++
		}
	})
	if functions != 2 {
		t.Errorf("Traverse found %d functions, want 2", functions)
	}
}

// Ports: Database/ConnectionTest::testInsertQuery
// The connection starts an insert into a table; the values are converted
// through the columns' types, so "3" is stored as the integer 3.
func TestConnectionInsertQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		if _, err := c.Execute(context.Background(), "CREATE TABLE things (id INTEGER, title VARCHAR(20), body VARCHAR(50))"); err != nil {
			t.Fatal(err)
		}
		data := map[string]any{"id": "3", "title": "a title", "body": "a body"}
		q := c.InsertQuery("things").Insert("id", "title", "body").
			Types(map[string]string{"id": "integer", "title": "string", "body": "string"}).Values(data)
		_, args, err := q.Statement()
		if err != nil || args[0] != int64(3) {
			t.Errorf("bound %#v, %v; want the integer 3 first", args, err)
		}
		if n := execInsert(t, q); n != 1 {
			t.Errorf("RowsAffected = %d", n)
		}
		rows := dbtest.FetchAll(t, c.SelectQuery().Select("id", "title", "body").From("things").Where(map[string]any{"id": 3}))
		dbtest.WantRows(t, "things", dbtest.Numbers(rows), []map[string]any{{"id": int64(3), "title": "a title", "body": "a body"}})
	})
}

// Ports: Database/QueryTests/CommonTableExpressionQueryTest::testWithInsertQuery
// A common table expression written before INSERT supplies the rows of
// the INSERT ... SELECT. MySQL and MariaDB have no WITH before INSERT and
// refuse the statement (CakePHP skips MySQL).
func TestWithInsertQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		insertFixtures(t, c, kind)
		q := c.InsertQuery("").
			With(func(cte *database.CommonTableExpression, _ *database.SelectQuery) *database.CommonTableExpression {
				return cte.Name("cte").Field([]string{"title", "body"}).
					Query(database.NewQueryExpression("SELECT 'Fourth Article', 'Fourth Article Body'", nil, ""))
			}).
			Insert("title", "body").Into("articles").
			Values(c.SelectQuery().Select("*").From("cte"))
		want := "WITH cte(title, body) AS (SELECT 'Fourth Article', 'Fourth Article Body') " +
			"INSERT INTO articles (title, body) SELECT * FROM cte"
		if got := insertSQL(t, kind, q); got != want {
			t.Errorf("SQL =\n%s\nwant\n%s", got, want)
		}
		_, err := q.Execute(context.Background())
		if kind == "mysql" {
			if err == nil {
				t.Error("MySQL ran WITH ... INSERT; want an error")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		dbtest.WantRows(t, "inserted", newArticles(t, c), []map[string]any{
			{"id": int64(4), "author_id": nil, "title": "Fourth Article", "body": "Fourth Article Body", "published": "N"},
		})
	})
}

// Ports: Database/QueryTests/CommonTableExpressionQueryTest::testWithInInsertWithValuesQuery
// The query given as values may have its own common table expressions,
// written after the columns: INSERT INTO ... WITH ... SELECT.
func TestWithInInsertWithValuesQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		insertFixtures(t, c, kind)
		sel := c.SelectQuery().
			With(func(cte *database.CommonTableExpression, _ *database.SelectQuery) *database.CommonTableExpression {
				return cte.Name("cte").Field([]string{"title", "body"}).
					Query(database.NewQueryExpression("SELECT 'Fourth Article', 'Fourth Article Body'", nil, ""))
			}).
			Select("*").From("cte")
		q := c.InsertQuery("articles").Insert("title", "body").Values(sel)
		want := "INSERT INTO articles (title, body) " +
			"WITH cte(title, body) AS (SELECT 'Fourth Article', 'Fourth Article Body') SELECT * FROM cte"
		if got := insertSQL(t, kind, q); got != want {
			t.Errorf("SQL =\n%s\nwant\n%s", got, want)
		}
		if n := execInsert(t, q); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
		dbtest.WantRows(t, "inserted", newArticles(t, c), []map[string]any{
			{"id": int64(4), "author_id": nil, "title": "Fourth Article", "body": "Fourth Article Body", "published": "N"},
		})
	})
}

// The id of a new row comes back on every database, so a saved entity
// knows its primary key (PostgreSQL through RETURNING); ExecuteID takes
// one row of values only. It is gocake's Driver::lastInsertId: the id is
// read with the insert that made it, not asked of the driver afterwards.
//
// Ports: Database/DriverTest::testLastInsertId
func TestInsertQueryExecuteID(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		qi := c.QuoteIdentifier
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		if _, err := c.Execute(ctx, "CREATE TABLE "+qi("users")+" ("+qi("id")+" "+pk+", "+qi("email")+" VARCHAR(50))"); err != nil {
			t.Fatal(err)
		}
		for want := int64(1); want <= 2; want++ {
			id, err := c.InsertQuery("users").Insert("email").Values(map[string]any{"email": "a@example.com"}).ExecuteID(ctx, "id")
			if err != nil || id != want {
				t.Errorf("ExecuteID = %d, %v; want %d", id, err, want)
			}
		}
		two := c.InsertQuery("users").Insert("email").Values(map[string]any{"email": "a"}).Values(map[string]any{"email": "b"})
		if _, err := two.ExecuteID(ctx, "id"); !errors.Is(err, database.ErrInvalidQuery) {
			t.Errorf("two rows: %v", err)
		}
	})
}

// Ports: Database/QueryCompilerTest::testInsertWithComment, Database/QueryCompilerTest::testInsertWithHint
// A comment is written before INSERT and optimizer hints after it (left
// out on SQLite, which has none); either way the statement still runs.
func TestInsertCommentAndHint(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		insertFixtures(t, c, kind)
		q := c.InsertQuery("articles").Insert("title").Values(map[string]any{"title": "A new article"}).Comment("This is a test")
		if got, want := insertSQL(t, kind, q), "/* This is a test */ INSERT INTO articles (title) VALUES (:c0)"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		execInsert(t, q)
		q = c.InsertQuery("articles").Insert("title").Values(map[string]any{"title": "A new article"}).
			OptimizerHint("TEST_HINT1(param)", "TEST_HINT2(param)")
		want := "INSERT /*+ TEST_HINT1(param) TEST_HINT2(param) */ INTO articles (title) VALUES (:c0)"
		if kind == "sqlite" {
			want = "INSERT INTO articles (title) VALUES (:c0)"
		}
		if got := insertSQL(t, kind, q); got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		execInsert(t, q)
		if n := len(newArticles(t, c)); n != 2 {
			t.Errorf("%d articles inserted, want 2", n)
		}
	})
}
