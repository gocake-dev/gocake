package tabletest

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// unquotedQuerySQL returns q's SQL without identifier quotes, so one
// expected string holds on the three databases (assertEqualsSql).
func unquotedQuerySQL[E any](t *testing.T, q *orm.Query[E]) string {
	t.Helper()
	sql, err := q.SQL(context.Background())
	if err != nil {
		t.Fatalf("SQL: %v", err)
	}
	return strings.NewReplacer(`"`, "", "`", "").Replace(sql)
}

// Ports: ORM/TableTest::testTableQuery
// A table's query, its find and its subquery all read the table; the
// subquery writes a selected column as it is, without the
// "AS users__username" alias a find adds, so that it can stand in an IN
// or a join whose conditions name the column.
func TestTableSubqueryReportsTable(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		c, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.(*database.Connection).Execute(context.Background(), "CREATE TABLE users (id INTEGER NOT NULL PRIMARY KEY, username VARCHAR(20))"); err != nil {
			t.Fatal(err)
		}
		users := orm.NewTable[identityUser](orm.TableConfig{Table: "users", Connection: name})
		for _, q := range []*orm.Query[identityUser]{users.Find(), users.Subquery()} {
			if got := q.Repository().(*orm.Table[identityUser]).TableName(); got != "users" {
				t.Errorf("Repository().TableName() = %q, want users", got)
			}
		}
		if got := unquotedQuerySQL(t, users.Subquery().Select("username")); got != "SELECT username FROM users users" {
			t.Errorf("subquery SQL = %q", got)
		}
		if got := unquotedQuerySQL(t, users.Find().Select("username")); got != "SELECT users.username AS users__username FROM users users" {
			t.Errorf("find SQL = %q (the find aliases, the subquery does not)", got)
		}
	})
}

// Ports: ORM/TableTest::testSubqueryAliasing
// Without aliasing, a qualified column stays qualified, a table given to
// Select is its bare columns, and SelectAllExcept selects bare columns
// too: the subquery's columns are named as its table names them.
func TestTableSubqueryAliasing(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		sub := tables.Articles.Subquery().Select("Articles.field1")
		if got := unquotedQuerySQL(t, sub); got != "SELECT Articles.field1 FROM articles Articles" {
			t.Errorf("qualified column: %q", got)
		}
		sub.Reset(database.ClauseSelect).Select(tables.Articles)
		if got := unquotedQuerySQL(t, sub); got != "SELECT id, author_id, title, body, published FROM articles Articles" {
			t.Errorf("table: %q", got)
		}
		sub.SelectAllExcept([]string{"author_id"}, true)
		if got := unquotedQuerySQL(t, sub); got != "SELECT id, title, body, published FROM articles Articles" {
			t.Errorf("all except: %q", got)
		}
	})
}

// Ports: ORM/TableTest::testSubqueryWhereClause
// A subquery selecting one bare column is the list an IN compares with:
// the articles by mariano.
func TestTableSubqueryInWhere(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedJoins(t, kind, dsn)
		sub, err := tables.Authors.Subquery().Select("Authors.id").
			Where(map[string]any{"Authors.name": "mariano"}).DatabaseQuery(ctx)
		if err != nil {
			t.Fatal(err)
		}
		found, err := tables.Articles.Find().Where(map[string]any{"Articles.author_id IN": sub}).
			OrderBy(map[string]string{"Articles.id": "ASC"}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]int, len(found))
		for i, a := range found {
			ids[i] = a.ID
		}
		if !slices.Equal(ids, []int{1, 3}) {
			t.Errorf("ids = %v, want [1 3]", ids)
		}
	})
}

// Ports: ORM/TableTest::testSubqueryJoinClause
// A subquery joined under an alias exposes its bare column under that
// alias, so the join's conditions and an aggregate can name it.
func TestTableSubqueryInJoin(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedJoins(t, kind, dsn)
		sub, err := tables.Articles.Subquery().Select("author_id").DatabaseQuery(ctx)
		if err != nil {
			t.Fatal(err)
		}
		q := tables.Authors.Find()
		q.Select("Authors.id").
			SelectAs("total_articles", q.Func().Count("articles.author_id")).
			Join(database.JoinLeft, sub, "articles", map[string]any{"articles.author_id": database.NewIdentifierExpression("Authors.id")}).
			GroupBy("Authors.id").
			OrderBy(map[string]string{"Authors.id": "ASC"})
		found, err := q.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(found) == 0 || found[0].ID != 1 || found[0].TotalArticles != 2 {
			t.Fatalf("first author = %+v, want id 1 with 2 articles", found)
		}
	})
}

// A subquery read on its own fills the entity from its bare columns, as
// CakePHP's result set puts a column without "__" under the table's
// alias.
func TestTableSubqueryHydratesBareColumns(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		found, err := tables.Authors.Subquery().Select("id", "Authors.name").
			OrderBy(map[string]string{"Authors.id": "ASC"}).All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 4 || found[0].ID != 1 || found[0].Name != "mariano" {
			t.Fatalf("authors = %+v, want mariano first of 4", found)
		}
	})
}
