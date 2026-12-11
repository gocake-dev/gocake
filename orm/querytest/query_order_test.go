package querytest

import (
	"context"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// addThirdArticle inserts a third row into the articles of connection
// name, so that the fixture matches CakePHP's three articles.
func addThirdArticle(t *testing.T, kind, name string) {
	t.Helper()
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	stmt := "INSERT INTO articles VALUES (3, 7, 'Third', 'Body three', " + ormtest.BoolSQL(kind, true) + ", 3, 5, '2026-03-04 05:06:07')"
	if _, err := conn.Execute(context.Background(), stmt); err != nil {
		t.Fatal(err)
	}
}

// Ports: ORM/Query/SelectQueryTest::testCount
// Count counts every row the conditions match and ignores the limit, so a
// paginator can count the pages of a query it has limited to one page;
// the limited query still returns its one page.
func TestQueryCount(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		addThirdArticle(t, kind, name)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()
		if n, err := articles.Find().Count(ctx); err != nil || n != 3 {
			t.Errorf("Count = %d, %v; want 3", n, err)
		}
		q := articles.Find().Where(map[string]any{"Articles.id >": 1}).Limit(1)
		if n, err := q.Count(ctx); err != nil || n != 2 {
			t.Errorf("limited Count = %d, %v; want 2", n, err)
		}
		all, err := q.All(ctx)
		if err != nil || len(all) != 1 || all[0].ID != 2 {
			t.Errorf("All after Count = %+v, %v", all, err)
		}
	})
}

// OrderByDesc and OrderByAsc order the entities by each field in turn,
// on every database; the first field decides and the next breaks ties.
func TestQueryOrderBy(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		addThirdArticle(t, kind, name)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()
		for _, tc := range []struct {
			q    *orm.Query[ormtest.Article]
			want []int
		}{
			{articles.Find().OrderByDesc("Articles.created"), []int{3, 2, 1}},
			{articles.Find().OrderByAsc("Articles.title"), []int{1, 2, 3}},
			{articles.Find().OrderByAsc("Articles.user_id").OrderByDesc("Articles.id"), []int{3, 1, 2}},
			{articles.Find().OrderByDesc("Articles.id").Limit(1).Offset(1), []int{2}},
		} {
			got, err := tc.q.All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var ids []int
			for _, a := range got {
				ids = append(ids, a.ID)
			}
			if !slices.Equal(ids, tc.want) {
				t.Errorf("ids = %v, want %v", ids, tc.want)
			}
		}
	})
}

// Ports: ORM/TableTest::testHasField
// HasField answers from the entity's columns; a skipped field
// (`orm:"-"`) is not a column. The paginator relies on it to keep
// unknown sort fields out of queries.
func TestTableHasField(t *testing.T) {
	articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles"})
	for field, want := range map[string]bool{"nope": false, "title": true, "body": true, "order": true, "note": false, "Note": false} {
		if got := articles.HasField(field); got != want {
			t.Errorf("HasField(%q) = %v, want %v", field, got, want)
		}
	}
	var repo datasource.Repository = articles
	if repo.Alias() != "Articles" || articles.Find().Repository() != repo {
		t.Errorf("the query's repository should be its table")
	}
}
