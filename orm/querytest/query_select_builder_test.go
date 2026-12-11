package querytest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// writtenArticle is an article whose author is held under an association
// named unlike the authors table's alias.
type writtenArticle struct {
	orm.Entity
	ID       int
	AuthorID *int
	Title    string
	Writer   *ormtest.JoinAuthor
	Remarks  []ormtest.JoinComment
	Tags     []ormtest.JoinTag
	Matching struct {
		Writers *ormtest.JoinAuthor
		Tags    *ormtest.JoinTag
	} `orm:"_matchingData"`
}

// A builder of Matching, InnerJoinWith, LeftJoinWith or a contain that
// selects a table or an association reads that table's columns under the
// alias the join gives it, SelectQuery::select(Table) expanding at once:
// a page that narrows a joined table to "all of its columns" must get the
// joined row, not an error, and its primary key counts as selected.
func TestSelectTableInsideJoinBuilders(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := ormtest.SeedJoins(t, kind, dsn)
		articles := orm.NewTable[writtenArticle](orm.TableConfig{Alias: "Articles", Connection: tables.Name})
		orm.AddBelongsTo(articles, "Writers", tables.Authors, orm.BelongsToConfig{ForeignKey: []string{"author_id"}})
		orm.AddBelongsToMany(articles, "Tags", tables.Tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id"})
		orm.AddHasMany(articles, "Remarks", tables.Comments, orm.HasManyConfig{ForeignKey: []string{"article_id"}})
		writers, err := articles.GetAssociation("Writers")
		if err != nil {
			t.Fatal(err)
		}
		tags, err := articles.GetAssociation("Tags")
		if err != nil {
			t.Fatal(err)
		}
		remarks, err := articles.GetAssociation("Remarks")
		if err != nil {
			t.Fatal(err)
		}

		// Matching: the table and the association, each under "Writers".
		for name, selected := range map[string]any{"table": tables.Authors, "association": writers} {
			found, err := articles.Find().Select("Articles.id").
				Matching("Writers", func(q orm.AnyQuery) orm.AnyQuery { return q.Select(selected) }).
				OrderByAsc("Articles.id").All(ctx)
			if err != nil {
				t.Fatalf("matching, %s: %v", name, err)
			}
			if len(found) != 3 {
				t.Fatalf("matching, %s: %d articles, want 3", name, len(found))
			}
			w := found[1].Matching.Writers
			if w == nil || w.ID != 3 || w.Name != "larry" {
				t.Errorf("matching, %s: second article's writer %+v, want larry (3)", name, w)
			}
		}

		// Matching a belongsToMany: the target's columns under "Tags".
		tagged, err := articles.Find().Select("Articles.id").
			Matching("Tags", func(q orm.AnyQuery) orm.AnyQuery { return q.Select(tags) }).
			OrderByAsc("Articles.id").OrderByAsc("Tags.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(tagged) != 4 || tagged[1].Matching.Tags == nil || tagged[1].Matching.Tags.Name != "tag2" {
			t.Errorf("matching tags: %d rows, second %+v; want 4, tag2", len(tagged), tagged)
		}

		// InnerJoinWith and LeftJoinWith read the selected columns as
		// "Writers__<column>", which a row holds under _matchingData.
		for name, join := range map[string]func(*orm.Query[writtenArticle], string, ...orm.QueryBuilder) *orm.Query[writtenArticle]{
			"inner": (*orm.Query[writtenArticle]).InnerJoinWith,
			"left":  (*orm.Query[writtenArticle]).LeftJoinWith,
		} {
			q := articles.Find().Select("Articles.id").OrderByAsc("Articles.id")
			rows, err := join(q, "Writers", func(q orm.AnyQuery) orm.AnyQuery { return q.Select(writers) }).AllRows(ctx)
			if err != nil {
				t.Fatalf("%s join: %v", name, err)
			}
			if len(rows) != 3 {
				t.Fatalf("%s join: %d rows, want 3", name, len(rows))
			}
			got := rowMap(t, rowMap(t, rows[1], "_matchingData"), "Writers")
			if toInt(got["id"]) != 3 || got["name"] != "larry" {
				t.Errorf("%s join: second row's writer %v, want larry (3)", name, got)
			}
		}

		// A joined contain (belongsTo) and a contain read by its own
		// query (hasMany, whose query reads comments as "Comments").
		found, err := articles.Find().
			ContainWith("Writers", func(q orm.AnyQuery) orm.AnyQuery { return q.Select(tables.Authors) }).
			ContainWith("Remarks", func(q orm.AnyQuery) orm.AnyQuery { return q.Select(remarks) }).
			OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 3 || found[1].Writer == nil || found[1].Writer.Name != "larry" {
			t.Fatalf("contain: %+v, want the second article's writer larry", found)
		}
		if len(found[0].Remarks) != 1 || found[0].Remarks[0].Comment != "First Comment for First Article" {
			t.Errorf("contain: first article's remarks %+v", found[0].Remarks)
		}
	})
}

// rowMap returns row[key] as a map, failing the test when it is not one.
func rowMap(t *testing.T, row map[string]any, key string) map[string]any {
	t.Helper()
	m, ok := row[key].(map[string]any)
	if !ok {
		t.Fatalf("row %v: %q is %T, want a map", row, key, row[key])
	}
	return m
}

// toInt converts an integer read from any driver to int.
func toInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int32:
		return int(n)
	case int64:
		return int(n)
	}
	return -1
}
