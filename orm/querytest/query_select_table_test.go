package querytest

import (
	"context"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// exComment is a comment with its published flag.
type exComment struct {
	orm.Entity
	ID        int
	ArticleID int
	Comment   string
	Published *string
}

// exArticle is an article with its comments and author.
type exArticle struct {
	orm.Entity
	ID        int
	AuthorID  int
	Title     string
	Body      *string
	Published string
	Comments  []exComment
	Author    *hyWriter
}

// Ports: ORM/Query/SelectQueryTest::testSelectAllExceptWithContains
// SelectAllExcept works on a contained association's query as on the
// main one: a page can leave a large column out of both the articles and
// their comments, and the keys that link them are still read.
func TestSelectAllExceptWithContains(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		c, _ := datasource.Get(jt.Name)
		conn := c.(*database.Connection)
		if _, err := conn.Execute(context.Background(), "ALTER TABLE comments ADD published VARCHAR(1) DEFAULT 'Y'"); err != nil {
			t.Fatal(err)
		}
		articles := orm.NewTable[exArticle](orm.TableConfig{Alias: "Articles", Connection: jt.Name})
		comments := orm.NewTable[exComment](orm.TableConfig{Alias: "Comments", Connection: jt.Name})
		authors := orm.NewTable[hyWriter](orm.TableConfig{Alias: "Authors", Connection: jt.Name})
		orm.AddHasMany(articles, "Comments", comments, orm.HasManyConfig{})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})

		result, err := articles.Find().
			ContainWith("Comments", func(q orm.AnyQuery) orm.AnyQuery {
				return q.SelectAllExcept([]string{"published"}, false)
			}).
			SelectAllExcept([]string{"body"}, false).
			OrderByAsc("Articles.id").
			First(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Comments) == 0 {
			t.Fatal("the first article has no comments")
		}
		if result.Comments[0].Published != nil {
			t.Errorf("comment published %q, want it left out", *result.Comments[0].Published)
		}
		if result.Body != nil {
			t.Errorf("body %q, want it left out", *result.Body)
		}
		if result.ID == 0 || result.Comments[0].ID == 0 {
			t.Errorf("article id %d, comment id %d: want both read", result.ID, result.Comments[0].ID)
		}
	})
}

// selArticle is an article with a computed field and its author.
type selArticle struct {
	orm.Entity
	ID        int
	AuthorID  int
	Title     string
	Body      string
	Published string
	Foo       int `orm:"foo,virtual"`
	Author    *hyWriter
}

// Ports: ORM/Query/SelectQueryTest::testSelectWithTableAndAssociationInstance
// Selecting a table and an association reads every column of each, so
// that a query adding a computed field can still read the whole entity
// and its joined author without listing their columns: the same result
// as turning auto fields on.
func TestSelectWithTableAndAssociationInstance(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		articles := orm.NewTable[selArticle](orm.TableConfig{Alias: "articles", Table: "articles", Connection: jt.Name})
		authors := orm.NewTable[hyWriter](orm.TableConfig{Alias: "authors", Table: "authors", Connection: jt.Name})
		orm.AddBelongsTo(articles, "authors", authors, orm.BelongsToConfig{})
		assoc, err := articles.GetAssociation("authors")
		if err != nil {
			t.Fatal(err)
		}
		foo := func() database.Expression { return database.NewQueryExpression("1 + 1", nil, "AND") }

		result, err := articles.Find().SelectAs("foo", foo()).Select(articles).Select(assoc).
			Contain("authors").OrderByAsc("articles.id").First(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		expected, err := articles.Find().SelectAs("foo", foo()).EnableAutoFields(true).
			Contain("authors").OrderByAsc("articles.id").First(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		got, want := orm.ToArray(result), orm.ToArray(expected)
		if want["foo"] != 2 || want["author"] == nil {
			t.Fatalf("expected row %v: want foo 2 and the author", want)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("selected %v, want %v", got, want)
		}
	})
}

// TestQueryDebugInfo checks the debugging summary of an ORM query, what
// a developer dumps to see the SQL a query will run with its values and
// what the ORM adds to it: the formatters, contains, association joins,
// custom options and table. (SelectQueryTest::testDebugInfo is declared:
// its hydrate and mapReducers entries have no counterpart in Go.)
func TestQueryDebugInfo(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		authors := orm.NewTable[hyAuthor](orm.TableConfig{Alias: "authors", Table: "authors", Connection: jt.Name})
		articles := orm.NewTable[hyArticle](orm.TableConfig{Alias: "articles", Table: "articles", Connection: jt.Name})
		orm.AddHasMany(authors, "articles", articles, orm.HasManyConfig{})
		q := authors.Find().
			Where(map[string]any{"authors.id >": 1}).
			Matching("articles").
			ApplyOptions(orm.FindOptions{Custom: map[string]any{"foo": "bar"}}).
			FormatResults(func(rows []hyAuthor, _ orm.AnyQuery) []hyAuthor { return rows }, orm.FormatAppend)

		info := q.DebugInfo(t.Context())
		sql, err := q.SQL(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if info.Err != nil || info.SQL != sql || info.Help != database.QueryDebugHelp {
			t.Errorf("sql %q (err %v), want %q", info.SQL, info.Err, sql)
		}
		if len(info.Params) != 1 || info.Params[0].Value != 1 {
			t.Errorf("params %+v, want the one bound 1", info.Params)
		}
		if info.Role != database.RoleWrite || info.Executed {
			t.Errorf("role %q executed %v, want write and not run", info.Role, info.Executed)
		}
		for field, typ := range map[string]string{"authors.id": "integer", "id": "integer", "authors.name": "string", "name": "string"} {
			if info.DefaultTypes[field] != typ {
				t.Errorf("default type of %s %q, want %q", field, info.DefaultTypes[field], typ)
			}
		}
		if info.Formatters != 1 || len(info.Contain) != 0 || !reflect.DeepEqual(info.ExtraOptions, map[string]any{"foo": "bar"}) || info.Repository != orm.AnyTable(authors) {
			t.Errorf("formatters %d contain %v options %v repository %v", info.Formatters, info.Contain, info.ExtraOptions, info.Repository)
		}
		want := []orm.JoinDebugInfo{{Path: "articles", JoinType: database.JoinInner, Fields: true}}
		if !reflect.DeepEqual(info.Matching, want) {
			t.Errorf("matching %+v, want %+v", info.Matching, want)
		}

		if _, err := q.All(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !q.DebugInfo(t.Context()).Executed {
			t.Error("not executed after All")
		}
		broken := authors.Find().Matching("nothing")
		if info := broken.DebugInfo(t.Context()); info.Err == nil || info.SQL != database.QueryIncompleteSQL {
			t.Errorf("an unknown association: sql %q err %v, want the incomplete text and an error", info.SQL, info.Err)
		}
	})
}
