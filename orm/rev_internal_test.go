package orm

import (
	"context"
	"fmt"
	"math"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
)

func TestKeyOfNumericValueEquality(t *testing.T) {
	want := "1000000"
	for _, v := range []any{
		int(1000000),
		int64(1000000),
		uint64(1000000),
		float64(1e6),
		float32(1e6),
	} {
		if got := keyOf(v); got != want {
			t.Errorf("keyOf(%T(%v)) = %q, want %q", v, v, got, want)
		}
	}
	if got := keyOf(math.Copysign(0, -1)); got != "0" {
		t.Errorf("keyOf(-0.0) = %q, want 0", got)
	}
	bigU := uint64(math.MaxUint64)
	if got := keyOf(bigU); got != "18446744073709551615" {
		t.Errorf("keyOf(MaxUint64) = %q", got)
	}
	if got := keyOf(float64(1.25)); got != "1.25" {
		t.Errorf("keyOf(1.25) = %q, want 1.25", got)
	}
}

func TestDeepCopySelfReferencingSlice(t *testing.T) {
	s := make([]any, 2)
	s[0] = "head"
	s[1] = s

	cp := deepCopy(s)
	if len(cp) != 2 || cp[0] != "head" {
		t.Fatalf("copy = %#v", cp)
	}
	self, ok := cp[1].([]any)
	if !ok {
		t.Fatalf("cp[1] type = %T, want []any", cp[1])
	}
	if &self[0] != &cp[0] {
		t.Error("cycle in copied slice was not preserved")
	}
	if &cp[0] == &s[0] {
		t.Error("copied slice shares backing array with original")
	}
	cp[0] = "changed"
	if s[0] != "head" {
		t.Errorf("mutating copy changed original: %v", s[0])
	}
}

func TestChunkedLoadByIDsAndEagerContain(t *testing.T) {
	prev := maxBindParams
	maxBindParams = 2
	t.Cleanup(func() { maxBindParams = prev })

	type chunkTag struct {
		Entity
		ID   int
		Name string
	}
	type chunkProfile struct {
		Entity
		ID       int
		AuthorID int
		Bio      string
	}
	type chunkArticle struct {
		Entity
		ID       int
		AuthorID int
		Title    string
		Tags     []chunkTag
	}
	type chunkAuthor struct {
		Entity
		ID       int
		Name     string
		Profile  *chunkProfile
		Articles []chunkArticle
	}

	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		connName := fmt.Sprintf("rev_chunk_%s_%p", kind, t)
		cfg, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if err := datasource.SetConfig(connName, cfg); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(connName) })
		c, err := datasource.Get(connName)
		if err != nil {
			t.Fatal(err)
		}
		conn := c.(*database.Connection)

		for _, ddl := range []string{
			"CREATE TABLE authors (id INTEGER PRIMARY KEY, name VARCHAR(50))",
			"CREATE TABLE profiles (id INTEGER PRIMARY KEY, author_id INTEGER, bio VARCHAR(50))",
			"CREATE TABLE articles (id INTEGER PRIMARY KEY, author_id INTEGER, title VARCHAR(50))",
			"CREATE TABLE tags (id INTEGER PRIMARY KEY, name VARCHAR(50))",
			"CREATE TABLE articles_tags (article_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (article_id, tag_id))",
		} {
			if _, err := conn.Execute(ctx, ddl); err != nil {
				t.Fatal(err)
			}
		}
		for i := 1; i <= 5; i++ {
			if _, err := conn.InsertQuery("authors").Insert("id", "name").Values(map[string]any{"id": i, "name": fmt.Sprintf("A%d", i)}).Execute(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.InsertQuery("profiles").Insert("id", "author_id", "bio").Values(map[string]any{"id": i, "author_id": i, "bio": fmt.Sprintf("Bio%d", i)}).Execute(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.InsertQuery("articles").Insert("id", "author_id", "title").Values(map[string]any{"id": i, "author_id": i, "title": fmt.Sprintf("Art%d", i)}).Execute(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.InsertQuery("tags").Insert("id", "name").Values(map[string]any{"id": i, "name": fmt.Sprintf("Tag%d", i)}).Execute(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.InsertQuery("articles_tags").Insert("article_id", "tag_id").Values(map[string]any{"article_id": i, "tag_id": i}).Execute(ctx); err != nil {
				t.Fatal(err)
			}
		}

		authors := NewTable[chunkAuthor](TableConfig{Alias: "Authors", Table: "authors", Connection: connName})
		profiles := NewTable[chunkProfile](TableConfig{Alias: "Profiles", Table: "profiles", Connection: connName})
		articles := NewTable[chunkArticle](TableConfig{Alias: "Articles", Table: "articles", Connection: connName})
		tags := NewTable[chunkTag](TableConfig{Alias: "Tags", Table: "tags", Connection: connName})
		AddHasOne(authors, "Profiles", profiles, HasOneConfig{Property: "profile", ForeignKey: []string{"author_id"}, Strategy: StrategySelect})
		AddHasMany(authors, "Articles", articles, HasManyConfig{Property: "articles", ForeignKey: []string{"author_id"}})
		AddBelongsToMany(articles, "Tags", tags, BelongsToManyConfig{Property: "tags", JoinTable: "articles_tags", ForeignKey: "article_id", TargetForeignKey: "tag_id"})

		// _ids with 5 IDs exceeds maxBindParams=2 -> chunked into 3 queries.
		art, err := articles.NewEntity(ctx, map[string]any{
			"title": "Tagged",
			"tags":  map[string]any{"_ids": []any{1, 2, 3, 4, 5}},
		})
		if err != nil {
			t.Fatalf("NewEntity with 5 _ids failed: %v", err)
		}
		if len(art.Tags) != 5 {
			t.Fatalf("loaded %d tags from _ids, want 5", len(art.Tags))
		}

		// Eager loading across HasOne(select), HasMany, BelongsToMany with 5 keys (> maxBindParams=2).
		got, err := authors.Find().Contain("Profiles", "Articles.Tags").OrderByAsc("Authors.id").All(ctx)
		if err != nil {
			t.Fatalf("Contain with chunked keys failed: %v", err)
		}
		if len(got) != 5 {
			t.Fatalf("authors = %d, want 5", len(got))
		}
		for i, a := range got {
			if a.Profile == nil || a.Profile.Bio != fmt.Sprintf("Bio%d", i+1) {
				t.Errorf("author %d profile = %+v", i+1, a.Profile)
			}
			if len(a.Articles) != 1 || len(a.Articles[0].Tags) != 1 || a.Articles[0].Tags[0].Name != fmt.Sprintf("Tag%d", i+1) {
				t.Errorf("author %d articles/tags = %+v", i+1, a.Articles)
			}
		}
	})
}

func TestColumnTypesDoesNotUndoSetSchema(t *testing.T) {
	type item struct {
		Entity
		ID   int
		Code string
	}
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		connName := fmt.Sprintf("rev_ct_%s_%p", kind, t)
		cfg, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if err := datasource.SetConfig(connName, cfg); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(connName) })
		c, err := datasource.Get(connName)
		if err != nil {
			t.Fatal(err)
		}
		conn := c.(*database.Connection)
		if _, err := conn.Execute(ctx, "CREATE TABLE items (id INTEGER PRIMARY KEY, code VARCHAR(50))"); err != nil {
			t.Fatal(err)
		}
		tbl := NewTable[item](TableConfig{Alias: "Items", Table: "items", Connection: connName})
		ct1, err := tbl.columnTypes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ct1.types["code"].Name() != "string" {
			t.Fatalf("initial type = %s, want string", ct1.types["code"].Name())
		}

		// Replace schema via SetSchema: Columns and columnTypes must agree.
		custom := schema.NewTableSchema("items",
			schema.Column{Name: "id", Type: "integer"},
			schema.Column{Name: "code", Type: "uuid"},
		)
		if err := tbl.SetSchema(custom); err != nil {
			t.Fatal(err)
		}
		cols, err := tbl.Columns(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(cols) != 2 || cols[1].Type != "uuid" {
			t.Fatalf("Columns after SetSchema = %+v", cols)
		}
		ct2, err := tbl.columnTypes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ct2.types["code"].Name() != "uuid" {
			t.Fatalf("columnTypes after SetSchema = %s, want uuid", ct2.types["code"].Name())
		}
	})
}
