package querytest

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/collection"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// rsfArticle is an article with the one comment hasOne loads.
type rsfArticle struct {
	orm.Entity
	ID      int
	Title   string
	Comment *ormtest.JoinComment
}

// rsfAuthor is an author whose name may be NULL.
type rsfAuthor struct {
	orm.Entity
	ID   int
	Name *string
}

// rsfAuthoredArticle is an article whose author has a nullable name.
type rsfAuthoredArticle struct {
	orm.Entity
	ID       int
	AuthorID *int
	Title    string
	Author   *rsfAuthor
}

// A query's result counts its rows, gives its first one and lists them
// all; its debug view is the count and the entities, so a dump of a page's
// result shows what the page will render.
//
// Ports: ORM/ResultSetFactoryTest::testDebugInfo, ORM/Query/QueryRegressionTest::testFirstOnResultSet
func TestResultSetCountFirstAndDebugInfo(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, _ := rsArticles(t, kind, dsn)
		results, err := articles.Find().OrderByAsc("Articles.id").All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		rs := collection.New(results)
		if rs.Count() != 3 || len(rs.ToList()) != 3 {
			t.Fatalf("Count = %d, ToList has %d, want 3", rs.Count(), len(rs.ToList()))
		}
		if first, ok := rs.First(); !ok || rsColumns(first) != rsColumns(rsFixture[0]) {
			t.Errorf("First = %+v, %v", first, ok)
		}
		info := rs.DebugInfo(-1)
		if info.Count != 3 || len(info.Items) != 3 ||
			!rsEqual([]rsArticle{info.Items[0], info.Items[1], info.Items[2]}, results) {
			t.Errorf("DebugInfo = %+v, want the 3 results", info)
		}
	})
}

// A contained belongsTo whose row is gone is nil, not an empty entity, in
// both hydrated and plain results: a template tests the property for nil
// before it prints the associated record.
//
// Ports: ORM/ResultSetFactoryTest::testBelongsToEagerLoaderLeavesEmptyAssociation
func TestBelongsToContainLeavesMissingRowNil(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(tables.Comments, "Articles", tables.Articles, orm.BelongsToConfig{})
		ctx := context.Background()
		if _, err := tables.Articles.DeleteAll(ctx, map[string]any{}); err != nil {
			t.Fatal(err)
		}

		row, err := tables.Comments.Find().Where(map[string]any{"Comments.id": 1}).
			Contain("Articles").FirstRow(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if row["id"] != int64(1) || row["comment"] == "" {
			t.Errorf("row = %v", row)
		}
		if article, ok := row["article"]; !ok || article != nil {
			t.Errorf("row[article] = %v (present %v), want nil", article, ok)
		}

		comment, err := tables.Comments.Get(ctx, 1, orm.GetOptions{Options: orm.FindOptions{Contain: []string{"Articles"}}})
		if err != nil {
			t.Fatal(err)
		}
		if comment.Article != nil || comment.ID != 1 || comment.Comment == "" {
			t.Errorf("comment = %+v, want id 1 with no article", comment)
		}
	})
}

// A contained belongsTo read with only a column that is NULL still exists
// when auto fields are off: a NULL name is the author's data, not a
// missing author.
//
// Ports: ORM/ResultSetFactoryTest::testBelongsToEagerLoaderWithAutoFieldsFalse
func TestBelongsToContainWithNullColumnAndNoAutoFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		authors := orm.NewTable[rsfAuthor](orm.TableConfig{Alias: "Authors", Connection: jt.Name})
		articles := orm.NewTable[rsfAuthoredArticle](orm.TableConfig{Alias: "Articles", Connection: jt.Name})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
		ctx := context.Background()

		author, err := authors.NewEntity(ctx, map[string]any{"name": nil})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := authors.Save(ctx, author); err != nil {
			t.Fatal(err)
		}
		article, err := articles.NewEntity(ctx, map[string]any{"author_id": author.ID, "title": "article with author with null name"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := articles.Save(ctx, article); err != nil {
			t.Fatal(err)
		}

		row, err := articles.Find().Select("Articles.id", "Articles.title", "Authors.name").
			Contain("Authors").Where(map[string]any{"Articles.id": article.ID}).
			EnableAutoFields(false).FirstRow(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if row["author"] == nil {
			t.Errorf("row = %v, want an author holding a NULL name", row)
		}
	})
}

// A contained hasOne with no row is nil in both hydrated and plain
// results.
//
// Ports: ORM/ResultSetFactoryTest::testHasOneEagerLoaderLeavesEmptyAssociation
func TestHasOneContainLeavesMissingRowNil(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		articles := orm.NewTable[rsfArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: jt.Name})
		orm.AddHasOne(articles, "Comments", jt.Comments, orm.HasOneConfig{})
		ctx := context.Background()
		if _, err := jt.Comments.DeleteAll(ctx, map[string]any{}); err != nil {
			t.Fatal(err)
		}

		article, err := articles.Get(ctx, 1, orm.GetOptions{Options: orm.FindOptions{Contain: []string{"Comments"}}})
		if err != nil {
			t.Fatal(err)
		}
		if article.Comment != nil || article.ID != 1 || article.Title == "" {
			t.Errorf("article = %+v, want id 1 with no comment", article)
		}

		row, err := articles.Find().Where(map[string]any{"Articles.id": 1}).Contain("Comments").FirstRow(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if comment, ok := row["comment"]; !ok || comment != nil || row["id"] != int64(1) || row["title"] == "" {
			t.Errorf("row = %v, want id 1 with comment nil", row)
		}
	})
}

// A query that selects nothing under its own alias still gives its rows:
// a report selecting only computed columns under another prefix must not
// come back empty.
//
// Ports: ORM/ResultSetFactoryTest::testFetchMissingDefaultAlias
func TestFetchWithoutDefaultAliasColumns(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		ctx := context.Background()
		q := func() *orm.Query[ormtest.JoinComment] {
			return jt.Comments.Find().SelectAs("Other__field", "'test'").
				EnableAutoFields(false).OrderByAsc("Comments.id")
		}
		rows, err := q().AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 {
			t.Fatalf("rows = %v, want 2", rows)
		}
		other, ok := rows[0]["Other"].(map[string]any)
		if !ok || other["field"] != "test" {
			t.Errorf("rows[0] = %v, want Other.field test", rows[0])
		}
		entities, err := q().All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(entities) != 2 {
			t.Errorf("entities = %+v, want 2", entities)
		}
	})
}

// A select that finds no rows is still logged: the query log is where a
// developer looks for why a page came back empty.
//
// Ports: ORM/ResultSetFactoryTest::testQueryLoggingForSelectsWithZeroRows
func TestQueryLoggingSelectWithZeroRows(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, jt := rsArticles(t, kind, dsn)
		c, err := datasource.Get(jt.Name)
		if err != nil {
			t.Fatal(err)
		}
		conn := c.(*database.Connection)
		var buf bytes.Buffer
		conn.SetLogger(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
		defer conn.SetLogger(nil)
		if buf.Len() != 0 {
			t.Fatalf("log before the query: %s", buf.String())
		}

		results, err := articles.Find().Where(map[string]any{"id": 0}).All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 0 {
			t.Errorf("results = %+v, want none", results)
		}
		lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
		if last := lines[len(lines)-1]; !strings.Contains(last, "SELECT") {
			t.Errorf("last log line %q has no SELECT", last)
		}
	})
}
