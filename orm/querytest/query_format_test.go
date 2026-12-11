package querytest

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// fmtAuthor is an author with a field only formatters fill.
type fmtAuthor struct {
	orm.Entity
	ID     int
	Name   string
	IDCopy int `orm:"id_copy,virtual"`
}

// fmtArticle is an article with a field only formatters fill.
type fmtArticle struct {
	orm.Entity
	ID       int
	AuthorID *int
	Title    string
	IDCopy   int `orm:"id_copy,virtual"`
	Author   *fmtAuthor
}

// fmtArticleTag is a row of articles_tags with its article.
type fmtArticleTag struct {
	orm.Entity
	ArticleID int
	TagID     int
	Article   *fmtArticle
}

// copyIDs are the two formatters of testFormatBelongsToRecords: the
// first copies the id, the second adds two, so the result shows both ran
// in order.
func copyIDs[E any](id func(*E) int, idCopy func(*E) *int) (orm.Formatter[E], orm.Formatter[E]) {
	first := func(list []E, _ orm.AnyQuery) []E {
		for i := range list {
			*idCopy(&list[i]) = id(&list[i])
		}
		return list
	}
	second := func(list []E, _ orm.AnyQuery) []E {
		for i := range list {
			*idCopy(&list[i]) += 2
		}
		return list
	}
	return first, second
}

// formatIDs is a contain builder adding copyIDs' formatters to a query of
// E.
func formatIDs[E any](t *testing.T, id func(*E) int, idCopy func(*E) *int) orm.QueryBuilder {
	return func(q orm.AnyQuery) orm.AnyQuery {
		typed, ok := orm.QueryOf[E](q)
		if !ok {
			t.Fatalf("QueryOf: %T is not a query of %T", q, *new(E))
		}
		first, second := copyIDs(id, idCopy)
		return typed.FormatResults(first, orm.FormatAppend).FormatResults(second, orm.FormatAppend).Any()
	}
}

// freshJoinTables returns new tables on the fixtures of jt, without its
// associations and listeners.
func freshJoinTables(jt ormtest.JoinTables) ormtest.JoinTables {
	return ormtest.JoinTables{
		Authors:  orm.NewTable[ormtest.JoinAuthor](orm.TableConfig{Alias: "Authors", Connection: jt.Name}),
		Articles: orm.NewTable[ormtest.JoinArticle](orm.TableConfig{Alias: "Articles", Connection: jt.Name}),
		Tags:     orm.NewTable[ormtest.JoinTag](orm.TableConfig{Alias: "Tags", Connection: jt.Name}),
		Comments: orm.NewTable[ormtest.JoinComment](orm.TableConfig{Alias: "Comments", Connection: jt.Name}),
		Name:     jt.Name,
	}
}

// Ports: ORM/Query/SelectQueryTest::testResultFormatterReceivesTheQueryObject
// A formatter gets the query it formats the results of, so one formatter
// can serve several queries and read what each asked for; First runs a
// copy, but the formatter still sees the query First was called on.
func TestResultFormatterReceivesTheQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		var got orm.AnyQuery
		q := jt.Authors.Find().FormatResults(func(list []ormtest.JoinAuthor, q orm.AnyQuery) []ormtest.JoinAuthor {
			got = q
			return list
		}, orm.FormatAppend)
		if _, err := q.FirstOrFail(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got != q.Any() {
			t.Errorf("the formatter got %v, not the query", got)
		}
		if typed, ok := orm.QueryOf[ormtest.JoinAuthor](got); !ok || typed != q {
			t.Errorf("QueryOf = %p, %v; want %p", typed, ok, q)
		}
		if _, ok := orm.QueryOf[ormtest.JoinArticle](got); ok {
			t.Error("QueryOf accepted a query of another entity")
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testResultFormatterReceivesTheSourceQueryForJoinedAssociationsWhenUsingBeforeFind, ORM/Query/SelectQueryTest::testResultFormatterReceivesTheSourceQueryForJoinedAssociationWhenUsingContainCallables
// A belongsTo read by a join has no query of its own that runs: the
// formatters its query was given (by a Model.beforeFind listener on the
// target table, or by the contain's builder) run on the joined entities
// with the source query, the one that read them.
func TestJoinedContainFormatterReceivesTheSourceQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		capture := func(target *orm.AnyQuery, source *orm.AnyQuery) func(*orm.Query[ormtest.JoinAuthor]) {
			return func(q *orm.Query[ormtest.JoinAuthor]) {
				*target = q.Any()
				q.FormatResults(func(list []ormtest.JoinAuthor, q orm.AnyQuery) []ormtest.JoinAuthor {
					*source = q
					return list
				}, orm.FormatAppend)
			}
		}
		check := func(name string, query *orm.Query[ormtest.JoinArticle], target, source orm.AnyQuery) {
			t.Helper()
			if target == nil || source == nil {
				t.Fatalf("%s: target %v, source %v", name, target, source)
			}
			if target == source {
				t.Errorf("%s: the formatter got the association's query", name)
			}
			if target == query.Any() {
				t.Errorf("%s: the association's query is the source query", name)
			}
			if source != query.Any() {
				t.Errorf("%s: the formatter got %v, not the source query", name, source)
			}
		}

		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{})
		var target, source orm.AnyQuery
		jt.Authors.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.JoinAuthor], _ bool) error {
			capture(&target, &source)(q)
			return nil
		})
		query := jt.Articles.Find().Contain("Authors")
		if _, err := query.FirstOrFail(ctx); err != nil {
			t.Fatal(err)
		}
		check("beforeFind", query, target, source)

		jt = freshJoinTables(jt)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{})
		target, source = nil, nil
		query = jt.Articles.Find().ContainWith("Authors", func(q orm.AnyQuery) orm.AnyQuery {
			typed, _ := orm.QueryOf[ormtest.JoinAuthor](q)
			capture(&target, &source)(typed)
			return q
		})
		if _, err := query.FirstOrFail(ctx); err != nil {
			t.Fatal(err)
		}
		check("builder", query, target, source)
	})
}

// Ports: ORM/Query/SelectQueryTest::testResultFormatterReceivesTheTargetQueryForNonJoinedAssociationsWhenUsingBeforeFind, ORM/Query/SelectQueryTest::testResultFormatterReceivesTheTargetQueryForNonJoinedAssociationsWhenUsingContainCallables
// A belongsToMany is read by a query of its own, which runs its own
// formatters: they get that query, not the source query.
func TestSelectedContainFormatterReceivesTheTargetQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		capture := func(target *orm.AnyQuery, source *orm.AnyQuery) func(*orm.Query[ormtest.JoinTag]) {
			return func(q *orm.Query[ormtest.JoinTag]) {
				*target = q.Any()
				q.FormatResults(func(list []ormtest.JoinTag, q orm.AnyQuery) []ormtest.JoinTag {
					*source = q
					return list
				}, orm.FormatAppend)
			}
		}
		check := func(name string, query *orm.Query[ormtest.JoinArticle], target, source orm.AnyQuery) {
			t.Helper()
			if target == nil || source == nil {
				t.Fatalf("%s: target %v, source %v", name, target, source)
			}
			if target == query.Any() || source == query.Any() {
				t.Errorf("%s: the source query reached the association's formatter", name)
			}
			if source != target {
				t.Errorf("%s: the formatter got %v, not the association's query %v", name, source, target)
			}
		}

		jt := ormtest.SeedJoins(t, kind, dsn)
		ormtest.TagArticles(jt)
		var target, source orm.AnyQuery
		jt.Tags.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.JoinTag], _ bool) error {
			capture(&target, &source)(q)
			return nil
		})
		query := jt.Articles.Find().Find("all").Contain("Tags")
		if _, err := query.FirstOrFail(ctx); err != nil {
			t.Fatal(err)
		}
		check("beforeFind", query, target, source)

		jt = freshJoinTables(jt)
		ormtest.TagArticles(jt)
		target, source = nil, nil
		query = jt.Articles.Find().ContainWith("Tags", func(q orm.AnyQuery) orm.AnyQuery {
			typed, _ := orm.QueryOf[ormtest.JoinTag](q)
			capture(&target, &source)(typed)
			return q
		})
		if _, err := query.FirstOrFail(ctx); err != nil {
			t.Fatal(err)
		}
		check("builder", query, target, source)
	})
}

// Ports: ORM/Query/SelectQueryTest::testFormatBelongsToRecords
// The formatters of a joined belongsTo run in order on the authors the
// join read, before the articles' own formatters, so a page can show a
// value computed for each article's author.
func TestFormatBelongsToRecords(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		authors := orm.NewTable[fmtAuthor](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: jt.Name})
		articles := orm.NewTable[fmtArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: jt.Name})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
		var seen []int
		got, err := articles.Find().
			ContainWith("Authors", formatIDs(t, func(a *fmtAuthor) int { return a.ID }, func(a *fmtAuthor) *int { return &a.IDCopy })).
			FormatResults(func(list []fmtArticle, _ orm.AnyQuery) []fmtArticle {
				for _, a := range list {
					seen = append(seen, a.Author.IDCopy)
				}
				return list
			}, orm.FormatAppend).
			OrderByAsc("Articles.id").
			All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		combined := map[int]int{}
		for _, a := range got {
			combined[a.ID] = a.Author.IDCopy
		}
		if want := map[int]int{1: 3, 2: 5, 3: 3}; !reflect.DeepEqual(combined, want) {
			t.Errorf("id => author.idCopy = %v, want %v", combined, want)
		}
		if want := []int{3, 5, 3}; !reflect.DeepEqual(seen, want) {
			t.Errorf("the articles' formatter saw %v, want %v (the authors formatted first)", seen, want)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testFormatDeepAssociationRecords
// Formatters reach joined associations at any depth: those of an
// article joined to a tagging and of the author joined to that article
// both run.
func TestFormatDeepAssociationRecords(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		authors := orm.NewTable[fmtAuthor](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: jt.Name})
		articles := orm.NewTable[fmtArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: jt.Name})
		taggings := orm.NewTable[fmtArticleTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: jt.Name})
		orm.AddBelongsTo(taggings, "Articles", articles, orm.BelongsToConfig{})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
		got, err := taggings.Find().
			ContainWith("Articles", formatIDs(t, func(a *fmtArticle) int { return a.ID }, func(a *fmtArticle) *int { return &a.IDCopy })).
			ContainWith("Articles.Authors", formatIDs(t, func(a *fmtAuthor) int { return a.ID }, func(a *fmtAuthor) *int { return &a.IDCopy })).
			OrderByAsc("ArticlesTags.article_id").
			OrderByAsc("ArticlesTags.tag_id").
			All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, r := range got {
			lines = append(lines, fmt.Sprintf("%d - %d - %d", r.TagID, r.Article.IDCopy, r.Article.Author.IDCopy))
		}
		if want := []string{"1 - 3 - 3", "2 - 3 - 3", "1 - 4 - 5", "3 - 4 - 5"}; !reflect.DeepEqual(lines, want) {
			t.Errorf("got %v, want %v", lines, want)
		}
	})
}

// A formatter of a joined association must give back one entity for each
// it got, since each goes back into its source; one that filters is an
// error rather than a silent mix-up of authors and articles. Articles
// whose author the LEFT join did not find are left out of what it gets.
func TestJoinedFormatterMustKeepTheCount(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{})
		if _, err := jt.Articles.UpdateAll(ctx, map[string]any{"author_id": nil}, map[string]any{"id": 2}); err != nil {
			t.Fatal(err)
		}
		counted := 0
		count := func(q orm.AnyQuery) orm.AnyQuery {
			typed, _ := orm.QueryOf[ormtest.JoinAuthor](q)
			return typed.FormatResults(func(list []ormtest.JoinAuthor, _ orm.AnyQuery) []ormtest.JoinAuthor {
				counted = len(list)
				return list
			}, orm.FormatAppend).Any()
		}
		if _, err := jt.Articles.Find().ContainWith("Authors", count).All(ctx); err != nil || counted != 2 {
			t.Fatalf("the formatter got %d authors (want 2), %v", counted, err)
		}
		drop := func(q orm.AnyQuery) orm.AnyQuery {
			typed, _ := orm.QueryOf[ormtest.JoinAuthor](q)
			return typed.FormatResults(func(list []ormtest.JoinAuthor, _ orm.AnyQuery) []ormtest.JoinAuthor { return list[1:] }, orm.FormatAppend).Any()
		}
		if _, err := jt.Articles.Find().ContainWith("Authors", drop).All(ctx); err == nil {
			t.Error("a formatter dropping a joined author is not an error")
		}
	})
}
