package ormguide

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
)

func openTestDB(t *testing.T) string {
	t.Helper()
	name := "ormguide_" + t.Name()
	dsn := "sqlite:///" + filepath.Join(t.TempDir(), "ormguide.sqlite")
	cfg, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(name)
	if err := datasource.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	raw, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*database.Connection)
	ctx := context.Background()
	for _, ddl := range []string{
		`CREATE TABLE authors (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(100) NOT NULL, article_count INTEGER NOT NULL DEFAULT 0)`,
		`CREATE TABLE articles (id INTEGER PRIMARY KEY AUTOINCREMENT, author_id INTEGER NOT NULL, title VARCHAR(200) NOT NULL, published BOOLEAN NOT NULL DEFAULT 0, created DATETIME, modified DATETIME)`,
		`CREATE TABLE tags (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(60) NOT NULL)`,
		`CREATE TABLE articles_tags (article_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (article_id, tag_id))`,
		`CREATE TABLE categories (id INTEGER PRIMARY KEY AUTOINCREMENT, parent_id INTEGER, lft INTEGER NOT NULL DEFAULT 0, rght INTEGER NOT NULL DEFAULT 0, name VARCHAR(100) NOT NULL)`,
	} {
		if _, err := conn.Execute(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	return name
}

func TestORMGuideSamples(t *testing.T) {
	ctx := context.Background()
	connName := openTestDB(t)
	authors, articles, tags, categories := NewTables(connName)

	author := &Author{Name: "Ada"}
	if _, err := authors.Save(ctx, author); err != nil {
		t.Fatal(err)
	}
	tag := &Tag{Name: "go"}
	if _, err := tags.Save(ctx, tag); err != nil {
		t.Fatal(err)
	}

	art, err := CreateArticle(ctx, articles, map[string]any{
		"author_id": author.ID,
		"title":     "Hello ORM",
		"published": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if art.Created.IsZero() {
		t.Fatal("expected TimestampBehavior to populate Created")
	}

	if err := LinkTag(ctx, articles, art, tag); err != nil {
		t.Fatal(err)
	}

	gotAuthor, err := authors.Get(ctx, author.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotAuthor.ArticleCount != 1 {
		t.Fatalf("CounterCache article_count = %d, want 1", gotAuthor.ArticleCount)
	}

	list, err := PublishedWithAuthor(ctx, articles)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Author == nil || list[0].Author.Name != "Ada" || len(list[0].Tags) != 1 {
		t.Fatalf("PublishedWithAuthor = %+v", list)
	}

	root := &Category{Name: "Books"}
	if _, err := categories.Save(ctx, root); err != nil {
		t.Fatal(err)
	}
	child := &Category{Name: "Go", ParentID: &root.ID}
	if _, err := categories.Save(ctx, child); err != nil {
		t.Fatal(err)
	}
	names, err := ChildNames(ctx, categories, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(names, []string{"Go"}) {
		t.Fatalf("ChildNames = %v, want [Go]", names)
	}
}
