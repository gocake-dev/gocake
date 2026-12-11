package associationtest

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Ports: ORM/Association/HasManyTest::testUnlinkSuccess
// Unlinking an author's articles detaches them in the database (their
// nullable author_id becomes NULL) without deleting a row, and takes them
// out of the entity's property, which is then clean.
func TestHasManyUnlink(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		assoc := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		author := ormtest.AuthorWithArticles(t, tables.Authors, 1)
		if len(author.Articles) != 2 {
			t.Fatalf("author 1 has %d articles, want 2", len(author.Articles))
		}
		ok, err := assoc.Unlink(ctx, author, author.Articles)
		if err != nil || !ok {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		if len(author.Articles) != 0 || author.IsDirty("articles") {
			t.Fatalf("property %v (dirty %v), want empty and clean", author.Articles, author.IsDirty("articles"))
		}
		if again := ormtest.AuthorWithArticles(t, tables.Authors, 1); len(again.Articles) != 0 {
			t.Fatalf("author 1 still has %v", ormtest.ProxyArticleIDs(again.Articles))
		}
		if n := countRows(t, tables.Authors, nil); n != 4 {
			t.Fatalf("%d authors, want 4", n)
		}
		if n := countRows(t, tables.Articles, nil); n != 3 {
			t.Fatalf("%d articles, want 3", n)
		}
		if n := countRows(t, tables.Articles, map[string]any{"author_id IS": nil}); n != 2 {
			t.Fatalf("%d articles without an author, want 2", n)
		}
	})
}

// Ports: ORM/Association/HasManyTest::testUnlinkWithEmptyArray
// Unlinking no entities changes nothing: an empty list is not "all of
// them".
func TestHasManyUnlinkNone(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		assoc := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		author := ormtest.AuthorWithArticles(t, tables.Authors, 1)
		ok, err := assoc.Unlink(ctx, author, nil)
		if err != nil || !ok {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		if again := ormtest.AuthorWithArticles(t, tables.Authors, 1); len(again.Articles) != 2 {
			t.Fatalf("author 1 has %v, want both articles linked", ormtest.ProxyArticleIDs(again.Articles))
		}
		if countRows(t, tables.Authors, nil) != 4 || countRows(t, tables.Articles, nil) != 3 {
			t.Fatal("rows were deleted")
		}
	})
}

// Unlinking only the targets named leaves the others linked, and with
// UnlinkKeepProperty the property keeps them all. A NOT NULL foreign key
// (comments.article_id) cannot be cleared, so those rows are deleted; a
// delete the target refuses (CascadeCallbacks) rolls the others back.
func TestHasManyUnlinkSome(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		assoc := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		author := ormtest.AuthorWithArticles(t, tables.Authors, 1)
		ok, err := assoc.Unlink(ctx, author, author.Articles[1:], orm.UnlinkKeepProperty())
		if err != nil || !ok {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		if got := ormtest.ProxyArticleIDs(author.Articles); !slices.Equal(got, []int{1, 3}) {
			t.Fatalf("property %v, want [1 3] kept", got)
		}
		if got := ormtest.ProxyArticleIDs(ormtest.AuthorWithArticles(t, tables.Authors, 1).Articles); !slices.Equal(got, []int{1}) {
			t.Fatalf("author 1 has %v, want [1]", got)
		}

		comments := orm.AddHasMany(tables.Articles, "Comments", tables.Comments, orm.HasManyConfig{CascadeCallbacks: true})
		article, err := tables.Articles.Find().Contain("Comments").Where(map[string]any{"Articles.id": 1}).First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		tables.Comments.EventManager().On(orm.EventBeforeDelete, event.Func(func(_ context.Context, e *event.Event) error {
			if c := e.Data("entity").(*ormtest.ProxyComment); c.ID == 3 {
				e.SetResult(false)
				e.StopPropagation()
			}
			return nil
		}))
		ok, err = comments.Unlink(ctx, article, article.Comments[:3])
		if err != nil || ok {
			t.Fatalf("Unlink with a refused delete = %v, %v, want false", ok, err)
		}
		if n := countRows(t, tables.Comments, map[string]any{"article_id": 1}); n != 4 || len(article.Comments) != 4 {
			t.Fatalf("%d comments stored, %d in the property, want 4 and 4", n, len(article.Comments))
		}
		ok, err = comments.Unlink(ctx, article, article.Comments[:2])
		if err != nil || !ok {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		if n := countRows(t, tables.Comments, map[string]any{"article_id": 1}); n != 2 || len(article.Comments) != 2 {
			t.Fatalf("%d comments stored, %d in the property, want 2 and 2", n, len(article.Comments))
		}
	})
}

// Ports: ORM/Association/HasManyTest::testLinkUsesSingleTransaction
// Linking saves every target in one transaction, so a listener of each
// target's save runs inside it and a failure leaves no target linked.
func TestHasManyLinkOneTransaction(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		assoc := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		author := ormtest.AuthorWithArticles(t, tables.Authors, 2)
		if len(author.Articles) != 0 {
			t.Fatalf("author 2 has %v, want none", ormtest.ProxyArticleIDs(author.Articles))
		}
		conn, err := tables.Articles.Connection()
		if err != nil {
			t.Fatal(err)
		}
		saves := 0
		tables.Articles.EventManager().On(orm.EventAfterSave, event.Func(func(ctx context.Context, _ *event.Event) error {
			saves++
			if !conn.InTransaction(ctx) {
				t.Error("a target was saved outside the link's transaction")
			}
			return nil
		}))
		all, err := tables.Articles.Find().OrderBy("id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ok, err := assoc.Link(ctx, author, all)
		if err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		if saves != 3 {
			t.Fatalf("%d saves, want 3", saves)
		}
		if got := ormtest.ProxyArticleIDs(ormtest.AuthorWithArticles(t, tables.Authors, 2).Articles); !slices.Equal(got, []int{1, 2, 3}) {
			t.Fatalf("author 2 has %v, want [1 2 3]", got)
		}
		if got := ormtest.ProxyArticleIDs(author.Articles); !slices.Equal(got, []int{1, 2, 3}) || author.IsDirty("articles") {
			t.Fatalf("property %v (dirty %v), want [1 2 3] and clean", got, author.IsDirty("articles"))
		}
	})
}

// Linking appends to what the property holds: a stored target it already
// holds is not added twice, a new one is inserted with the source's key.
// A target that cannot be saved rolls the link back and keeps its errors,
// the new entity getting no key.
func TestHasManyLinkAppends(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		assoc := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		tables.Articles.Rules().Add(orm.RuleInvoker[ormtest.ProxyArticle]{Name: "refused", ErrorField: "title", Rule: func(_ context.Context, a *ormtest.ProxyArticle) (bool, error) {
			return a.Title != "refused", nil
		}})
		author := ormtest.AuthorWithArticles(t, tables.Authors, 1)
		bad := ormtest.ProxyArticle{Title: "refused", Published: "N"}
		ok, err := assoc.Link(ctx, author, []ormtest.ProxyArticle{author.Articles[0], {Title: "Fourth", Published: "N"}, bad})
		if err != nil || ok {
			t.Fatalf("Link with a refused target = %v, %v, want false", ok, err)
		}
		if n := len(author.Articles); n != 4 || author.Articles[2].ID != 0 || orm.ErrorsOf(&author.Articles[3]).Empty() {
			t.Fatalf("property %+v, want the 4 entities, the new ones without key, the refused one with errors", ormtest.ProxyArticleIDs(author.Articles))
		}
		if n := countRows(t, tables.Articles, nil); n != 3 {
			t.Fatalf("%d articles after a failed link, want 3", n)
		}

		author = ormtest.AuthorWithArticles(t, tables.Authors, 1)
		ok, err = assoc.Link(ctx, author, []ormtest.ProxyArticle{author.Articles[0], {Title: "Fourth", Published: "N"}})
		if err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		if got := ormtest.ProxyArticleIDs(author.Articles); len(got) != 3 || got[2] == 0 {
			t.Fatalf("property %v, want 1, 3 and the new article", got)
		}
		if got := ormtest.ProxyArticleIDs(ormtest.AuthorWithArticles(t, tables.Authors, 1).Articles); len(got) != 3 {
			t.Fatalf("author 1 has %v, want 3 articles", got)
		}
	})
}

// Replacing makes the given targets the only ones linked, whatever the
// association's save strategy: the others lose their link, the property
// holds the new list and is clean.
func TestHasManyReplace(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		assoc := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{})
		author := ormtest.AuthorWithArticles(t, tables.Authors, 1)
		second, err := tables.Articles.Get(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		ok, err := assoc.Replace(ctx, author, []ormtest.ProxyArticle{author.Articles[1], *second})
		if err != nil || !ok {
			t.Fatalf("Replace = %v, %v", ok, err)
		}
		if got := ormtest.ProxyArticleIDs(ormtest.AuthorWithArticles(t, tables.Authors, 1).Articles); !slices.Equal(got, []int{2, 3}) {
			t.Fatalf("author 1 has %v, want [2 3]", got)
		}
		if n := countRows(t, tables.Articles, map[string]any{"author_id IS": nil}); n != 1 {
			t.Fatalf("%d articles without an author, want 1 (article 1)", n)
		}
		if got := ormtest.ProxyArticleIDs(author.Articles); !slices.Equal(got, []int{3, 2}) || author.IsDirty("articles") {
			t.Fatalf("property %v (dirty %v), want [3 2] and clean", got, author.IsDirty("articles"))
		}
	})
}

// Ports: ORM/Association/HasManyTest::testForeignKeyIgnoreDatabaseName
// The default foreign key is made from the source's table name without
// its database or schema prefix: "schema.authors" gives "author_id".
func TestHasManyForeignKeyIgnoresSchema(t *testing.T) {
	authors := orm.NewTable[ormtest.ProxyAuthor](orm.TableConfig{Alias: "Authors", Table: "schema.authors"})
	articles := orm.NewTable[ormtest.ProxyArticle](orm.TableConfig{Alias: "Articles"})
	if fk := orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{}).ForeignKey(); !slices.Equal(fk, []string{"author_id"}) {
		t.Fatalf("ForeignKey() = %q, want author_id", fk)
	}
}

// Ports: ORM/Association/HasManyTest::testSetSort, ORM/Association/HasManyTest::testSorting
// The association's Sort orders the contained targets in every form
// OrderBy takes (SQL text, a map, a query function, an order expression),
// and Config returns it as given.
func TestHasManySortForms(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedProxy(t, kind, dsn)
		conn, err := tables.Articles.Connection()
		if err != nil {
			t.Fatal(err)
		}
		forms := map[string]any{
			"text": conn.QuoteIdentifier("Articles.id") + " DESC",
			"map":  map[string]any{"Articles.id": "DESC"},
			"function": func(*database.QueryExpression, *database.SelectQuery) any {
				return map[string]any{"Articles.id": "DESC"}
			},
			"expression": database.NewOrderClauseExpression("Articles.id", "DESC"),
		}
		for name, sort := range forms {
			t.Run(name, func(t *testing.T) {
				tables.Authors.Associations().RemoveAll()
				assoc := orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{Sort: sort})
				if name != "function" && !reflect.DeepEqual(assoc.Config().Sort, sort) {
					t.Fatalf("Config().Sort = %v, want %v", assoc.Config().Sort, sort)
				}
				author, err := tables.Authors.Find().Contain("Articles").Where(map[string]any{"Authors.id": 1}).First(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if got := ormtest.ProxyArticleIDs(author.Articles); !slices.Equal(got, []int{3, 1}) {
					t.Fatalf("articles %v, want [3 1]", got)
				}
			})
		}
	})
}

// Ports: ORM/Association/HasManyTest::testCanBeJoined
// A hasMany cannot be joined into its source's rows: a contain asking for
// the join strategy reads the targets by a second query instead.
func TestHasManyCannotBeJoined(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedProxy(t, kind, dsn)
		orm.AddHasMany(tables.Authors, "Articles", tables.Articles, orm.HasManyConfig{Sort: "Articles.id"})
		authors, err := tables.Authors.Find().ContainWithOptions("Articles", orm.ContainOptions{Strategy: orm.StrategyJoin}).
			OrderBy("Authors.id").All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(authors) != 4 {
			t.Fatalf("%d authors, want 4 (one row each, not one per article)", len(authors))
		}
		if got := ormtest.ProxyArticleIDs(authors[0].Articles); !slices.Equal(got, []int{1, 3}) {
			t.Fatalf("author 1's articles %v, want [1 3]", got)
		}
	})
}

// blogAuthor is an author whose articles are in the property "blogs".
type blogAuthor struct {
	orm.Entity
	ID    int
	Name  string
	Blogs []ormtest.ProxyArticle
}

// Ports: ORM/Association/HasManyTest::testPropertyOptionMarshalAndValidation
// The property name is what marshalling and validation see: a rule on
// "blogs" applies to the association whose Property is "blogs".
func TestHasManyPropertyValidated(t *testing.T) {
	authors := orm.NewTable[blogAuthor](orm.TableConfig{Alias: "Authors"})
	articles := orm.NewTable[ormtest.ProxyArticle](orm.TableConfig{Alias: "Articles"})
	orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{Property: "blogs"})
	authors.SetValidator(orm.DefaultValidator, validation.NewValidator().RequirePresence("blogs", validation.Message("blogs must be set")))
	author, err := authors.NewEntity(t.Context(), map[string]any{"name": "corey"})
	if err != nil {
		t.Fatal(err)
	}
	if len(author.Blogs) != 0 {
		t.Fatalf("blogs %v, want none", author.Blogs)
	}
	if errs := orm.ErrorsOf(author); len(errs.Fields["blogs"]) == 0 {
		t.Fatalf("errors %v, want one on blogs", errs.Fields)
	}
}

// Unlink and Replace delete a dependent's rows through DeleteMany
// (CascadeCallbacks), so a delete the target refuses inside a caller's
// transaction does not make the caller's commit fail: without save
// points the rows deleted before it stay, with save points the
// unlinking is rolled back whole.
func TestHasManyUnlinkRefusedInTransaction(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedProxy(t, kind, dsn)
		comments := orm.AddHasMany(tables.Articles, "Comments", tables.Comments, orm.HasManyConfig{CascadeCallbacks: true, Sort: map[string]string{"Comments.id": "ASC"}})
		tables.Comments.EventManager().On(orm.EventBeforeDelete, event.Func(func(_ context.Context, e *event.Event) error {
			if c := e.Data("entity").(*ormtest.ProxyComment); c.ID == 3 {
				e.SetResult(false)
				e.StopPropagation()
			}
			return nil
		}))
		conn, err := tables.Comments.Connection()
		if err != nil {
			t.Fatal(err)
		}
		article := func() *ormtest.ProxyArticle {
			a, err := tables.Articles.Find().Contain("Comments").Where(map[string]any{"Articles.id": 1}).First(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return a
		}
		// inCaller runs op in a caller's transaction that must commit.
		inCaller := func(name string, op func(ctx context.Context) (bool, error)) {
			t.Helper()
			var ok bool
			err := conn.Transactional(ctx, func(ctx context.Context) error {
				var err error
				ok, err = op(ctx)
				return err
			})
			if err != nil || ok {
				t.Fatalf("%s: %v, caller's transaction %v; want false and a commit", name, ok, err)
			}
		}
		stored := func() int { return countRows(t, tables.Comments, map[string]any{"article_id": 1}) }

		conn.EnableSavePoints(true)
		defer conn.EnableSavePoints(false)
		a := article()
		inCaller("Unlink", func(ctx context.Context) (bool, error) { return comments.Unlink(ctx, a, a.Comments[:3]) })
		if n := stored(); n != 4 {
			t.Fatalf("save points: %d comments, want 4", n)
		}
		a = article()
		inCaller("Replace", func(ctx context.Context) (bool, error) { return comments.Replace(ctx, a, a.Comments[3:]) })
		if n := stored(); n != 4 {
			t.Fatalf("save points: %d comments after Replace, want 4", n)
		}

		conn.EnableSavePoints(false)
		a = article()
		inCaller("Replace", func(ctx context.Context) (bool, error) { return comments.Replace(ctx, a, a.Comments[3:]) })
		// Comments 1 and 2 were deleted before 3 was refused.
		if n := stored(); n != 2 {
			t.Fatalf("no save points: %d comments after Replace, want 2", n)
		}
		a = article()
		inCaller("Unlink", func(ctx context.Context) (bool, error) { return comments.Unlink(ctx, a, a.Comments) })
		if n := stored(); n != 2 {
			t.Fatalf("no save points: %d comments after Unlink, want 2", n)
		}
	})
}
