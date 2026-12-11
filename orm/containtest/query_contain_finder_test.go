package containtest

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
)

// addArticleFinders gives the articles table the finders of CakePHP's
// test ArticlesTable: published (optionally with a title) and slugged
// (a formatter ordering the articles by their slug when its argument is
// true).
func addArticleFinders(articles *orm.Table[ormtest.JoinArticle]) {
	articles.AddFinder("published", func(q *orm.Query[ormtest.JoinArticle], args ...any) (*orm.Query[ormtest.JoinArticle], error) {
		q.Where(map[string]any{articles.AliasField("published"): "Y"})
		if len(args) > 0 {
			q.Where(map[string]any{articles.AliasField("title"): args[0]})
		}
		return q, nil
	})
	articles.AddFinder("slugged", func(q *orm.Query[ormtest.JoinArticle], args ...any) (*orm.Query[ormtest.JoinArticle], error) {
		if len(args) != 1 || args[0] != true {
			return nil, errors.New("slugged wants preserveKeys true")
		}
		return q.FormatResults(func(list []ormtest.JoinArticle, _ orm.AnyQuery) []ormtest.JoinArticle {
			slices.SortFunc(list, func(a, b ormtest.JoinArticle) int {
				return strings.Compare(utility.Slug(a.Title), utility.Slug(b.Title))
			})
			return list
		}, orm.FormatAppend), nil
	})
}

// Ports: ORM/Query/SelectQueryTest::testContainFinderBelongsTo
// A contain's finder, with its arguments, shapes the join a belongsTo is
// read by: a finder's condition on the main table decides which articles
// get their author, so one finder can serve every page that lists them.
func TestContainFinderBelongsTo(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		jt.Authors.AddFinder("byAuthor", func(q *orm.Query[ormtest.JoinAuthor], args ...any) (*orm.Query[ormtest.JoinAuthor], error) {
			if len(args) > 0 && args[0] != nil {
				q.Where(map[string]any{"Articles.id": args[0]})
			}
			return q, nil
		})
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{})
		ctx := context.Background()
		first := func(authorID int) *ormtest.JoinArticle {
			a, err := jt.Articles.Find().Where(map[string]any{"Articles.author_id": 1}).
				ContainWithOptions("Authors", orm.ContainOptions{Finder: "byAuthor", FinderArgs: []any{authorID}}).
				OrderByAsc("Articles.id").First(ctx)
			if err != nil || a == nil {
				t.Fatalf("first: %v, %v", a, err)
			}
			return a
		}
		if a := first(2); a.Author != nil {
			t.Errorf("byAuthor 2: author %+v, want none", a.Author)
		}
		if a := first(1); a.Author == nil || a.Author.ID != 1 {
			t.Errorf("byAuthor 1: author %+v, want 1", a.Author)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testContainFinderHasMany
// A hasMany read by a finder gets only the rows the finder keeps, and the
// finder's arguments and formatters reach it: a list of authors can show
// just their published articles, or those with a given title.
func TestContainFinderHasMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := containAuthors(t, kind, dsn)
		addArticleFinders(jt.Articles)
		c, _ := datasource.Get(jt.Name)
		ctx := context.Background()
		if _, err := c.(*database.Connection).Execute(ctx,
			"INSERT INTO articles (author_id, title, body, published) VALUES (1, 'Fourth Article', 'Fourth Article Body', 'N')"); err != nil {
			t.Fatal(err)
		}
		articles := func(opts orm.ContainOptions) []ormtest.JoinArticle {
			a, err := jt.Authors.Find().Where(map[string]any{"id": 1}).ContainWithOptions("Articles", opts).First(ctx)
			if err != nil || a == nil {
				t.Fatalf("%+v: %v, %v", opts, a, err)
			}
			return a.Articles
		}
		if got := articles(orm.ContainOptions{Finder: "published"}); len(got) != 2 {
			t.Errorf("published: %d articles, want 2", len(got))
		}
		if got := articles(orm.ContainOptions{Finder: "published", FinderArgs: []any{}}); len(got) != 2 {
			t.Errorf("published with no arguments: %d articles, want 2", len(got))
		}
		if got := articles(orm.ContainOptions{Finder: "published", FinderArgs: []any{"First Article"}}); len(got) != 1 || got[0].Title != "First Article" {
			t.Errorf("published First Article: %+v", got)
		}
		if got := articles(orm.ContainOptions{Finder: "published", FinderArgs: []any{"Foo"}}); len(got) != 0 {
			t.Errorf("published Foo: %+v, want none", got)
		}
		// PHP's indexBy keys the list by slug; a Go list has no keys, so
		// the formatter orders by slug and the first is First-Article.
		got := articles(orm.ContainOptions{Finder: "slugged", FinderArgs: []any{true}})
		slugs := make([]string, len(got))
		for i, a := range got {
			slugs[i] = utility.Slug(a.Title)
		}
		if want := []string{"First-Article", "Fourth-Article", "Third-Article"}; !slices.Equal(slugs, want) {
			t.Errorf("slugged: %v, want %v", slugs, want)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testContainFinderHasManyClosure
// A contain's builder can apply the target table's finder by name, as a
// finder of the table's own (AddFinder) is found through Query.Find.
func TestContainFinderHasManyClosure(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := containAuthors(t, kind, dsn)
		addArticleFinders(jt.Articles)
		c, _ := datasource.Get(jt.Name)
		ctx := context.Background()
		if _, err := c.(*database.Connection).Execute(ctx,
			"INSERT INTO articles (author_id, title, body, published) VALUES (1, 'Fourth Article', 'Fourth Article Body', 'N')"); err != nil {
			t.Fatal(err)
		}
		a, err := jt.Authors.Find().Where(map[string]any{"id": 1}).ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Find("published")
		}).First(ctx)
		if err != nil || a == nil {
			t.Fatal(a, err)
		}
		if len(a.Articles) != 2 {
			t.Errorf("%d articles, want 2", len(a.Articles))
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testContainAssociationWithEmptyConditions
// An association's conditions given as a function that adds nothing leave
// the join as it is: every article is found.
func TestContainAssociationWithEmptyConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{
			Conditions: func(exp, _ *database.QueryExpression) any { return exp },
		})
		got, err := jt.Articles.Find().Contain("Authors").All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 3 {
			t.Errorf("%d articles, want 3", len(got))
		}
	})
}

// A belongsTo's own conditions hold for every read through it: the
// contain's join and its select strategy, Matching, and the ExistsIn rule,
// so an "active author" association never yields an inactive one.
func TestBelongsToConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		ctx := context.Background()
		authors := func(list []ormtest.JoinArticle) []int {
			ids := []int{}
			for _, a := range list {
				if a.Author != nil {
					ids = append(ids, a.ID)
				}
			}
			return ids
		}
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{Conditions: map[string]any{"Authors.name": "larry"}})
		joined, err := jt.Articles.Find().Contain("Authors").OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := authors(joined); !slices.Equal(got, []int{2}) {
			t.Errorf("joined: articles with an author %v, want [2]", got)
		}
		selected, err := jt.Articles.Find().ContainWithOptions("Authors", orm.ContainOptions{Strategy: orm.StrategySelect}).OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := authors(selected); !slices.Equal(got, []int{2}) {
			t.Errorf("selected: articles with an author %v, want [2]", got)
		}
		matched, err := jt.Articles.Find().Matching("Authors").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(matched) != 1 || matched[0].ID != 2 {
			t.Errorf("matching: %+v, want article 2", matched)
		}

		rules := jt.Articles.Rules()
		rules.Add(rules.ExistsIn([]string{"author_id"}, "Authors", ""))
		a := ormtest.MustNewEntity(t, jt.Articles, map[string]any{"title": "By mariano", "author_id": 1})
		if saved, err := jt.Articles.Save(ctx, a); err != nil || saved {
			t.Errorf("author 1 is not larry: saved %v, %v", saved, err)
		}
		a = ormtest.MustNewEntity(t, jt.Articles, map[string]any{"title": "By larry", "author_id": 3})
		if saved, err := jt.Articles.Save(ctx, a); err != nil || !saved {
			t.Errorf("author 3 is larry: saved %v, %v; errors %v", saved, err, a.Errors())
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testBelongsToManyEagerLoadingNoHydration
// A belongsToMany's sort orders each source's targets (here by the
// junction's tag_id), and rows carry the junction row; a contain's
// conditions narrow the targets read.
func TestBelongsToManyEagerLoadingNoHydration(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsToMany(jt.Articles, "Tags", jt.Tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id", Sort: "tag_id"})
		ctx := context.Background()
		tag := func(id, article int64, name string) map[string]any {
			return map[string]any{"id": id, "name": name, "_joinData": map[string]any{"article_id": article, "tag_id": id}}
		}
		article := func(id, author int64, title string, tags ...map[string]any) map[string]any {
			if tags == nil {
				tags = []map[string]any{}
			}
			return map[string]any{"id": id, "author_id": author, "title": title + " Article", "body": title + " Article Body", "published": "Y", "tags": tags}
		}
		rows, err := jt.Articles.Find().Contain("Tags").OrderByAsc("Articles.id").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{
			article(1, 1, "First", tag(1, 1, "tag1"), tag(2, 1, "tag2")),
			article(2, 3, "Second", tag(1, 2, "tag1"), tag(3, 2, "tag3")),
			article(3, 1, "Third"),
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v\nwant %#v", rows, want)
		}
		rows, err = jt.Articles.Find().ContainWithOptions("Tags", orm.ContainOptions{Conditions: map[string]any{"Tags.id": 3}}).
			OrderByAsc("Articles.id").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want = []map[string]any{
			article(1, 1, "First"),
			article(2, 3, "Second", tag(3, 2, "tag3")),
			article(3, 1, "Third"),
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("conditions: rows = %#v\nwant %#v", rows, want)
		}
	})
}

// An association's sort decides the order of each source's targets unless
// a contain gives its own: descending tag ids for the association, then
// ascending names for one contain.
func TestAssociationSort(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsToMany(jt.Articles, "Tags", jt.Tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id", Sort: map[string]any{"Tags.id": "DESC"}})
		orm.AddHasMany(jt.Authors, "Articles", jt.Articles, orm.HasManyConfig{Sort: map[string]any{"Articles.id": "DESC"}})
		ctx := context.Background()
		a, err := jt.Articles.Find().Where(map[string]any{"Articles.id": 1}).Contain("Tags").First(ctx)
		if err != nil || a == nil {
			t.Fatal(a, err)
		}
		if got := joinTagIDs(a.Tags); !slices.Equal(got, []int{2, 1}) {
			t.Errorf("tags %v, want [2 1]", got)
		}
		a, err = jt.Articles.Find().Where(map[string]any{"Articles.id": 1}).
			ContainWithOptions("Tags", orm.ContainOptions{Sort: map[string]any{"Tags.name": "ASC"}}).First(ctx)
		if err != nil || a == nil {
			t.Fatal(a, err)
		}
		if got := joinTagIDs(a.Tags); !slices.Equal(got, []int{1, 2}) {
			t.Errorf("contain sort: tags %v, want [1 2]", got)
		}
		au, err := jt.Authors.Find().Where(map[string]any{"Authors.id": 1}).Contain("Articles").First(ctx)
		if err != nil || au == nil {
			t.Fatal(au, err)
		}
		if got := articleIDs([]ormtest.JoinAuthor{*au}); !slices.Equal(got, []int{3, 1}) {
			t.Errorf("articles %v, want [3 1]", got)
		}
	})
}

// A table's own finder is found by name, without regard to case, before
// the behaviors' and before "all"; its error reaches the query's result,
// and HasFinder knows it.
func TestTableFinders(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		addArticleFinders(jt.Articles)
		ctx := context.Background()
		n, err := jt.Articles.Find().Find("PUBLISHED", "Second Article").Count(ctx)
		if err != nil || n != 1 {
			t.Errorf("published Second Article: %d, %v; want 1", n, err)
		}
		if _, err := jt.Articles.Find().Find("slugged").All(ctx); err == nil || !strings.Contains(err.Error(), "preserveKeys") {
			t.Errorf("slugged without its argument: %v, want its error", err)
		}
		if !jt.Articles.HasFinder("published") || !jt.Articles.HasFinder("All") || jt.Articles.HasFinder("nope") {
			t.Error("HasFinder")
		}
		if _, err := jt.Articles.Find().Find("nope").All(ctx); !errors.Is(err, orm.ErrUnknownFinder) {
			t.Errorf("unknown finder: %v", err)
		}
		jt.Tags.AddFinder("all", func(q *orm.Query[ormtest.JoinTag], _ ...any) (*orm.Query[ormtest.JoinTag], error) {
			return q.Where(map[string]any{"Tags.id": 2}), nil
		})
		if n, err := jt.Tags.Find().Find("all").Count(ctx); err != nil || n != 1 {
			t.Errorf("own all: %d, %v; want 1", n, err)
		}
	})
}

// joinTagIDs returns the ids of tags in order.
func joinTagIDs(tags []ormtest.JoinTag) []int {
	ids := make([]int, len(tags))
	for i, tag := range tags {
		ids[i] = tag.ID
	}
	return ids
}

// A finder that contains an association keeps it when the finder reads a
// select-loaded association, and contains given with the call are added to
// it (SelectLoader::_buildQuery calls contain() only with what it is given,
// which merges): an author's articles read by "withAuthor" carry their
// author, and with "Articles.Tags" their tags as well.
func TestContainFinderKeepsItsContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := containAuthors(t, kind, dsn)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{})
		orm.AddBelongsToMany(jt.Articles, "Tags", jt.Tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id", Sort: "Tags.id"})
		jt.Articles.AddFinder("withAuthor", func(q *orm.Query[ormtest.JoinArticle], _ ...any) (*orm.Query[ormtest.JoinArticle], error) {
			return q.Contain("Authors").OrderByAsc("Articles.id"), nil
		})
		ctx := context.Background()
		check := func(label string, a *ormtest.JoinAuthor, wantTags [][]int) {
			t.Helper()
			if got := articleIDs([]ormtest.JoinAuthor{*a}); !slices.Equal(got, []int{1, 3}) {
				t.Fatalf("%s: articles %v, want [1 3]", label, got)
			}
			for i, art := range a.Articles {
				if art.Author == nil || art.Author.ID != 1 {
					t.Errorf("%s: article %d author %+v, want 1", label, art.ID, art.Author)
				}
				if got := joinTagIDs(art.Tags); !slices.Equal(got, wantTags[i]) {
					t.Errorf("%s: article %d tags %v, want %v", label, art.ID, got, wantTags[i])
				}
			}
		}
		a, err := jt.Authors.Find().Where(map[string]any{"Authors.id": 1}).
			ContainWithOptions("Articles", orm.ContainOptions{Finder: "withAuthor"}).First(ctx)
		if err != nil || a == nil {
			t.Fatal(a, err)
		}
		check("finder only", a, [][]int{{}, {}})
		a, err = jt.Authors.Find().Where(map[string]any{"Authors.id": 1}).
			ContainWithOptions("Articles", orm.ContainOptions{Finder: "withAuthor"}).Contain("Articles.Tags").First(ctx)
		if err != nil || a == nil {
			t.Fatal(a, err)
		}
		check("with nested", a, [][]int{{1, 2}, {}})
	})
}
