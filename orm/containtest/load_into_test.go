package containtest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// getWith is TableTest's $table->get($id, contain: ...): the entity read
// with the contain that LoadInto is compared with.
func getWith[E any](t *testing.T, table *orm.Table[E], id int, contain func(*orm.Query[E]) *orm.Query[E]) *E {
	t.Helper()
	e, err := contain(table.Find().Where(map[string]any{table.AliasField("id"): id})).FirstOrFail(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func mustGet[E any](t *testing.T, table *orm.Table[E], id int) *E {
	t.Helper()
	e, err := table.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// Ports: ORM/TableTest::testLoadIntoEntity, ORM/TableTest::testLoadIntoNestedAssociations
// Loading associations into an author read without them gives it what a
// find containing them reads, nested levels included, so a page that
// decides late what it shows needs no second read of the author.
func TestTableLoadIntoEntity(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedLoadInto(t, kind, dsn)
		author := mustGet(t, tables.Authors, 1)
		if err := tables.Authors.LoadInto(context.Background(), []*ormtest.LiAuthor{author}, "SiteArticles", "Articles.Tags"); err != nil {
			t.Fatal(err)
		}
		want := getWith(t, tables.Authors, 1, func(q *orm.Query[ormtest.LiAuthor]) *orm.Query[ormtest.LiAuthor] {
			return q.Contain("SiteArticles", "Articles.Tags")
		})
		if !reflect.DeepEqual(author.SiteArticles, want.SiteArticles) || len(author.SiteArticles) != 2 {
			t.Errorf("site articles %+v, want %+v", author.SiteArticles, want.SiteArticles)
		}
		if !reflect.DeepEqual(author.Articles, want.Articles) || len(author.Articles) != 2 {
			t.Errorf("articles %+v, want %+v", author.Articles, want.Articles)
		}
		if len(author.Articles[0].Tags) != 2 || !reflect.DeepEqual(author.Articles[0].Tags, want.Articles[0].Tags) {
			t.Errorf("tags of the first article %+v, want tag1 and tag2", author.Articles[0].Tags)
		}
		if author.IsDirty("articles") || author.IsDirty("site_articles") {
			t.Errorf("dirty %v, want the loaded properties clean", author.Dirty())
		}
	})
}

// Ports: ORM/TableTest::testLoadIntoWithConditions
// The contain given to LoadIntoWith takes options and query builders as a
// find's does: only the fields named are read, and a builder's condition
// filters the nested tags.
func TestTableLoadIntoWithConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedLoadInto(t, kind, dsn)
		contain := func(q *orm.Query[ormtest.LiAuthor]) *orm.Query[ormtest.LiAuthor] {
			return q.ContainWithOptions("SiteArticles", orm.ContainOptions{Fields: []string{"title", "author_id"}}).
				ContainWith("Articles.Tags", func(q orm.AnyQuery) orm.AnyQuery {
					return q.Where(map[string]any{"Tags.name": "tag2"})
				})
		}
		author := mustGet(t, tables.Authors, 1)
		if err := tables.Authors.LoadIntoWith(context.Background(), []*ormtest.LiAuthor{author}, contain); err != nil {
			t.Fatal(err)
		}
		want := getWith(t, tables.Authors, 1, contain)
		if !reflect.DeepEqual(author.SiteArticles, want.SiteArticles) {
			t.Errorf("site articles %+v, want %+v", author.SiteArticles, want.SiteArticles)
		}
		if s := want.SiteArticles[0]; s.Title == "" || s.ID != 0 || s.Body != "" {
			t.Errorf("site article %+v, want only title and author_id read", s)
		}
		if !reflect.DeepEqual(author.Articles, want.Articles) {
			t.Errorf("articles %+v, want %+v", author.Articles, want.Articles)
		}
		if tags := author.Articles[0].Tags; len(tags) != 1 || tags[0].Name != "tag2" {
			t.Errorf("tags %+v, want tag2 alone", tags)
		}
	})
}

// Ports: ORM/TableTest::testLoadBelongsTo, ORM/TableTest::testReciprocalBelongsToLoading
// A belongsTo, which a find joins, is loaded into an article as the find
// reads it: the whole article then equals the one read with the contain,
// and its author is the Authors table's entity type.
func TestTableLoadBelongsTo(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedLoadInto(t, kind, dsn)
		article := mustGet(t, tables.Articles, 2)
		if err := tables.Articles.LoadInto(context.Background(), []*ormtest.LiArticle{article}, "Authors"); err != nil {
			t.Fatal(err)
		}
		want := getWith(t, tables.Articles, 2, func(q *orm.Query[ormtest.LiArticle]) *orm.Query[ormtest.LiArticle] { return q.Contain("Authors") })
		if !reflect.DeepEqual(article, want) {
			t.Errorf("article %+v, want %+v", article, want)
		}
		if article.Author == nil || article.Author.Name != "larry" {
			t.Errorf("author %+v, want larry", article.Author)
		}
	})
}

// Ports: ORM/TableTest::testLoadBelongsToDoubleJoin
// A contain whose builder inner-joins the same table a nested contain
// loads still gives the comment what the plain nested contain reads: the
// join filters, the contain fills the property.
func TestTableLoadBelongsToDoubleJoin(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedLoadInto(t, kind, dsn)
		comment := mustGet(t, tables.Comments, 2)
		err := tables.Comments.LoadIntoWith(context.Background(), []*ormtest.LiComment{comment}, func(q *orm.Query[ormtest.LiComment]) *orm.Query[ormtest.LiComment] {
			return q.ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
				return q.InnerJoinWith("Authors", func(q orm.AnyQuery) orm.AnyQuery {
					return q.Where(map[string]any{"Authors.name": "mariano"})
				})
			}).Contain("Articles.Authors")
		})
		if err != nil {
			t.Fatal(err)
		}
		want := getWith(t, tables.Comments, 2, func(q *orm.Query[ormtest.LiComment]) *orm.Query[ormtest.LiComment] {
			return q.Contain("Articles.Authors")
		})
		if !reflect.DeepEqual(comment, want) {
			t.Errorf("comment %+v, want %+v", comment, want)
		}
		if comment.Article == nil || comment.Article.Author == nil || comment.Article.Author.Name != "mariano" {
			t.Errorf("article %+v, want article 1 by mariano", comment.Article)
		}
	})
}

// Ports: ORM/TableTest::testLoadIntoMany
// Several entities are loaded with one query per association, each
// getting what a find with the contain reads for it; an entity given
// twice gets a copy of its own, so changing one leaves the other alone.
func TestTableLoadIntoMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedLoadInto(t, kind, dsn)
		list, err := tables.Authors.Find().OrderBy("Authors.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		entities := make([]*ormtest.LiAuthor, len(list))
		for i := range list {
			entities[i] = &list[i]
		}
		again := mustGet(t, tables.Authors, 1)
		if err := tables.Authors.LoadInto(ctx, append(entities, again), "SiteArticles", "Articles.Tags"); err != nil {
			t.Fatal(err)
		}
		want, err := tables.Authors.Find().Contain("SiteArticles", "Articles.Tags").OrderBy("Authors.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for i := range want {
			if !reflect.DeepEqual(list[i].SiteArticles, want[i].SiteArticles) || !reflect.DeepEqual(list[i].Articles, want[i].Articles) {
				t.Errorf("author %d: %+v / %+v, want %+v / %+v", want[i].ID, list[i].SiteArticles, list[i].Articles, want[i].SiteArticles, want[i].Articles)
			}
		}
		if len(list[2].Articles) != 1 || len(list[1].Articles) != 0 || list[1].Articles == nil {
			t.Errorf("larry %d articles, nate %v, want 1 and an empty list", len(list[2].Articles), list[1].Articles)
		}
		if !reflect.DeepEqual(again.Articles, list[0].Articles) {
			t.Fatalf("the second copy of author 1: %+v, want %+v", again.Articles, list[0].Articles)
		}
		again.Articles[0].Tags[0].Name = "changed"
		if list[0].Articles[0].Tags[0].Name != "tag1" {
			t.Errorf("the two copies of author 1 share their tags")
		}
	})
}

// Ports: ORM/TableTest::testLoadIntoMultipleTimesWithNestedAssociations
// Loading an association and later a path through it replaces the first
// load: the articles come back with their tags.
func TestTableLoadIntoMultipleTimes(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedLoadInto(t, kind, dsn)
		author := mustGet(t, tables.Authors, 1)
		if err := tables.Authors.LoadInto(ctx, []*ormtest.LiAuthor{author}, "Articles"); err != nil {
			t.Fatal(err)
		}
		if len(author.Articles) == 0 || author.Articles[0].Tags != nil {
			t.Fatalf("articles %+v, want articles without tags", author.Articles)
		}
		if err := tables.Authors.LoadInto(ctx, []*ormtest.LiAuthor{author}, "Articles.Tags"); err != nil {
			t.Fatal(err)
		}
		if len(author.Articles) != 2 || len(author.Articles[0].Tags) != 2 {
			t.Errorf("articles %+v, want 2 with the first's 2 tags", author.Articles)
		}
	})
}

// LoadInto names an association the table lacks: the error of the find,
// and the entity is left as it was.
func TestTableLoadIntoUnknownAssociation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedLoadInto(t, kind, dsn)
		author := mustGet(t, tables.Authors, 1)
		err := tables.Authors.LoadInto(context.Background(), []*ormtest.LiAuthor{author}, "Comments")
		if !errors.Is(err, orm.ErrUnknownAssociation) {
			t.Errorf("err = %v, want ErrUnknownAssociation", err)
		}
		if author.Articles != nil {
			t.Errorf("articles %+v, want none loaded", author.Articles)
		}
	})
}

// Ports: ORM/TableTest::testReciprocalHasManyLoading
// An article's author, contained, can contain the author's articles in
// turn: the association defined on each table is used at each level.
func TestTableReciprocalHasManyLoading(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedLoadInto(t, kind, dsn)
		article, err := tables.Articles.Find().
			ContainWithOptions("Authors.Articles", orm.ContainOptions{Strategy: orm.StrategySelect}).
			OrderBy("Articles.id").FirstOrFail(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if article.Author == nil || len(article.Author.Articles) != 2 {
			t.Fatalf("author %+v, want mariano with 2 articles", article.Author)
		}
		for _, a := range article.Author.Articles {
			if a.AuthorID == nil || *a.AuthorID != 1 {
				t.Errorf("article %+v, want one of author 1", a)
			}
		}
	})
}
