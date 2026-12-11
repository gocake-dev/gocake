package tabletest

import (
	"context"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// countByAuthor is TableTest's findAllByAuthorId($id)->count(), through
// the articles table's dynamic finder.
func countByAuthor(t *testing.T, articles *orm.Table[ormtest.ProxyArticle], author int) int {
	t.Helper()
	n, err := articles.FindBy("findAllByAuthorId", author).Count(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// newAuthor saves a new author named name, TableTest's
// $authors->save($authors->newEntity(['name' => 'mylux'])).
func newAuthor(t *testing.T, authors *orm.Table[ormtest.ProxyAuthor], name string) *ormtest.ProxyAuthor {
	t.Helper()
	author := &ormtest.ProxyAuthor{Name: name}
	if ok, err := authors.Save(context.Background(), author); err != nil || !ok {
		t.Fatalf("Save author = %v, %v", ok, err)
	}
	return author
}

// cakeArticles are the new articles the TableTest link cases build.
func cakeArticles(titles ...string) []ormtest.ProxyArticle {
	out := make([]ormtest.ProxyArticle, len(titles))
	for i, title := range titles {
		out[i] = ormtest.ProxyArticle{Title: title, Body: title + " body"}
	}
	return out
}

// Ports: ORM/TableTest::testLinkHasMany, ORM/TableTest::testLinkHasManyReplaceSaveStrategy
// Linking new articles to an author inserts them with the author's key
// and leaves them in the author's clean property; with the replace save
// strategy a second Link still appends, so the first articles stay
// linked: Link never unlinks.
func TestTableLinkHasMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedProxy(t, kind, dsn)
		linkTwice(t, tables, orm.SaveAppend)
		linkTwice(t, tables, orm.SaveReplace)
	})
}

// linkTwice links two new articles to a new author, then a third, with
// the association's save strategy set to strategy (on a table object of
// its own, so that each call defines Articles afresh).
func linkTwice(t *testing.T, tables ormtest.ProxyTables, strategy orm.SaveStrategy) {
	t.Helper()
	ctx := context.Background()
	authors := orm.NewTable[ormtest.ProxyAuthor](orm.TableConfig{Alias: "Authors", Connection: tables.Name})
	assoc := orm.AddHasMany(authors, "Articles", tables.Articles, orm.HasManyConfig{SaveStrategy: strategy})
	author := newAuthor(t, authors, "mylux")
	if ok, err := assoc.Link(ctx, author, cakeArticles("New bakery next corner", "Spicy cake recipe")); err != nil || !ok {
		t.Fatalf("Link = %v, %v", ok, err)
	}
	if n := countByAuthor(t, tables.Articles, author.ID); n != 2 || len(author.Articles) != 2 || author.IsDirty("articles") {
		t.Fatalf("%d stored, property %v (dirty %v), want 2, 2 and clean", n, ormtest.ProxyArticleIDs(author.Articles), author.IsDirty("articles"))
	}
	if ok, err := assoc.Link(ctx, author, cakeArticles("Nothing but the cake")); err != nil || !ok {
		t.Fatalf("second Link = %v, %v", ok, err)
	}
	if n := countByAuthor(t, tables.Articles, author.ID); n != 3 || len(author.Articles) != 3 || author.IsDirty("articles") {
		t.Fatalf("%d stored, property %v (dirty %v), want 3, 3 and clean", n, ormtest.ProxyArticleIDs(author.Articles), author.IsDirty("articles"))
	}
}

// Ports: ORM/TableTest::testLinkHasManyExisting
// Linking a list that holds the author's linked articles besides a new one
// adds only the new one: the linked ones are not duplicated in the
// property or in the table.
func TestTableLinkHasManyExisting(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		assoc := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{SaveStrategy: orm.SaveReplace})
		author := newAuthor(t, tables.Authors, "mylux")
		if ok, err := assoc.Link(ctx, author, cakeArticles("New bakery next corner", "Spicy cake recipe")); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		again := append(slices.Clone(author.Articles), cakeArticles("Nothing but the cake")...)
		if ok, err := assoc.Link(ctx, author, again); err != nil || !ok {
			t.Fatalf("second Link = %v, %v", ok, err)
		}
		if n := countByAuthor(t, tables.Articles, author.ID); n != 3 || len(author.Articles) != 3 || author.IsDirty("articles") {
			t.Fatalf("%d stored, property %v (dirty %v), want 3, 3 and clean", n, ormtest.ProxyArticleIDs(author.Articles), author.IsDirty("articles"))
		}
	})
}

// Ports: ORM/TableTest::testUnlinkHasManyCleanProperty, ORM/TableTest::testUnlinkHasManyNotCleanProperty
// Unlinking two of three linked articles leaves one linked in the table;
// the property loses the two unless UnlinkKeepProperty is given, and is
// clean either way.
func TestTableUnlinkHasManyProperty(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedProxy(t, kind, dsn)
		unlinkTwo(t, tables, false)
		unlinkTwo(t, tables, true)
	})
}

// unlinkTwo links three new articles to a new author and unlinks the
// first two, keeping them in the property when keep is set.
func unlinkTwo(t *testing.T, tables ormtest.ProxyTables, keep bool) {
	t.Helper()
	ctx := context.Background()
	authors := orm.NewTable[ormtest.ProxyAuthor](orm.TableConfig{Alias: "Authors", Connection: tables.Name})
	assoc := orm.AddHasMany(authors, "Articles", tables.Articles, orm.HasManyConfig{SaveStrategy: orm.SaveReplace})
	author := newAuthor(t, authors, "mylux")
	if ok, err := assoc.Link(ctx, author, cakeArticles("New bakery next corner", "Spicy cake recipe", "Creamy cake recipe")); err != nil || !ok {
		t.Fatalf("Link = %v, %v", ok, err)
	}
	var opts []orm.UnlinkOption
	want := 1
	if keep {
		opts, want = []orm.UnlinkOption{orm.UnlinkKeepProperty()}, 3
	}
	if ok, err := assoc.Unlink(ctx, author, author.Articles[:2], opts...); err != nil || !ok {
		t.Fatalf("Unlink = %v, %v", ok, err)
	}
	if n := countByAuthor(t, tables.Articles, author.ID); n != 1 {
		t.Fatalf("%d articles stored for the author, want 1", n)
	}
	if len(author.Articles) != want || author.IsDirty("articles") {
		t.Fatalf("property %v (dirty %v), want %d entities and clean", ormtest.ProxyArticleIDs(author.Articles), author.IsDirty("articles"), want)
	}
}

// Ports: ORM/TableTest::testUnlinkHasManyEmpty
// Unlinking from an author read without its articles (a nil property)
// works: there is nothing to take out of the property.
func TestTableUnlinkHasManyNilProperty(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		assoc := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		author, err := tables.Authors.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		article, err := assoc.Target().Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := assoc.Unlink(ctx, author, []ormtest.ProxyArticle{*article}); err != nil || !ok {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		if author.Articles != nil || countByAuthor(t, tables.Articles, 1) != 1 {
			t.Fatalf("property %v, %d articles of author 1; want nil and 1", author.Articles, countByAuthor(t, tables.Articles, 1))
		}
	})
}

// Ports: ORM/TableTest::testReplaceHasManyOnErrorDependentCascadeCallbacks
// Replacing the articles of an author whose association is dependent with
// cascading callbacks deletes the ones left out one by one; when the
// target refuses such a delete (CakePHP mocks deleteMany to fail, gocake
// refuses in beforeDelete) Replace returns false and the author keeps its
// articles.
func TestTableReplaceHasManyRefusedDelete(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		assoc := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{Dependent: true, CascadeCallbacks: true})
		author := newAuthor(t, tables.Authors, "mylux")
		if ok, err := assoc.Link(ctx, author, cakeArticles("New bakery next corner", "Spicy cake recipe")); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		if n := countByAuthor(t, tables.Articles, author.ID); n != 2 || len(author.Articles) != 2 {
			t.Fatalf("%d stored, property %v, want 2 and 2", n, ormtest.ProxyArticleIDs(author.Articles))
		}
		tables.Articles.EventManager().On(orm.EventBeforeDelete, event.Func(func(_ context.Context, e *event.Event) error {
			e.SetResult(false)
			e.StopPropagation()
			return nil
		}))
		replacement := append(slices.Clone(author.Articles[1:]), cakeArticles("Cheese cake recipe", "Not another piece of cake")...)
		ok, err := assoc.Replace(ctx, author, replacement)
		if err != nil || ok {
			t.Fatalf("Replace with a refused delete = %v, %v, want false", ok, err)
		}
		if n := countByAuthor(t, tables.Articles, author.ID); n != 2 {
			t.Fatalf("%d articles stored for the author, want the 2 linked before", n)
		}
	})
}

// Ports: ORM/TableTest::testReplaceHasManyEmptyList, ORM/TableTest::testReplaceHasManyNoPersistedEntities
// Replacing with no articles unlinks all of the author's articles and
// succeeds; replacing with exactly the articles linked (in a table that
// held no other) succeeds too, the unlinking finding no row to change
// not being an error.
func TestTableReplaceHasManyEdges(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		assoc := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		author := newAuthor(t, tables.Authors, "mylux")
		if ok, err := assoc.Link(ctx, author, cakeArticles("New bakery next corner", "Spicy cake recipe")); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		if n := countByAuthor(t, tables.Articles, author.ID); n != 2 || len(author.Articles) != 2 {
			t.Fatalf("%d stored, property %v, want 2 and 2", n, ormtest.ProxyArticleIDs(author.Articles))
		}
		if ok, err := assoc.Replace(ctx, author, nil); err != nil || !ok {
			t.Fatalf("Replace with no articles = %v, %v", ok, err)
		}
		if n := countByAuthor(t, tables.Articles, author.ID); n != 0 {
			t.Fatalf("%d articles stored for the author, want 0", n)
		}

		if _, err := assoc.DeleteAll(ctx, "1=1"); err != nil {
			t.Fatal(err)
		}
		author = newAuthor(t, tables.Authors, "mylux")
		if ok, err := assoc.Link(ctx, author, cakeArticles("New bakery next corner", "Spicy cake recipe")); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		// PHP passes the entities it linked, which Link saved in place;
		// Go's Link saves the copies in the property.
		if ok, err := assoc.Replace(ctx, author, author.Articles); err != nil || !ok {
			t.Fatalf("Replace with the linked articles = %v, %v", ok, err)
		}
		if n := countByAuthor(t, tables.Articles, author.ID); n != 2 {
			t.Fatalf("%d articles stored for the author, want 2", n)
		}
	})
}

// Ports: ORM/TableTest::testReplaceHasMany
// Replacing an author's articles with the second linked one and two new
// ones leaves exactly those three in the property, in the order given.
func TestTableReplaceHasMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		assoc := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		author := newAuthor(t, tables.Authors, "mylux")
		if ok, err := assoc.Link(ctx, author, cakeArticles("New bakery next corner", "Spicy cake recipe")); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		replacement := append(slices.Clone(author.Articles[1:]), cakeArticles("Cheese cake recipe", "Not another piece of cake")...)
		if ok, err := assoc.Replace(ctx, author, replacement); err != nil || !ok {
			t.Fatalf("Replace = %v, %v", ok, err)
		}
		var titles []string
		for _, a := range author.Articles {
			titles = append(titles, a.Title)
		}
		if want := []string{"Spicy cake recipe", "Cheese cake recipe", "Not another piece of cake"}; !slices.Equal(titles, want) {
			t.Fatalf("property titles %v, want %v", titles, want)
		}
		if n := countByAuthor(t, tables.Articles, author.ID); n != 3 {
			t.Fatalf("%d articles stored for the author, want 3", n)
		}
	})
}
