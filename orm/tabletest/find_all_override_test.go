package tabletest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// A table that replaces its "all" finder (CakePHP's overridden findAll)
// has it applied by Table.Find and by Get without a finder, as Table::find
// calls callFinder('all') and get defaults to it; otherwise an application
// that hides unpublished rows there would show them through the default
// entry points. Find("all") after Find runs it once, and a finder named in
// Get replaces it, as in CakePHP.
func TestFindAndGetUseOverriddenAllFinder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, articles, _ := getTables(t, kind, dsn)
		ctx := context.Background()
		if _, err := articles.UpdateAll(ctx, map[string]any{"published": "N"}, map[string]any{"id": 2}); err != nil {
			t.Fatal(err)
		}
		calls := 0
		articles.AddFinder("all", func(q *orm.Query[getArticle], _ ...any) (*orm.Query[getArticle], error) {
			calls++
			return q.Where(map[string]any{"Articles.published": "Y"}), nil
		})
		articles.AddFinder("everything", func(q *orm.Query[getArticle], _ ...any) (*orm.Query[getArticle], error) {
			return q, nil
		})

		rows, err := articles.Find().OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ids := getArticleIDs(rows); len(ids) != 2 || ids[0] != 1 || ids[1] != 3 || calls != 1 {
			t.Errorf("Find().All = ids %v, %d calls of all; want [1 3], 1 call", ids, calls)
		}

		calls = 0
		rows, err = articles.Find().Find("all").Find("ALL").OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || calls != 1 {
			t.Errorf("Find().Find(all) = %d rows, %d calls of all; want 2 rows, 1 call", len(rows), calls)
		}

		var notFound *datasource.RecordNotFoundError
		if _, err := articles.Get(ctx, 2); !errors.As(err, &notFound) {
			t.Errorf("Get of an article the all finder hides: err = %v; want RecordNotFoundError", err)
		}
		if _, err := articles.Get(ctx, 2, orm.GetOptions{Finder: "all"}); !errors.As(err, &notFound) {
			t.Errorf("Get with Finder all: err = %v; want RecordNotFoundError", err)
		}
		if got, err := articles.Get(ctx, 1); err != nil || got.ID != 1 {
			t.Errorf("Get(1) = %+v, %v; want article 1", got, err)
		}
		calls = 0
		if got, err := articles.Get(ctx, 2, orm.GetOptions{Finder: "everything"}); err != nil || got.ID != 2 || calls != 0 {
			t.Errorf("Get with a named finder = %+v, %v (%d calls of all); want article 2, all not run", got, err, calls)
		}
		if ok, err := articles.Exists(ctx, map[string]any{"Articles.id": 2}); err != nil || ok {
			t.Errorf("Exists of a hidden article = %v, %v; want false (exists goes through find all)", ok, err)
		}
	})
}

// getArticleIDs lists the ids of rows in order.
func getArticleIDs(rows []getArticle) []int {
	ids := make([]int, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return ids
}
