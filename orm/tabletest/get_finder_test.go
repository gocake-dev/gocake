package tabletest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// getAuthor is the authors fixture as the Get tests read it.
type getAuthor struct {
	orm.Entity
	ID   int
	Name string
}

// getArticle is the articles fixture with its author.
type getArticle struct {
	orm.Entity
	ID        int
	AuthorID  *int
	Title     string
	Published string
	Author    *getAuthor
}

// getTables seeds the join fixtures and returns their authors and
// articles, articles belonging to authors, and the connection's name.
func getTables(t *testing.T, kind, dsn string) (*orm.Table[getAuthor], *orm.Table[getArticle], string) {
	t.Helper()
	jt := ormtest.SeedJoins(t, kind, dsn)
	authors := orm.NewTable[getAuthor](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: jt.Name})
	articles := orm.NewTable[getArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: jt.Name})
	orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{Property: "author"})
	return authors, articles, jt.Name
}

// Ports: ORM/TableGetWithCustomFinderTest::testGetWithCustomFinder
// Get goes through a finder, after the options it is given, so a page
// that shows one record honours the same rules (published only) as the
// list it came from.
func TestGetWithCustomFinder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, articles, _ := getTables(t, kind, dsn)
		var finderArgs []any
		articles.AddFinder("custom", func(q *orm.Query[getArticle], args ...any) (*orm.Query[getArticle], error) {
			finderArgs = args
			return q.Where(map[string]any{"Articles.published": "Y"}), nil
		})
		ctx := context.Background()
		got, err := articles.Get(ctx, 2, orm.GetOptions{Finder: "custom", Args: []any{"x"}, Options: orm.FindOptions{Fields: []any{"id"}}})
		if err != nil {
			t.Fatal(err)
		}
		if got.ID != 2 || got.Title != "" || !reflect.DeepEqual(finderArgs, []any{"x"}) {
			t.Errorf("Get = %+v (finder args %v); want article 2 with only its id", got, finderArgs)
		}
		if _, err := articles.UpdateAll(ctx, map[string]any{"published": "N"}, map[string]any{"id": 2}); err != nil {
			t.Fatal(err)
		}
		var notFound *datasource.RecordNotFoundError
		if _, err := articles.Get(ctx, 2, orm.GetOptions{Finder: "custom"}); !errors.As(err, &notFound) {
			t.Errorf("Get of an unpublished article: err = %v; want RecordNotFoundError", err)
		}
		if _, err := articles.Get(ctx, 2, orm.GetOptions{Finder: "nope"}); !errors.Is(err, orm.ErrUnknownFinder) {
			t.Errorf("Get with an unknown finder: err = %v; want ErrUnknownFinder", err)
		}
		if _, err := articles.Get(ctx, 2, orm.GetOptions{}, orm.GetOptions{}); err == nil {
			t.Error("Get with two GetOptions succeeded")
		}
	})
}

// Ports: ORM/TableTest::testGetBackwardsCompatibility
// The options of Get contain associations as a find's do, so a view page
// loads its record with the author it shows.
func TestGetWithContainOption(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, articles, _ := getTables(t, kind, dsn)
		got, err := articles.Get(context.Background(), 1, orm.GetOptions{Options: orm.FindOptions{Contain: []string{"Authors"}}})
		if err != nil {
			t.Fatal(err)
		}
		if got.Author == nil || got.Author.ID != 1 {
			t.Errorf("Get with Contain: author = %+v; want author 1", got.Author)
		}
	})
}

// Ports: ORM/TableTest::testGetWithCache
// Get with a cache stores the entity under a key made of the connection,
// the table and the key (or the key given), so the next Get of the same
// record reads no database.
func TestGetWithCache(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, articles, name := getTables(t, kind, dsn)
		ctx := context.Background()
		engine := cache.NewArrayEngine(0)
		for _, c := range []struct {
			key     any
			cacher  datasource.QueryCacher
			wantKey string
		}{
			{1, datasource.QueryCacher{Engine: engine}, "get-" + name + "-articles-[1]"},
			{"2", datasource.QueryCacher{Engine: engine}, "get-" + name + `-articles-["2"]`},
			{3, datasource.QueryCacher{Engine: engine, Key: "custom_key"}, "custom_key"},
		} {
			got, err := articles.Get(ctx, c.key, orm.GetOptions{Options: orm.FindOptions{Fields: []any{"id"}}, Cache: &c.cacher})
			if err != nil {
				t.Fatal(err)
			}
			cached, ok, err := engine.Get(ctx, c.wantKey)
			if err != nil || !ok {
				t.Fatalf("nothing cached under %q (err %v)", c.wantKey, err)
			}
			if entities, isSlice := cached.([]getArticle); !isSlice || len(entities) != 1 || entities[0].ID != got.ID {
				t.Errorf("cached under %q: %#v; want article %d", c.wantKey, cached, got.ID)
			}
		}
		// The cached article is found again without its row.
		if _, err := articles.DeleteAll(ctx, map[string]any{"id": 1}); err != nil {
			t.Fatal(err)
		}
		got, err := articles.Get(ctx, 1, orm.GetOptions{Options: orm.FindOptions{Fields: []any{"id"}}, Cache: &datasource.QueryCacher{Engine: engine}})
		if err != nil || got.ID != 1 {
			t.Errorf("Get after the row went = %+v, %v; want the cached article 1", got, err)
		}
	})
}

// getArticleTag is the articles_tags fixture with its article.
type getArticleTag struct {
	orm.Entity
	ArticleID int
	TagID     int
	Article   *getArticle
}

// Ports: ORM/Query/SelectQueryTest::testCustomFinderInBelongsTo
// An association with a finder reads its targets only through it: once
// no article is published, no link finds its article.
func TestCustomFinderInBelongsTo(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, articles, name := getTables(t, kind, dsn)
		articles.AddFinder("published", func(q *orm.Query[getArticle], _ ...any) (*orm.Query[getArticle], error) {
			return q.Where(map[string]any{"Articles.published": "Y"}), nil
		})
		links := orm.NewTable[getArticleTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: name})
		orm.AddBelongsTo(links, "Articles", articles, orm.BelongsToConfig{Property: "article", Finder: "published"})
		ctx := context.Background()
		count := func() int {
			t.Helper()
			found, err := links.Find().Contain("Articles").All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, l := range found {
				if l.Article != nil {
					n++
				}
			}
			return n
		}
		if n := count(); n != 4 {
			t.Errorf("%d links with a published article; want 4", n)
		}
		if _, err := articles.UpdateAll(ctx, map[string]any{"published": "N"}, map[string]any{"id >": 0}); err != nil {
			t.Fatal(err)
		}
		if n := count(); n != 0 {
			t.Errorf("%d links with a published article after unpublishing; want 0", n)
		}
	})
}

// A joined contain's Finder takes the place of the association's finder
// (Association::attachTo defaults 'finder' to the association's only when
// the contain gives none), while a select-loaded contain runs both
// (SelectLoader::_buildQuery). An application that contains an
// association with another finder must see that finder's rows, not the
// intersection with the association's default scope.
func TestJoinedContainFinderReplacesAssociationFinder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, articles, name := getTables(t, kind, dsn)
		articles.AddFinder("unpublished", func(q *orm.Query[getArticle], _ ...any) (*orm.Query[getArticle], error) {
			return q.Where(map[string]any{"Articles.published": "N"}), nil
		})
		articles.AddFinder("first", func(q *orm.Query[getArticle], _ ...any) (*orm.Query[getArticle], error) {
			return q.Where(map[string]any{"Articles.id": 1}), nil
		})
		ctx := context.Background()
		count := func(strategy orm.Strategy, opts orm.ContainOptions) int {
			t.Helper()
			links := orm.NewTable[getArticleTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: name})
			orm.AddBelongsTo(links, "Articles", articles, orm.BelongsToConfig{Property: "article", Finder: "unpublished", Strategy: strategy})
			found, err := links.Find().ContainWithOptions("Articles", opts).All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, l := range found {
				if l.Article != nil {
					if l.Article.ID != 1 {
						t.Errorf("link found article %d; want only article 1", l.Article.ID)
					}
					n++
				}
			}
			return n
		}
		if n := count(orm.StrategyJoin, orm.ContainOptions{Finder: "first"}); n != 2 {
			t.Errorf("joined contain with Finder first: %d links with an article; want 2", n)
		}
		if n := count(orm.StrategyJoin, orm.ContainOptions{}); n != 0 {
			t.Errorf("joined contain without a Finder: %d links with an article; want 0 (no article is unpublished)", n)
		}
		if n := count(orm.StrategySelect, orm.ContainOptions{Finder: "first"}); n != 0 {
			t.Errorf("select contain with Finder first: %d links with an article; want 0 (both finders run)", n)
		}
	})
}
