package querytest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// cacheCopyTables are articles with their tags through articles_tags,
// whose links the tags carry as _joinData.
func cacheCopyTables(t *testing.T, kind, dsn string) *orm.Table[ormtest.FcArticle] {
	t.Helper()
	jt := ormtest.SeedJoins(t, kind, dsn)
	articles := orm.NewTable[ormtest.FcArticle](orm.TableConfig{Alias: "Articles", Connection: jt.Name})
	tags := orm.NewTable[ormtest.FcTag](orm.TableConfig{Alias: "Tags", Connection: jt.Name})
	links := orm.NewTable[ormtest.FcLink](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: jt.Name})
	orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id", Through: links})
	return articles
}

// spoil changes an article the way a request handling it might: a
// patch, validation errors, and edits to its tags and their links.
func spoil(t *testing.T, articles *orm.Table[ormtest.FcArticle], a *ormtest.FcArticle) {
	t.Helper()
	if err := articles.PatchEntity(t.Context(), a, map[string]any{"title": "patched"}); err != nil {
		t.Fatal(err)
	}
	a.SetFieldErrors("title", validation.FieldErrors{{Rule: "custom", Message: "bad"}}, true)
	a.Tags[0].Name = "renamed"
	a.Tags[0].JoinData.TagID = 42
	a.Tags[0].SetDirty("name", true)
	a.Tags = append(a.Tags[:1], ormtest.FcTag{ID: 9})
}

// pristine reports what differs between a from the cache and article 1
// as the database has it.
func pristine(t *testing.T, label string, a ormtest.FcArticle) {
	t.Helper()
	if a.Title != "First Article" || a.IsDirty("title") || a.HasErrors() {
		t.Errorf("%s: article %q dirty %v errors %v, want it as read", label, a.Title, a.Dirty(), a.Errors())
	}
	if len(a.Tags) != 2 || a.Tags[0].Name != "tag1" || a.Tags[0].IsDirty("name") || a.Tags[1].ID != 2 {
		t.Fatalf("%s: tags %+v, want tag1 and tag2 as read", label, a.Tags)
	}
	if jd := a.Tags[0].JoinData; jd == nil || jd.TagID != 1 {
		t.Errorf("%s: _joinData %+v, want tag_id 1", label, jd)
	}
}

// A cached result is copied on the way into the cache and on every hit:
// a request that patches the entities it got (and fails validation)
// must not change what the next request reads from the same key, down
// to the associated entities, their _joinData and the entity state. PHP
// caches serialise, so a hit is always a fresh object graph.
func TestCachedResultIsNeverShared(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles := cacheCopyTables(t, kind, dsn)
		ctx := t.Context()
		engine := cache.NewArrayEngine(0)
		cacher := &datasource.QueryCacher{Key: "articles", Engine: engine}
		find := func() []ormtest.FcArticle {
			t.Helper()
			out, err := articles.Find().Contain("Tags").OrderByAsc("Articles.id").Cache(cacher).All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		missed := find()
		spoil(t, articles, &missed[0])
		hit := find()
		pristine(t, "after spoiling the stored result", hit[0])
		spoil(t, articles, &hit[0])
		pristine(t, "after spoiling a hit", find()[0])

		// First hands out the first of a copy as well.
		first, err := articles.Find().Contain("Tags").Cache(cacher).First(ctx)
		if err != nil || first == nil {
			t.Fatalf("first: %v %v", first, err)
		}
		spoil(t, articles, first)
		pristine(t, "after spoiling First's entity", find()[0])

		// AllRows: the rows and the rows nested in them.
		rowsCacher := &datasource.QueryCacher{Key: "rows", Engine: engine}
		rows := func() []map[string]any {
			t.Helper()
			out, err := articles.Find().Contain("Tags").OrderByAsc("Articles.id").Cache(rowsCacher).AllRows(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		r := rows()
		r[0]["title"] = "patched"
		r[0]["tags"].([]map[string]any)[0]["name"] = "renamed"
		again := rows()
		if again[0]["title"] != "First Article" || again[0]["tags"].([]map[string]any)[0]["name"] != "tag1" {
			t.Errorf("cached rows changed with the caller's copy: %v", again[0])
		}

		// Table.Get with a cache, under its default key.
		get := func() *ormtest.FcArticle {
			t.Helper()
			e, err := articles.Get(ctx, 1, orm.GetOptions{Cache: &datasource.QueryCacher{Engine: engine}})
			if err != nil {
				t.Fatal(err)
			}
			return e
		}
		e := get()
		if err := articles.PatchEntity(ctx, e, map[string]any{"title": "patched"}); err != nil {
			t.Fatal(err)
		}
		if again := get(); again.Title != "First Article" || again.IsDirty("title") {
			t.Errorf("Get from the cache: %q dirty %v, want it as read", again.Title, again.Dirty())
		}
	})
}

// Two requests reading the same cached key and patching what they got
// at once must not race: with one shared entity this is a concurrent map
// write that kills the process (the race test gate runs this).
func TestCachedResultConcurrentPatch(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles := cacheCopyTables(t, kind, dsn)
		ctx := t.Context()
		cacher := &datasource.QueryCacher{Key: "articles", Engine: cache.NewArrayEngine(0)}
		if _, err := articles.Find().Contain("Tags").Cache(cacher).All(ctx); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for i := range 8 {
			wg.Go(func() {
				list, err := articles.Find().Contain("Tags").Cache(cacher).All(ctx)
				if err != nil {
					errs <- err
					return
				}
				for j := range list {
					if err := articles.PatchEntity(ctx, &list[j], map[string]any{"title": i}); err != nil {
						errs <- err
						return
					}
					list[j].SetFieldErrors("body", validation.FieldErrors{{Rule: "r", Message: "m"}}, false)
					for k := range list[j].Tags {
						list[j].Tags[k].SetDirty("name", true)
					}
				}
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Error(err)
		}
	})
}

// failingEngine is a cache engine that reads nothing and cannot write.
type failingEngine struct{ cache.Engine }

var errCacheDown = errors.New("cache down")

func (failingEngine) Set(context.Context, string, any, time.Duration) error { return errCacheDown }

// A cache that cannot store the result does not cost the request the
// rows it read: PHP ignores what QueryCacher::store reports, and the
// next query simply reads the database again.
func TestCacheStoreFailureKeepsResult(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles := cacheCopyTables(t, kind, dsn)
		ctx := t.Context()
		cacher := &datasource.QueryCacher{Key: "k", Engine: failingEngine{cache.NewArrayEngine(0)}}
		list, err := articles.Find().OrderByAsc("id").Cache(cacher).All(ctx)
		if err != nil || len(list) != 3 {
			t.Errorf("All with a failing cache write: %d articles, %v; want 3 and no error", len(list), err)
		}
		rows, err := articles.Find().Cache(cacher).AllRows(ctx)
		if err != nil || len(rows) != 3 {
			t.Errorf("AllRows with a failing cache write: %d rows, %v; want 3 and no error", len(rows), err)
		}
	})
}
