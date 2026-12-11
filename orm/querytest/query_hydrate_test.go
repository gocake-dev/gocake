package querytest

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// hyArticle is CakePHP's Articles fixture with nothing but its columns.
type hyArticle struct {
	orm.Entity
	ID        int
	Title     string
	Body      string
	AuthorID  int
	Published string
}

// hyPiece is the same row hydrated into another entity type, as a table
// with its own entityClass hydrates into that class.
type hyPiece struct {
	orm.Entity
	ID        int
	AuthorID  int
	Title     string
	Body      string
	Published string
}

// hyWriter is CakePHP's Authors fixture with nothing but its columns.
type hyWriter struct {
	orm.Entity
	ID   int
	Name string
}

// hyAuthor is an author with its articles.
type hyAuthor struct {
	orm.Entity
	ID       int
	Name     string
	Articles []hyArticle
}

// hyPost is an article with its author.
type hyPost struct {
	orm.Entity
	ID        int
	AuthorID  int
	Title     string
	Body      string
	Published string
	Author    *hyWriter
}

// hyDeepAuthor is an author with its articles, each with its author.
type hyDeepAuthor struct {
	orm.Entity
	ID       int
	Name     string
	Articles []hyPost
}

// hyLink is a row of articles_tags.
type hyLink struct {
	orm.Entity
	ArticleID int
	TagID     int
}

// hyTag is CakePHP's Tags fixture with its description and creation time,
// and the junction row a belongsToMany read links it by.
type hyTag struct {
	orm.Entity
	ID          int
	Name        string
	JoinData    *hyLink `orm:"_joinData"`
	Description string
	Created     time.Time
}

// hyTagged is an article with its tags.
type hyTagged struct {
	orm.Entity
	ID    int
	Title string
	Tags  []hyTag
}

// mustAll reads a query's entities or fails the test.
func mustAll[E any](t *testing.T, q *orm.Query[E]) []E {
	t.Helper()
	list, err := q.All(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// Ports: ORM/Query/SelectQueryTest::testHydrateSimple, ORM/Query/SelectQueryTest::testHydrateCustomObject
// Every row comes back as an entity of the table's type with its columns
// converted (an integer column an int, text a string), and a second table
// over the same SQL table with another entity type (CakePHP's entityClass)
// hydrates into that type: an application chooses the type a table reads
// into.
func TestHydrateSimple(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		articles := orm.NewTable[hyArticle](orm.TableConfig{Alias: "articles", Table: "articles", Connection: jt.Name})
		results := mustAll(t, articles.Find().OrderByAsc("articles.id"))
		if len(results) != 3 {
			t.Fatalf("%d articles, want 3", len(results))
		}
		want := hyArticle{ID: 1, AuthorID: 1, Title: "First Article", Body: "First Article Body", Published: "Y"}
		if first := results[0]; first.ID != want.ID || first.AuthorID != want.AuthorID || first.Title != want.Title ||
			first.Body != want.Body || first.Published != want.Published {
			t.Errorf("first article %+v", first)
		}

		pieces := orm.NewTable[hyPiece](orm.TableConfig{Alias: "articles", Table: "articles", Connection: jt.Name})
		custom := mustAll(t, pieces.Find().OrderByAsc("articles.id"))
		if len(custom) != 3 {
			t.Fatalf("%d pieces, want 3", len(custom))
		}
		if first := custom[0]; first.ID != 1 || first.AuthorID != 1 || first.Title != "First Article" ||
			first.Body != "First Article Body" || first.Published != "Y" {
			t.Errorf("first piece %+v", first)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testHydrateHasMany, ORM/Query/SelectQueryTest::testHydrateHasManyCustomEntity
// A contained hasMany fills the property with entities of the target
// table's type, in the association's sort order, each holding exactly the
// target's columns: what a page lists under its parent is the full row.
func TestHydrateHasMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		authors := orm.NewTable[hyAuthor](orm.TableConfig{Alias: "authors", Table: "authors", Connection: jt.Name})
		articles := orm.NewTable[hyArticle](orm.TableConfig{Alias: "articles", Table: "articles", Connection: jt.Name})
		orm.AddHasMany(authors, "articles", articles, orm.HasManyConfig{Sort: map[string]string{"articles.id": "asc"}})
		results := mustAll(t, authors.Find().Contain("articles").OrderByAsc("authors.id"))
		first := results[0]
		if len(first.Articles) != 2 {
			t.Fatalf("first author has %d articles, want 2", len(first.Articles))
		}
		for i, want := range []map[string]any{
			{"id": 1, "title": "First Article", "body": "First Article Body", "author_id": 1, "published": "Y"},
			{"id": 3, "title": "Third Article", "body": "Third Article Body", "author_id": 1, "published": "Y"},
		} {
			if got := orm.ToArray(&first.Articles[i]); !reflect.DeepEqual(got, want) {
				t.Errorf("article %d = %v, want %v", i, got, want)
			}
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testHydrateBelongsToMany
// A contained belongsToMany fills the property with tag entities whose
// date-time column is a time.Time and whose junction row is an entity
// under _joinData: a page can show when a tag was made and how it links.
func TestHydrateBelongsToMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		c, _ := datasource.Get(jt.Name)
		conn := c.(*database.Connection)
		for _, stmt := range []string{
			"ALTER TABLE tags ADD description VARCHAR(255)",
			"ALTER TABLE tags ADD created TIMESTAMP NULL",
			"UPDATE tags SET description = 'A big description', created = '2016-01-01 00:00:00' WHERE id = 1",
			"UPDATE tags SET description = 'Another big description', created = '2016-01-01 00:00:00' WHERE id = 2",
		} {
			if _, err := conn.Execute(context.Background(), stmt); err != nil {
				t.Fatal(err)
			}
		}
		articles := orm.NewTable[hyTagged](orm.TableConfig{Alias: "Articles", Connection: jt.Name})
		tags := orm.NewTable[hyTag](orm.TableConfig{Alias: "Tags", Connection: jt.Name})
		links := orm.NewTable[hyLink](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: jt.Name})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id", Through: links, Sort: map[string]string{"Tags.id": "asc"}})

		results := mustAll(t, articles.Find().Contain("Tags").OrderByAsc("Articles.id"))
		first := results[0]
		if len(first.Tags) != 2 {
			t.Fatalf("first article has %d tags, want 2", len(first.Tags))
		}
		created := time.Date(2016, 1, 1, 0, 0, 0, 0, time.UTC)
		for i, want := range []map[string]any{
			{"id": 1, "name": "tag1", "_joinData": map[string]any{"article_id": 1, "tag_id": 1}, "description": "A big description", "created": created},
			{"id": 2, "name": "tag2", "_joinData": map[string]any{"article_id": 1, "tag_id": 2}, "description": "Another big description", "created": created},
		} {
			got := orm.ToArray(&first.Tags[i])
			at, ok := got["created"].(time.Time)
			if !ok || !at.Equal(created) {
				t.Errorf("tag %d created %#v, want %v", i, got["created"], created)
			}
			got["created"] = created
			if !reflect.DeepEqual(got, want) {
				t.Errorf("tag %d = %v, want %v", i, got, want)
			}
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testHydrateBelongsTo, ORM/Query/SelectQueryTest::testHydrateBelongsToCustomEntity
// A contained belongsTo puts an entity of the target table's type holding
// the target's columns into the property, whether it is joined or read
// with a second query: the strategy is a performance choice, not a change
// in what the page gets.
func TestHydrateBelongsTo(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		for _, strategy := range []orm.Strategy{orm.StrategyJoin, orm.StrategySelect} {
			articles := orm.NewTable[hyPost](orm.TableConfig{Alias: "articles", Table: "articles", Connection: jt.Name})
			authors := orm.NewTable[hyWriter](orm.TableConfig{Alias: "authors", Table: "authors", Connection: jt.Name})
			orm.AddBelongsTo(articles, "authors", authors, orm.BelongsToConfig{Strategy: strategy})
			results := mustAll(t, articles.Find().Contain("authors").OrderByAsc("articles.id"))
			if len(results) != 3 {
				t.Fatalf("%s: %d articles, want 3", strategy, len(results))
			}
			if got, want := orm.ToArray(results[0].Author), map[string]any{"id": 1, "name": "mariano"}; !reflect.DeepEqual(got, want) {
				t.Errorf("%s: author %v, want %v", strategy, got, want)
			}
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testHydrateDeep
// A nested contain hydrates each level into its own table's type: an
// author's articles each carry their author, with either belongsTo
// strategy, and an author with no articles still has the (empty) list.
func TestHydrateDeep(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		for _, strategy := range []orm.Strategy{orm.StrategyJoin, orm.StrategySelect} {
			authors := orm.NewTable[hyDeepAuthor](orm.TableConfig{Alias: "authors", Table: "authors", Connection: jt.Name})
			articles := orm.NewTable[hyPost](orm.TableConfig{Alias: "articles", Table: "articles", Connection: jt.Name})
			writers := orm.NewTable[hyWriter](orm.TableConfig{Alias: "authors", Table: "authors", Connection: jt.Name})
			orm.AddHasMany(authors, "articles", articles, orm.HasManyConfig{Sort: map[string]string{"articles.id": "asc"}})
			orm.AddBelongsTo(articles, "authors", writers, orm.BelongsToConfig{Strategy: strategy})
			results := mustAll(t, authors.Find().Contain("articles.authors").OrderByAsc("authors.id"))
			if len(results) != 4 {
				t.Fatalf("%s: %d authors, want 4", strategy, len(results))
			}
			first := results[0]
			if len(first.Articles) == 0 || first.Articles[0].Author == nil {
				t.Fatalf("%s: first author's first article has no author: %+v", strategy, first.Articles)
			}
			if got, want := orm.ToArray(first.Articles[0].Author), map[string]any{"id": 1, "name": "mariano"}; !reflect.DeepEqual(got, want) {
				t.Errorf("%s: author %v, want %v", strategy, got, want)
			}
			if results[3].Articles == nil {
				t.Errorf("%s: the last author's articles are unset, want an empty list", strategy)
			}
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testHasManyEagerLoadingCount
// Counting a query that contains a hasMany counts the sources, with either
// strategy and whichever shape the rows would come back in: a paginator's
// total is the number of parents, not of parent-child pairs.
func TestHasManyEagerLoadingCount(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		for _, strategy := range []orm.Strategy{orm.StrategySubquery, orm.StrategySelect} {
			authors := orm.NewTable[hyAuthor](orm.TableConfig{Alias: "authors", Table: "authors", Connection: jt.Name})
			articles := orm.NewTable[hyArticle](orm.TableConfig{Alias: "articles", Table: "articles", Connection: jt.Name})
			orm.AddHasMany(authors, "articles", articles, orm.HasManyConfig{Property: "articles", Strategy: strategy, Sort: map[string]string{"articles.id": "asc"}})
			q := authors.Find().Contain("articles")
			n, err := q.Count(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if n != 4 {
				t.Errorf("%s: count %d, want 4", strategy, n)
			}
			rows, err := q.AllRows(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if n, err = q.Count(t.Context()); err != nil || n != len(rows) || n != 4 {
				t.Errorf("%s: count after reading %d rows: %d, %v", strategy, len(rows), n, err)
			}
		}
	})
}

// hyArticleOne is an article with the one junction row hasOne finds.
type hyArticleOne struct {
	orm.Entity
	ID          int
	Title       string
	ArticlesTag *hyLink
}

// Ports: ORM/Query/SelectQueryTest::testAssociationKeyPresent
// A hasOne read with a second query leaves its key in a row whose source
// has no match, set to nil: code reading rows can tell "no tag" from "not
// contained".
func TestAssociationKeyPresent(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		articles := orm.NewTable[hyArticleOne](orm.TableConfig{Alias: "Articles", Connection: jt.Name})
		links := orm.NewTable[hyLink](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: jt.Name})
		orm.AddHasOne(articles, "ArticlesTags", links, orm.HasOneConfig{Strategy: orm.StrategySelect})
		row, err := articles.Find().Where(map[string]any{"id": 3}).Contain("ArticlesTags").FirstRow(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		v, ok := row["articles_tag"]
		if !ok || v != nil {
			t.Errorf("articles_tag = %#v (present %v), want a nil value", v, ok)
		}
	})
}

// rpArticle is an article as the repeated-alias test reads it.
type rpArticle struct {
	orm.Entity
	ID    int
	Title string
}

// rpTag is a tag with the articles it is on.
type rpTag struct {
	orm.Entity
	ID       int
	Name     string
	Articles []rpArticle
}

// rpLink is a junction row with both its ends.
type rpLink struct {
	orm.Entity
	ArticleID int
	TagID     int
	Article   *rpArticle
	Tag       *rpTag
}

// Ports: ORM/Query/SelectQueryTest::testRepeatedAssociationAliases
// One contain may name the same alias twice on different paths (a link's
// Articles and its tag's Articles): each path loads into its own place,
// with either belongsTo strategy.
func TestRepeatedAssociationAliases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		for _, strategy := range []orm.Strategy{orm.StrategyJoin, orm.StrategySelect} {
			links := orm.NewTable[rpLink](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: jt.Name})
			articles := orm.NewTable[rpArticle](orm.TableConfig{Alias: "Articles", Connection: jt.Name})
			tags := orm.NewTable[rpTag](orm.TableConfig{Alias: "Tags", Connection: jt.Name})
			orm.AddBelongsTo(links, "Articles", articles, orm.BelongsToConfig{Strategy: strategy})
			orm.AddBelongsTo(links, "Tags", tags, orm.BelongsToConfig{Strategy: strategy})
			orm.AddBelongsToMany(tags, "Articles", articles, orm.BelongsToManyConfig{ForeignKey: "tag_id", TargetForeignKey: "article_id"})
			rows, err := links.Find().Contain("Articles", "Tags.Articles").
				OrderByAsc("ArticlesTags.article_id").OrderByAsc("ArticlesTags.tag_id").AllRows(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 4 {
				t.Fatalf("%s: %d rows, want 4", strategy, len(rows))
			}
			for i, row := range rows {
				article, _ := row["article"].(map[string]any)
				tag, _ := row["tag"].(map[string]any)
				tagged, _ := tag["articles"].([]map[string]any)
				if len(article) == 0 || len(tagged) == 0 {
					t.Errorf("%s: row %d = %v", strategy, i, row)
				}
				if article["id"] != row["article_id"] {
					t.Errorf("%s: row %d holds article %v, want %v", strategy, i, article["id"], row["article_id"])
				}
			}

			list := mustAll(t, links.Find().Contain("Articles", "Tags.Articles").
				OrderByAsc("ArticlesTags.article_id").OrderByAsc("ArticlesTags.tag_id"))
			for i, link := range list {
				if link.Article == nil || link.Article.ID != link.ArticleID || link.Tag == nil || len(link.Tag.Articles) == 0 {
					t.Errorf("%s: link %d = %+v", strategy, i, link)
				}
			}
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testColumnsFromJoin
// A column selected from a table joined by hand comes back nested under
// the join's alias, so a report can show an article's title beside the
// name of the person who wrote it without an association.
func TestColumnsFromJoin(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		articles := orm.NewTable[hyArticle](orm.TableConfig{Alias: "articles", Table: "articles", Connection: jt.Name})
		on := database.NewQueryExpression(nil, nil, "AND").EqualFields("person.id", "articles.author_id")
		rows, err := articles.Find().Select("title", "person.name").
			Join(database.JoinInner, "authors", "person", on).
			OrderByAsc("articles.id").AllRows(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{
			{"title": "First Article", "person": map[string]any{"name": "mariano"}},
			{"title": "Second Article", "person": map[string]any{"name": "larry"}},
			{"title": "Third Article", "person": map[string]any{"name": "mariano"}},
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows %v, want %v", rows, want)
		}
	})
}

// nsArticle is an article with its tags and the tag a Matching found.
type nsArticle struct {
	orm.Entity
	ID       int
	Title    string
	Tags     []ormtest.JoinTag
	Matching struct {
		Tags *ormtest.JoinTag `orm:"tags"`
	} `orm:"_matchingData"`
}

// Ports: ORM/Query/SelectQueryTest::testNotSoFarMatchingWithContainOnTheSameAssociation
// Matching and Contain on the same one-level belongsToMany do not disturb
// each other: the article found through tag 2 still has both its tags, and
// the matched tag is in _matchingData.
func TestMatchingAndContainSameAssociation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		articles := orm.NewTable[nsArticle](orm.TableConfig{Alias: "articles", Table: "articles", Connection: jt.Name})
		tags := orm.NewTable[ormtest.JoinTag](orm.TableConfig{Alias: "tags", Table: "tags", Connection: jt.Name})
		orm.AddBelongsToMany(articles, "tags", tags, orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id"})
		result, err := articles.Find().Matching("tags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"tags.id": 2})
		}).Contain("tags").First(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if result == nil || result.ID != 1 || len(result.Tags) != 2 {
			t.Fatalf("article = %+v", result)
		}
		if m := result.Matching.Tags; m == nil || m.ID != 2 {
			t.Errorf("matched tag = %+v", m)
		}
	})
}
