package behaviortest

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

type raceInitBehavior struct {
	inits atomic.Int32
}

func (b *raceInitBehavior) InitializeBehavior(_ orm.AnyTable) error {
	b.inits.Add(1)
	time.Sleep(10 * time.Millisecond)
	return nil
}

type noopBehavior struct{}

func (*noopBehavior) BeforeSave(context.Context, *event.Event, any, bool) error { return nil }

func TestCounterCacheBehaviorUninitializedSetReturnsError(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "title VARCHAR(50)", "posts")
		posts := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name})

		// Put CounterCacheBehavior in via Set (does not call InitializeBehavior).
		cc := &orm.CounterCacheBehavior{
			Counters: map[string][]orm.Counter{"Users": {{Field: "post_count"}}},
		}
		if err := posts.Behaviors().Set("CounterCache", cc); err != nil {
			t.Fatalf("Set failed: %v", err)
		}
		_, err := posts.Save(ctx, &ormtest.Post{Title: "Hello"})
		if !errors.Is(err, orm.ErrCounterCache) {
			t.Fatalf("Save with uninitialized CounterCacheBehavior = %v; want ErrCounterCache", err)
		}
		if err := cc.UpdateCounterCache(ctx, "", 10, 0); !errors.Is(err, orm.ErrCounterCache) {
			t.Fatalf("UpdateCounterCache with uninitialized behavior = %v; want ErrCounterCache", err)
		}
	})
}

func TestBehaviorRegistrySetDropsPluginPrefix(t *testing.T) {
	table := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts", Table: "posts"})
	b := &noopBehavior{}
	if err := table.Behaviors().Set("MyPlugin.Noop", b); err != nil {
		t.Fatalf("Set with plugin prefix failed: %v", err)
	}
	got, ok := table.Behaviors().Get("Noop")
	if !ok || got != b {
		t.Fatalf("Get(\"Noop\") = %v, %v; want %v, true", got, ok, b)
	}
	if table.Behaviors().Has("MyPlugin.Noop") {
		t.Error("plugin prefix should not be stored in registry key")
	}
}

func TestBehaviorRegistryConcurrentLoadInitializesOnce(t *testing.T) {
	table := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts", Table: "posts"})
	b := &raceInitBehavior{}

	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			errs[idx] = table.Behaviors().Load("Slow", b)
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("goroutine %d Load error = %v", i, err)
		}
	}
	if got := b.inits.Load(); got != 1 {
		t.Errorf("InitializeBehavior called %d times, want 1", got)
	}
}

func TestTableLocatorConcurrentFirstGetBuildsOnce(t *testing.T) {
	l := orm.NewTableLocator()
	var builds atomic.Int32
	l.SetFallback(func(_ *orm.TableLocator, cfg orm.TableConfig) (datasource.Repository, error) {
		builds.Add(1)
		time.Sleep(10 * time.Millisecond)
		return orm.NewTable[ormtest.Post](cfg), nil
	})

	const n = 8
	var wg sync.WaitGroup
	repos := make([]datasource.Repository, n)
	errs := make([]error, n)
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			repos[idx], errs[idx] = l.Get("DynamicPosts")
		}(i)
	}
	close(start)
	wg.Wait()

	if got := builds.Load(); got != 1 {
		t.Fatalf("fallback builder called %d times, want 1", got)
	}
	first := repos[0]
	if first == nil {
		t.Fatalf("first Get returned nil, err=%v", errs[0])
	}
	for i := range n {
		if errs[i] != nil {
			t.Errorf("goroutine %d err = %v", i, errs[i])
		}
		if repos[i] != first {
			t.Errorf("goroutine %d got different table instance", i)
		}
	}
	generics := l.GenericInstances()
	if generics["DynamicPosts"] != first {
		t.Errorf("GenericInstances[DynamicPosts] = %p, want %p", generics["DynamicPosts"], first)
	}
}

func TestTableContainerConcurrentAccess(t *testing.T) {
	c := &orm.TableContainer{}
	const n = 8
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_ = c.Has("NonexistentTable")
			_, _ = c.Get(context.Background(), "NonexistentTable")
		}()
	}
	close(start)
	wg.Wait()
}

func TestCounterCacheFinderArgsAndTableFinder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "username VARCHAR(50), published_count INTEGER DEFAULT 0", "cc_users")
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		if _, err := conn.Execute(ctx, "CREATE TABLE cc_articles (id "+pk+", user_id INTEGER, status VARCHAR(20))"); err != nil {
			t.Fatal(err)
		}

		type ccUser struct {
			orm.Entity
			ID             int
			Username       string
			PublishedCount int
		}
		type ccArticle struct {
			orm.Entity
			ID     int
			UserID int
			Status string
			User   *ccUser
		}

		users := orm.NewTable[ccUser](orm.TableConfig{Alias: "CcUsers", Table: "cc_users", Connection: name})
		articles := orm.NewTable[ccArticle](orm.TableConfig{Alias: "CcArticles", Table: "cc_articles", Connection: name})
		orm.AddBelongsTo(articles, "CcUsers", users, orm.BelongsToConfig{ForeignKey: []string{"user_id"}, Property: "user"})

		// Register a table finder (Table.AddFinder) that takes an argument via Counter.FinderArgs.
		articles.AddFinder("byStatus", func(q *orm.Query[ccArticle], args ...any) (*orm.Query[ccArticle], error) {
			return q.Where(map[string]any{"status": args[0]}), nil
		})
		articles.AddBehavior("CounterCache", &orm.CounterCacheBehavior{
			Counters: map[string][]orm.Counter{
				"CcUsers": {{
					Field:      "published_count",
					Finder:     "byStatus",
					FinderArgs: []any{"live"},
				}},
			},
		})

		u := &ccUser{Username: "alice"}
		if ok, err := users.Save(ctx, u); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if ok, err := articles.Save(ctx, &ccArticle{UserID: u.ID, Status: "draft"}); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if ok, err := articles.Save(ctx, &ccArticle{UserID: u.ID, Status: "live"}); err != nil || !ok {
			t.Fatal(ok, err)
		}
		got, err := users.Get(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.PublishedCount != 1 {
			t.Errorf("PublishedCount = %d, want 1", got.PublishedCount)
		}
	})
}
