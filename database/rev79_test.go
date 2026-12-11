package database_test

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// statementArgs returns the values a statement binds, failing the test on
// an error.
func statementArgs(t *testing.T, statement func() (string, []any, error)) []any {
	t.Helper()
	_, args, err := statement()
	if err != nil {
		t.Fatal(err)
	}
	return args
}

// A cloned insert is changed and run on its own (the ORM clones a prepared
// insert per entity), so Types on the clone must type the clone's values
// as it types an unclosed query's: otherwise "1" is bound as text.
func TestInsertQueryCloneKeepsTypesOnValues(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		q := c.InsertQuery("articles").Insert("id", "title").
			Values(map[string]any{"id": "4", "title": "Fourth"})
		clone := q.Clone().Types(map[string]string{"id": "integer"})
		args := statementArgs(t, clone.Statement)
		if args[0] != int64(4) {
			t.Errorf("clone binds id %#v (%T), want int64(4)", args[0], args[0])
		}
		if orig := statementArgs(t, q.Statement); orig[0] != "4" {
			t.Errorf("the original binds id %#v, want \"4\": the clone's types leaked", orig[0])
		}
		if _, err := clone.Execute(context.Background()); err != nil {
			t.Fatal(err)
		}
		n, err := c.SelectQuery().Select("id").From("articles").Count(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n != 4 {
			t.Errorf("rows = %d, want 4", n)
		}
	})
}

// A ValuesExpression given to Values replaces the query's values; Types
// called on the query afterwards must still reach the rows it holds.
func TestInsertQueryValuesExpressionUsesQueryTypes(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		values := database.NewValuesExpression([]any{"id", "title"}, nil)
		if err := values.Add(map[string]any{"id": "5", "title": "Fifth"}); err != nil {
			t.Fatal(err)
		}
		q := c.InsertQuery("articles").Insert("id", "title").Values(values).
			Types(map[string]string{"id": "integer"})
		if args := statementArgs(t, q.Statement); args[0] != int64(5) {
			t.Errorf("binds id %#v (%T), want int64(5)", args[0], args[0])
		}
	})
}

// UpdateQuery has CakePHP's TypeMapTrait: the defaults (a table's columns,
// as the ORM sets them) type the values of Set, SetValues and Where when
// the call names no type, so "1" is bound as an integer.
func TestUpdateQueryDefaultTypes(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		q := c.UpdateQuery("articles").
			SetDefaultTypes(map[string]string{"id": "integer", "published": "string"})
		if got := q.DefaultTypes(); got["id"] != "integer" {
			t.Errorf("DefaultTypes = %v", got)
		}
		q.Set("id", "7").Where(map[string]any{"id": "1"})
		args := statementArgs(t, q.Statement)
		if args[0] != int64(7) || args[1] != int64(1) {
			t.Errorf("binds %#v, want [7 1] as int64", args)
		}
		res, err := q.Execute(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}

		sv := c.UpdateQuery("articles").SetTypeMap(database.NewTypeMap(map[string]string{"id": "integer"})).
			SetValues(map[string]any{"id": "8"}).Where(map[string]any{"id": "7"})
		args = statementArgs(t, sv.Statement)
		if args[0] != int64(8) || args[1] != int64(7) {
			t.Errorf("SetValues binds %#v, want [8 7] as int64", args)
		}
		// A type named in the call wins over the query's.
		typed := c.UpdateQuery("articles").SetDefaultTypes(map[string]string{"id": "integer"}).
			SetValues(map[string]any{"id": "9"}, map[string]string{"id": "string"})
		if args := statementArgs(t, typed.Statement); args[0] != "9" {
			t.Errorf("SetValues with a type binds %#v, want \"9\"", args[0])
		}
		if _, err := sv.Execute(context.Background()); err != nil {
			t.Fatal(err)
		}
		n, err := c.SelectQuery().Select("id").From("articles").Where(map[string]any{"id": 8}).Count(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("rows with id 8 = %d, want 1", n)
		}
	})
}

// DeleteQuery has the TypeMapTrait too: its conditions bind their values
// with the query's types.
func TestDeleteQueryDefaultTypes(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		q := c.DeleteQuery("articles").SetDefaultTypes(map[string]string{"id": "integer"}).
			Where(map[string]any{"id": "1"})
		if args := statementArgs(t, q.Statement); args[0] != int64(1) {
			t.Errorf("binds %#v (%T), want int64(1)", args[0], args[0])
		}
		if q.TypeMap().Type("id") != "integer" {
			t.Errorf("TypeMap().Type(id) = %q", q.TypeMap().Type("id"))
		}
		res, err := q.Execute(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
		// Reset(ClauseWhere) then Where uses the query's map again.
		q.Reset(database.ClauseWhere).Where(map[string]any{"id": "2"})
		if args := statementArgs(t, q.Statement); args[0] != int64(2) {
			t.Errorf("after Reset binds %#v (%T), want int64(2)", args[0], args[0])
		}
	})
}

// A join's conditions are typed by the query's map as SelectQuery's are,
// even though an UPDATE refuses to write them.
func TestUpdateQueryJoinUsesQueryTypes(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	q := c.UpdateQuery("articles").SetDefaultTypes(map[string]string{"a.id": "integer"}).
		Join(database.JoinInner, "authors", "a", map[string]any{"a.id": "1"})
	if got := database.UpdateJoinConditions(q, 0).TypeMap().Type("a.id"); got != "integer" {
		t.Errorf("join condition type = %q, want integer", got)
	}
}
