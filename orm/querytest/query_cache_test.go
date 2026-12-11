package querytest

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/collection"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Query/SelectQueryTest::testFormatResultsBelongsToMany
// The junction table's Model.beforeFind formats the junction rows a
// belongsToMany contain reads, so what an application adds to every
// junction row (a computed field) is there when the rows come in as
// _joinData; its conditions narrow the links too.
func TestFormatResultsBelongsToMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		ctx := t.Context()
		articles := orm.NewTable[ormtest.FcArticle](orm.TableConfig{Alias: "Articles", Connection: jt.Name})
		tags := orm.NewTable[ormtest.FcTag](orm.TableConfig{Alias: "Tags", Connection: jt.Name})
		links := orm.NewTable[ormtest.FcLink](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: jt.Name})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id", Through: links})
		var primaries []bool
		links.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.FcLink], primary bool) error {
			primaries = append(primaries, primary)
			q.FormatResults(func(list []ormtest.FcLink, _ orm.AnyQuery) []ormtest.FcLink {
				for i := range list {
					list[i].BeforeFind = true
				}
				return list
			}, orm.FormatAppend)
			return nil
		})

		results, err := articles.Find().Contain("Tags").OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(primaries) != 1 || primaries[0] {
			t.Fatalf("junction beforeFind fired with primary %v, want once with false", primaries)
		}
		first := results[0]
		if len(first.Tags) != 2 {
			t.Fatalf("first article has %d tags, want 2", len(first.Tags))
		}
		for i, want := range []map[string]any{
			{"id": 1, "name": "tag1", "_joinData": map[string]any{"article_id": 1, "tag_id": 1, "before_find": true}},
			{"id": 2, "name": "tag2", "_joinData": map[string]any{"article_id": 1, "tag_id": 2, "before_find": true}},
		} {
			got := orm.ToArray(&first.Tags[i])
			jd, _ := got["_joinData"].(map[string]any)
			wantJD := want["_joinData"].(map[string]any)
			if got["id"] != want["id"] || got["name"] != want["name"] || !maps.Equal(jd, wantJD) {
				t.Errorf("tag %d = %v, want %v", i, got, want)
			}
		}

		// A condition the listener adds goes to the junction's join.
		links2 := orm.NewTable[ormtest.FcLink](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: jt.Name})
		articles2 := orm.NewTable[ormtest.FcArticle](orm.TableConfig{Alias: "Articles", Connection: jt.Name})
		orm.AddBelongsToMany(articles2, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id", Through: links2})
		links2.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.FcLink], _ bool) error {
			q.Where(map[string]any{"ArticlesTags.tag_id": 1})
			return nil
		})
		filtered, err := articles2.Find().Contain("Tags").OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range filtered {
			for _, tag := range a.Tags {
				if tag.ID != 1 {
					t.Errorf("article %d has tag %d through the filtered junction", a.ID, tag.ID)
				}
			}
		}
		if len(filtered[0].Tags) != 1 || len(filtered[1].Tags) != 1 || len(filtered[2].Tags) != 0 {
			t.Errorf("tags per article %d %d %d, want 1 1 0", len(filtered[0].Tags), len(filtered[1].Tags), len(filtered[2].Tags))
		}
	})
}

// spyEngine is a cache engine counting its reads and writes.
type spyEngine struct {
	cache.Engine
	gets, sets []string
}

func (s *spyEngine) Get(ctx context.Context, key string) (any, bool, error) {
	s.gets = append(s.gets, key)
	return s.Engine.Get(ctx, key)
}

func (s *spyEngine) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	s.sets = append(s.sets, key)
	return s.Engine.Set(ctx, key, value, ttl)
}

// Ports: ORM/Query/SelectQueryTest::testCacheReadIntegration
// A query whose result is in its cache returns it without asking the
// database: the cache is what keeps a busy page from running the same
// query on every request.
func TestCacheReadIntegration(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		ctx := t.Context()
		engine := &spyEngine{Engine: cache.NewArrayEngine(0)}
		cached := []ormtest.JoinArticle{{ID: 99, Title: "from the cache"}}
		if err := engine.Engine.Set(ctx, "my_key", cached, 0); err != nil {
			t.Fatal(err)
		}
		fired := false
		jt.Articles.OnBeforeFind(func(context.Context, *event.Event, *orm.Query[ormtest.JoinArticle], bool) error {
			fired = true
			return nil
		})
		q := jt.Articles.Find().Cache(&datasource.QueryCacher{Key: "my_key", Engine: engine}).Where(map[string]any{"id": 1})
		results, err := q.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 1 || results[0].ID != 99 || results[0].Title != "from the cache" {
			t.Fatalf("results %+v, want the cached article", results)
		}
		if &results[0] == &cached[0] {
			t.Error("the query returned the cached slice itself, not a copy")
		}
		if fired {
			t.Error("Model.beforeFind fired for a cached result")
		}
		if len(engine.gets) != 1 || engine.gets[0] != "my_key" || len(engine.sets) != 0 {
			t.Errorf("cache gets %v sets %v, want one get of my_key and no set", engine.gets, engine.sets)
		}

		// A value of another type under the key is an error, not a result.
		if err := engine.Engine.Set(ctx, "wrong", "text", 0); err != nil {
			t.Fatal(err)
		}
		_, err = jt.Articles.Find().Cache(&datasource.QueryCacher{Key: "wrong", Engine: engine}).All(ctx)
		if err == nil {
			t.Error("a string cached for a query of articles gave no error")
		}
		// Cache(nil) turns the cache off again.
		fresh, err := jt.Articles.Find().Cache(&datasource.QueryCacher{Key: "my_key", Engine: engine}).Cache(nil).Where(map[string]any{"id": 1}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(fresh) != 1 || fresh[0].ID != 1 {
			t.Errorf("uncached query read %+v, want article 1", fresh)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testCacheWriteIntegration
// A query that misses its cache reads the database and stores what it
// read under the key, so the next request finds it there.
func TestCacheWriteIntegration(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		ctx := t.Context()
		engine := &spyEngine{Engine: cache.NewArrayEngine(0)}
		results, err := jt.Articles.Find().Select("id", "title").
			Cache(&datasource.QueryCacher{Key: "my_key", Engine: engine}).
			Where(map[string]any{"id": 1}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(engine.gets) != 1 || len(engine.sets) != 1 || engine.sets[0] != "my_key" {
			t.Fatalf("cache gets %v sets %v, want one of each for my_key", engine.gets, engine.sets)
		}
		stored, ok, err := engine.Engine.Get(ctx, "my_key")
		if err != nil || !ok {
			t.Fatalf("my_key not stored: %v", err)
		}
		rows, isSlice := stored.([]ormtest.JoinArticle)
		if !isSlice || len(rows) != 1 || rows[0].ID != 1 || rows[0].Title != results[0].Title {
			t.Errorf("stored %#v, want the []joinArticle All returned", stored)
		} else if &rows[0] == &results[0] {
			t.Error("the cache stored the slice All returned, not a copy")
		}

		// AllRows caches its rows the same way.
		rowsEngine := &spyEngine{Engine: cache.NewArrayEngine(0)}
		cacher := &datasource.QueryCacher{Key: "rows", Engine: rowsEngine}
		first, err := jt.Articles.Find().Select("id", "title").Where(map[string]any{"id": 1}).Cache(cacher).AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		again, err := jt.Articles.Find().Cache(cacher).AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(again) != 1 || again[0]["id"] != first[0]["id"] || len(rowsEngine.sets) != 1 || len(rowsEngine.gets) != 2 {
			t.Errorf("rows %v (gets %v sets %v), want the first query's one row from the cache", again, rowsEngine.gets, rowsEngine.sets)
		}

		// A cache that fails to answer fails the query.
		broken := &datasource.QueryCacher{Key: "k", Config: "no_such_cache"}
		if _, err := jt.Articles.Find().Cache(broken).All(ctx); !errors.Is(err, cache.ErrMissingConfig) {
			t.Errorf("unknown cache config: %v, want ErrMissingConfig", err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testCacheIntegrationWithFormatResults
// The cache holds the formatted result, and a query reshaping it reads
// the same shape from the cache as from the database: a second query
// with the same key and no SQL of its own gets what the first built.
func TestCacheIntegrationWithFormatResults(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		ctx := t.Context()
		engine := cache.NewArrayEngine(0)
		titles := func(c collection.Collection[int, ormtest.JoinArticle], _ orm.AnyQuery) (collection.Collection[int, string], error) {
			return collection.Combine(c, func(a ormtest.JoinArticle, _ int) int { return a.ID }, func(a ormtest.JoinArticle, _ int) string { return a.Title })
		}
		q := jt.Articles.Find().Select("id", "title").OrderByAsc("id").
			Cache(&datasource.QueryCacher{Key: "my_key", Engine: engine})
		expected, err := orm.Reshape(q, titles).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		results, err := orm.Reshape(jt.Articles.Find().Cache(&datasource.QueryCacher{Key: "my_key", Engine: engine}), titles).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := map[int]string{1: "First Article", 2: "Second Article", 3: "Third Article"}
		if !maps.Equal(expected.ToMap(), want) || !maps.Equal(results.ToMap(), want) {
			t.Errorf("first %v, cached %v, want %v", expected.ToMap(), results.ToMap(), want)
		}
	})
}
