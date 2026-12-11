package model

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	migration "github.com/gocake-dev/gocake/migrations"

	blogmigrations "github.com/gocake-dev/gocake/examples/blog/config/migrations"
)

// migrated makes dsn the default connection and migrates the blog's
// schema into it, returning the articles table and a user to own articles.
func migrated(t *testing.T, dsn string) (*ArticlesTable, int) {
	t.Helper()
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop("default")
	if err := datasource.SetConfig("default", config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop("default") })
	c, err := datasource.Get("default")
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	adapter, err := migration.NewAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := adapter.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	if err := migration.NewManager(adapter, blogmigrations.Source(), io).Migrate(ctx, migration.MigrateOptions{}); err != nil {
		t.Fatalf("migrate: %v\n%s", err, out.Output())
	}
	if _, err := conn.Execute(ctx, "INSERT INTO users (email, password) VALUES ('a@example.com', 'x')"); err != nil {
		t.Fatal(err)
	}
	return NewArticlesTable(NewTagsTable()), 1
}

// newArticle patches a new article from form data, as the Add action does.
func newArticle(t *testing.T, articles *ArticlesTable, userID int, data map[string]any) *Article {
	t.Helper()
	a := &Article{}
	if err := articles.PatchEntity(context.Background(), a, data); err != nil {
		t.Fatal(err)
	}
	a.UserID = userID
	return a
}

// tagList returns n distinct tag titles joined as a tag string.
func tagList(n int) string {
	titles := make([]string, n)
	for i := range titles {
		titles[i] = fmt.Sprintf("tag%d", i)
	}
	return strings.Join(titles, ", ")
}

// The tag string is one form field, so the request limits do not bound
// how many tags it names or how long they are. More than MaxTags tags, or
// a tag longer than the title column, is a validation error on the field
// (not a 500 from the database, nor an unbounded IN list); repeated tags
// count once, and the check stops at the first tag over the limit.
func TestTagStringLimits(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		articles, userID := migrated(t, dsn)
		ctx := context.Background()
		data := func(tags string) map[string]any {
			return map[string]any{"title": "An article about tags", "body": "Some body text.", "tag_string": tags}
		}

		a := newArticle(t, articles, userID, data(tagList(MaxTags+1)))
		if errs := a.FieldErrors("tag_string"); len(errs) != 1 || errs[0].Message != "An article can have at most 20 tags." {
			t.Errorf("%d tags: errors %v", MaxTags+1, errs)
		}
		if saved, err := articles.Save(ctx, a); saved || err != nil {
			t.Errorf("saving %d tags: %v, %v", MaxTags+1, saved, err)
		}

		huge := strings.Repeat("x,", 1_000_000)
		if a := newArticle(t, articles, userID, data(huge+tagList(MaxTags+1))); len(a.FieldErrors("tag_string")) != 1 {
			t.Errorf("huge tag string: errors %v", a.FieldErrors("tag_string"))
		}

		long := strings.Repeat("é", tagTitleLength+1)
		a = newArticle(t, articles, userID, data("go, "+long))
		if errs := a.FieldErrors("tag_string"); len(errs) != 1 || errs[0].Message != "A tag can be at most 191 characters long." {
			t.Errorf("long tag: errors %v", errs)
		}

		// MaxTags tags, each repeated, and one of the longest allowed.
		tags := tagList(MaxTags-1) + ", " + tagList(MaxTags-1) + ", " + long[:len(long)-len("é")]
		a = newArticle(t, articles, userID, data(tags))
		if a.HasErrors() {
			t.Fatalf("%d tags: errors %v", MaxTags, a.Errors())
		}
		if saved, err := articles.Save(ctx, a); !saved || err != nil {
			t.Fatalf("saving %d tags: %v, %v", MaxTags, saved, err)
		}
		got, err := articles.Find().Contain("Tags").Where(map[string]any{"Articles.id": a.ID}).FirstOrFail(ctx)
		if err != nil || len(got.Tags) != MaxTags {
			t.Errorf("saved article has %d tags, %v; want %d", len(got.Tags), err, MaxTags)
		}
	})
}

// A save that skips validation cannot slip past the limit either: the
// tags are built in beforeSave, which refuses more than MaxTags.
func TestBuildTagsRefusesTooManyTags(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		articles, _ := migrated(t, dsn)
		if _, err := articles.buildTags(context.Background(), tagList(MaxTags+1)); err == nil {
			t.Error("buildTags accepted too many tags")
		}
		tags, err := articles.buildTags(context.Background(), " go , web,go,, ")
		if err != nil || len(tags) != 2 || tags[0].Title != "go" || tags[1].Title != "web" {
			t.Errorf("buildTags = %+v, %v", tags, err)
		}
	})
}

// Tags that differ only in case are two tags on every database, as the
// exact comparison in buildTags assumes; with a case-insensitive
// collation the second insert would break the unique index (a 500).
func TestTagsDifferingInCase(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		articles, userID := migrated(t, dsn)
		ctx := context.Background()
		for i, tags := range []string{"go", "GO, go, Go"} {
			a := newArticle(t, articles, userID, map[string]any{"title": fmt.Sprintf("Case article %d", i), "body": "Some body text.", "tag_string": tags})
			if saved, err := articles.Save(ctx, a); !saved || err != nil {
				t.Fatalf("save %q: %v, %v", tags, saved, err)
			}
		}
		n, err := articles.Tags.Find().Count(ctx)
		if err != nil || n != 3 {
			t.Errorf("%d tags, %v; want 3", n, err)
		}
	})
}

// Articles with the same title get "slug", "slug-2", "slug-3", ...: the
// free slug is found from one query of the similar slugs, and the suffix
// still fits the column when the title fills it.
func TestUniqueSlug(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		articles, userID := migrated(t, dsn)
		ctx := context.Background()
		save := func(title string) string {
			t.Helper()
			a := newArticle(t, articles, userID, map[string]any{"title": title, "body": "Some body text."})
			if saved, err := articles.Save(ctx, a); !saved || err != nil {
				t.Fatalf("save %q: %v, %v %v", title, saved, err, a.Errors())
			}
			return a.Slug
		}
		for i, want := range []string{"same-title", "same-title-2", "same-title-3"} {
			if got := save("Same Title"); got != want {
				t.Errorf("article %d: slug %q, want %q", i+1, got, want)
			}
		}
		if got := save("Same Title Again"); got != "same-title-again" {
			t.Errorf("slug %q, want same-title-again", got)
		}

		long := strings.Repeat("a", 250)
		first, second := save(long), save(long)
		if first != strings.Repeat("a", slugLength) || second != strings.Repeat("a", slugLength-2)+"-2" {
			t.Errorf("long slugs %q, %q", first, second)
		}
	})
}
