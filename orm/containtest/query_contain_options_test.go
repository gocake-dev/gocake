package containtest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// optAuthor is the Authors fixture with a hasOne article.
type optAuthor struct {
	orm.Entity
	ID      int
	Name    string
	Article *ormtest.JoinArticle
}

// Ports: ORM/Query/SelectQueryTest::testContainWithCustomJoinType
// A contain's join type and conditions make the join itself filter the
// main query: an INNER join on author 3 finds only that author's article,
// so a page can list the articles of one author with the author loaded.
func TestContainWithCustomJoinType(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{})
		articles, err := jt.Articles.Find().ContainWithOptions("Authors", orm.ContainOptions{
			JoinType:   database.JoinInner,
			Conditions: map[string]any{"Authors.id": 3},
		}).All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(articles) != 1 || articles[0].Author == nil || articles[0].Author.ID != 3 {
			t.Fatalf("articles = %+v, want one with author 3", articles)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testContainWithStrategyOverride
// A contain may read a joined association with a query of its own
// instead: the association's INNER join no longer filters the articles,
// and its conditions only decide which authors are loaded.
func TestContainWithStrategyOverride(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{JoinType: database.JoinInner})
		articles, err := jt.Articles.Find().ContainWithOptions("Authors", orm.ContainOptions{
			Strategy:   orm.StrategySelect,
			Conditions: map[string]any{"Authors.id": 3},
		}).OrderByAsc("Articles.id").All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(articles) != 3 {
			t.Fatalf("found %d articles, want 3", len(articles))
		}
		if articles[1].Author == nil || articles[1].Author.ID != 3 {
			t.Errorf("article 2 author = %+v, want 3", articles[1].Author)
		}
		if articles[0].Author != nil || articles[2].Author != nil {
			t.Errorf("articles 1 and 3 have authors %+v, %+v; want nil", articles[0].Author, articles[2].Author)
		}
	})
}

// The other way round: a contain joins a belongsTo configured to be read
// by a query of its own, so that the main query is filtered by it; and a
// strategy other than join, select or subquery fails the query.
func TestContainStrategyJoinOverride(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{Strategy: orm.StrategySelect})
		ctx := context.Background()
		articles, err := jt.Articles.Find().ContainWithOptions("Authors", orm.ContainOptions{
			Strategy: orm.StrategyJoin, JoinType: database.JoinInner,
		}).Where(map[string]any{"Authors.name": "larry"}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(articles) != 1 || articles[0].ID != 2 || articles[0].Author == nil || articles[0].Author.Name != "larry" {
			t.Fatalf("articles = %+v, want article 2 by larry", articles)
		}
		if _, err := jt.Articles.Find().ContainWithOptions("Authors", orm.ContainOptions{Strategy: "lateral"}).All(ctx); err == nil {
			t.Error("an invalid strategy is no error")
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testContainWithQueryBuilderHasManyError
// A hasMany's rows are matched to their sources by the foreign key, so
// containing one without it is an error rather than rows given to the
// wrong source.
func TestContainWithQueryBuilderHasManyError(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := containAuthors(t, kind, dsn)
		_, err := jt.Authors.Find().ContainWithOptions("Articles", orm.ContainOptions{
			NoForeignKey: true,
			QueryBuilder: func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Articles.id": 1})
			},
		}).All(context.Background())
		if !errors.Is(err, orm.ErrNoForeignKey) {
			t.Fatalf("err = %v, want ErrNoForeignKey", err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testContainWithQueryBuilderJoinableAssociation
// Without the key condition a joined hasOne or belongsTo is joined on the
// builder's conditions alone: every source gets the one row they pick
// (here article 1 and author 1), as for a "featured" row shown with each.
func TestContainWithQueryBuilderJoinableAssociation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		ctx := context.Background()
		authors := orm.NewTable[optAuthor](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: jt.Name})
		orm.AddHasOne(authors, "Articles", jt.Articles, orm.HasOneConfig{})
		got, err := authors.Find().ContainWithOptions("Articles", orm.ContainOptions{
			NoForeignKey: true,
			QueryBuilder: func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Articles.id": 1})
			},
		}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 4 {
			t.Fatalf("found %d authors, want 4", len(got))
		}
		for _, a := range got {
			if a.Article == nil || a.Article.ID != 1 {
				t.Errorf("author %d: article %+v, want 1", a.ID, a.Article)
			}
		}

		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{})
		articles, err := jt.Articles.Find().ContainWithOptions("Authors", orm.ContainOptions{
			NoForeignKey: true,
			QueryBuilder: func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Authors.id": 1})
			},
		}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(articles) == 0 || articles[0].Author == nil || articles[0].Author.ID != 1 {
			t.Fatalf("articles = %+v, want author 1 on the first", articles)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testCountWithContain
// Counting a query that joins a contained association with a narrowed
// column list counts the main rows, so a paginator's total is right.
func TestCountWithContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{})
		n, err := jt.Articles.Find().ContainWithOptions("Authors", orm.ContainOptions{Fields: []string{"name"}}).Count(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n != 3 {
			t.Errorf("count = %d, want 3", n)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testHasManyEagerLoadingFieldsAndOrderNoHydration
// A contain's fields and sort narrow and order the rows read for each
// source: an author list can show its articles' titles, newest first,
// without reading their bodies.
func TestContainFieldsAndSortRows(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := containAuthors(t, kind, dsn)
		rows, err := jt.Authors.Find().ContainWithOptions("Articles", orm.ContainOptions{
			Fields: []string{"title", "author_id"},
			Sort:   map[string]any{"Articles.id": "DESC"},
		}).OrderByAsc("Authors.id").AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		article := func(title string, author int64) map[string]any {
			return map[string]any{"title": title, "author_id": author}
		}
		want := []map[string]any{
			{"id": int64(1), "name": "mariano", "articles": []map[string]any{article("Third Article", 1), article("First Article", 1)}},
			{"id": int64(2), "name": "nate", "articles": []map[string]any{}},
			{"id": int64(3), "name": "larry", "articles": []map[string]any{article("Second Article", 3)}},
			{"id": int64(4), "name": "garrett", "articles": []map[string]any{}},
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v\nwant %#v", rows, want)
		}
	})
}

// Options given for one association in several calls merge: the later
// call's options win where it sets them, the earlier ones are kept where
// it does not, and the fields of a joined contain narrow what it reads.
func TestContainOptionsMerge(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{})
		articles, err := jt.Articles.Find().
			ContainWithOptions("Authors", orm.ContainOptions{JoinType: database.JoinInner, Conditions: map[string]any{"Authors.id": 1}}).
			ContainWithOptions("Authors", orm.ContainOptions{Conditions: map[string]any{"Authors.id": 3}, Fields: []string{"id"}}).
			All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(articles) != 1 || articles[0].Author == nil || articles[0].Author.ID != 3 {
			t.Fatalf("articles = %+v, want one by author 3", articles)
		}
		if articles[0].Author.Name != "" {
			t.Errorf("author name %q read, want only the id", articles[0].Author.Name)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testAutoFieldsWithAssociations, ORM/Query/SelectQueryTest::testAutoFieldsWithContainQueryBuilder
// A computed column beside every column still loads the joined author:
// auto fields keep the contain's columns too. An expression the contain's
// builder selects under its own alias (with auto fields, beside the
// author's columns) is read at the top level of the row, as CakePHP
// aliases it, so a listing can add a computed value of the author.
func TestAutoFieldsWithContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{})
		ctx := context.Background()
		row, err := jt.Articles.Find().SelectAs("my_field", "(SELECT 2 + 2)").EnableAutoFields(true).
			Contain("Authors").OrderByAsc("Articles.id").FirstRowOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(row["my_field"]) != "4" {
			t.Errorf("my_field = %#v, want 4", row["my_field"])
		}
		if row["title"] != "First Article" {
			t.Errorf("title = %v, want First Article", row["title"])
		}
		author, ok := row["author"].(map[string]any)
		if !ok || author["name"] != "mariano" {
			t.Errorf("author = %#v, want mariano's row", row["author"])
		}

		row, err = jt.Articles.Find().SelectAs("my_field", "(SELECT 2 + 2)").EnableAutoFields(true).
			ContainWith("Authors", func(q orm.AnyQuery) orm.AnyQuery {
				return q.SelectAs("computed", "(SELECT 2 + 20)").EnableAutoFields(true)
			}).OrderByAsc("Articles.id").FirstRowOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(row["my_field"]) != "4" {
			t.Errorf("my_field = %#v, want 4", row["my_field"])
		}
		if row["title"] != "First Article" {
			t.Errorf("title = %v, want First Article", row["title"])
		}
		author, ok = row["author"].(map[string]any)
		if !ok || author["name"] != "mariano" {
			t.Errorf("author = %#v, want mariano's row", row["author"])
		}
		if fmt.Sprint(row["computed"]) != "22" {
			t.Errorf("row = %v, want computed 22 at the top level", row)
		}
	})
}

// Ports: ORM/Query/QueryRegressionTest::testCountWithContain
// Count keeps a joined contain's INNER join and its builder's conditions:
// only the articles of author 1 are counted, so a page counts what it
// lists.
func TestCountWithJoinedContainConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{JoinType: database.JoinInner})
		n, err := jt.Articles.Find().ContainWith("Authors", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Authors.id": 1})
		}).Count(context.Background())
		if err != nil || n != 2 {
			t.Errorf("Count = %d, %v; want 2", n, err)
		}
	})
}
