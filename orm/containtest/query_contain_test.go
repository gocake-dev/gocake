package containtest

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// containAuthors returns the join fixtures with Authors hasMany Articles.
func containAuthors(t *testing.T, kind, dsn string) ormtest.JoinTables {
	t.Helper()
	jt := ormtest.SeedJoins(t, kind, dsn)
	orm.AddHasMany(jt.Authors, "Articles", jt.Articles, orm.HasManyConfig{})
	return jt
}

// articleIDs returns the ids of the articles every author holds, each
// once, in order of first appearance.
func articleIDs(authors []ormtest.JoinAuthor) []int {
	ids := []int{}
	for _, a := range authors {
		for _, art := range a.Articles {
			if !slices.Contains(ids, art.ID) {
				ids = append(ids, art.ID)
			}
		}
	}
	return ids
}

// Ports: ORM/Query/SelectQueryTest::testContainWithClosure, ORM/Query/SelectQueryTest::testContainClosureSignature
// A builder given with a contained association filters the associated
// rows loaded (only article 1), not the entities found: a page can show
// every author with just their published articles.
func TestContainWithClosure(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := containAuthors(t, kind, dsn)
		authors, err := jt.Authors.Find().ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Articles.id": 1})
		}).All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(authors) != 4 {
			t.Fatalf("found %d authors, want 4", len(authors))
		}
		if got := articleIDs(authors); !reflect.DeepEqual(got, []int{1}) {
			t.Errorf("article ids = %v, want [1]", got)
		}
		for _, a := range authors {
			if a.Articles == nil {
				t.Errorf("author %d: Articles is nil, want a list", a.ID)
			}
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testContainAutoFields
// A builder may select an expression of its own and keep every column
// with auto fields: the targets still load and still find their sources.
func TestContainAutoFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := containAuthors(t, kind, dsn)
		authors, err := jt.Authors.Find().ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			return q.SelectAs("test", "(SELECT 20)").EnableAutoFields(true)
		}).All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(authors) == 0 {
			t.Fatal("no authors found")
		}
		if got := articleIDs(authors); !reflect.DeepEqual(got, []int{1, 3, 2}) {
			t.Errorf("article ids = %v, want [1 3 2]", got)
		}
		if authors[0].Articles[0].Title != "First Article" {
			t.Errorf("article = %+v, want every column read", authors[0].Articles[0])
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testContainOverwrite, ORM/Query/SelectQueryTest::testClearContain
// Contain adds to the associations contained so far; ClearContain drops
// them, so ClearContain followed by Contain replaces the list (CakePHP's
// contain($associations, true)). A finder that needs other associations
// than its caller asked for relies on it.
func TestContainOverwrite(t *testing.T) {
	articles := orm.NewTable[ormtest.JoinArticle](orm.TableConfig{Alias: "Articles"})
	q := articles.Find().Contain("Tags")
	if got := q.Contained(); !reflect.DeepEqual(got, []string{"Tags"}) {
		t.Errorf("Contained = %v, want [Tags]", got)
	}
	q.ClearContain().Contain("Authors")
	if got := q.Contained(); !reflect.DeepEqual(got, []string{"Authors"}) {
		t.Errorf("Contained = %v, want [Authors]", got)
	}
	q.ClearContain().Contain("Tags", "Authors")
	if got := q.Contained(); !reflect.DeepEqual(got, []string{"Tags", "Authors"}) {
		t.Errorf("Contained = %v, want [Tags Authors]", got)
	}
	q.Contain("Authors.Articles", "Tags")
	if got := q.Contained(); !reflect.DeepEqual(got, []string{"Tags", "Authors"}) {
		t.Errorf("Contained = %v, want [Tags Authors] (paths and names merged)", got)
	}
	// Names are compared exactly, as CakePHP 5's AssociationCollection
	// keys them: "tags" is another (unknown) association.
	if got := articles.Find().Contain("Tags", "tags").Contained(); !reflect.DeepEqual(got, []string{"Tags", "tags"}) {
		t.Errorf("Contained = %v, want [Tags tags]", got)
	}
	if got := q.ClearContain().Contained(); len(got) != 0 {
		t.Errorf("Contained after ClearContain = %v, want none", got)
	}
}

// Ports: ORM/Query/SelectQueryTest::testContainWithOnlyNullableFields
// A builder selecting only some columns of a belongsTo target still gets
// the target linked: the key the association matches by is read too, so
// the author is there, with its id and the selected name.
func TestContainWithOnlyNullableFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{Property: "author"})
		article, err := jt.Articles.Find().ContainWith("Authors", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Select("Authors.name")
		}).Where(map[string]any{"Articles.id": 1}).First(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if article == nil || article.Author == nil {
			t.Fatalf("article = %+v, want its author", article)
		}
		if article.Author.ID != 1 || article.Author.Name != "mariano" {
			t.Errorf("author = %+v, want id 1 and name mariano", article.Author)
		}
	})
}

// A hasMany builder that selects columns without the foreign key gets it
// added, so the narrowed rows still reach their authors; columns not
// selected stay empty.
func TestContainSelectAddsLinkKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := containAuthors(t, kind, dsn)
		rows, err := jt.Authors.Find().ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Select("id", "title")
		}).Where(map[string]any{"Authors.id": 1}).AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{{"id": int64(1), "name": "mariano", "articles": []map[string]any{
			{"id": int64(1), "title": "First Article", "author_id": int64(1)},
			{"id": int64(3), "title": "Third Article", "author_id": int64(1)},
		}}}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v\nwant %#v", rows, want)
		}
	})
}

// ctArticle is an article with its junction rows as a hasMany.
type ctArticle struct {
	orm.Entity
	ID           int
	AuthorID     *int
	Title        string
	ArticlesTags []ctArticleTag
}

// ctArticleTag is a junction row that belongs to its tag.
type ctArticleTag struct {
	orm.Entity
	ArticleID int
	TagID     int
	Tag       *ormtest.JoinTag
}

// ctAuthor is an author with homes for the rows Matching reads.
type ctAuthor struct {
	orm.Entity
	ID       int
	Name     string
	Articles []ctArticle
	Matching struct {
		Articles     *ctArticle
		ArticlesTags *ctArticleTag
		Tags         *ormtest.JoinTag
	} `orm:"_matchingData"`
}

// Ports: ORM/Query/SelectQueryTest::testContainInAssociationMatching
// A Matching builder may match deeper associations of its own: the
// authors are filtered by a tag reached through two hasMany steps and a
// belongsTo, and the matched tag is in each author's _matchingData.
func TestContainInAssociationMatching(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		authors := orm.NewTable[ctAuthor](orm.TableConfig{Alias: "Authors", Connection: jt.Name})
		articles := orm.NewTable[ctArticle](orm.TableConfig{Alias: "Articles", Connection: jt.Name})
		links := orm.NewTable[ctArticleTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: jt.Name})
		orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{})
		orm.AddHasMany(articles, "ArticlesTags", links, orm.HasManyConfig{})
		orm.AddBelongsTo(links, "Tags", jt.Tags, orm.BelongsToConfig{Property: "tag"})
		found, err := authors.Find().Matching("Articles.ArticlesTags", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Matching("Tags", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Tags.name": "tag3"})
			})
		}).All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 1 {
			t.Fatalf("found %d authors, want 1", len(found))
		}
		if tag := found[0].Matching.Tags; tag == nil || tag.Name != "tag3" {
			t.Errorf("_matchingData Tags = %+v, want tag3", tag)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testContainConflictingAliases
// Two associations named alike at different levels (the comment's author
// and its article's author) load separately: a contained query has its
// own aliases, so the names do not clash.
func TestContainConflictingAliases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(jt.Comments, "Authors", jt.Authors, orm.BelongsToConfig{Property: "author", ForeignKey: []string{"user_id"}})
		orm.AddBelongsTo(jt.Comments, "Articles", jt.Articles, orm.BelongsToConfig{Property: "article"})
		orm.AddBelongsTo(jt.Articles, "Authors", jt.Authors, orm.BelongsToConfig{Property: "author"})
		rows, err := jt.Comments.Find().Contain("Authors").ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Contain("Authors")
		}).Where(map[string]any{"Comments.id": 1}).AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Fatalf("rows = %v", rows)
		}
		author, _ := rows[0]["author"].(map[string]any)
		article, _ := rows[0]["article"].(map[string]any)
		if author["id"] != int64(2) {
			t.Errorf("author = %v, want id 2", author)
		}
		articleAuthor, _ := article["author"].(map[string]any)
		if articleAuthor["id"] != int64(1) {
			t.Errorf("article author = %v, want id 1", articleAuthor)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testEagerLoaded, ORM/Query/SelectQueryTest::testIsEagerLoaded
// The query a contain builder gets is marked eager-loaded, the main one
// is not, and Model.beforeFind tells them apart by primary: a listener
// that scopes every primary find (soft delete, tenancy) leaves the
// contained queries alone.
func TestEagerLoaded(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := containAuthors(t, kind, dsn)
		var builderEager []bool
		q := jt.Authors.Find().ContainWith("Articles", func(q orm.AnyQuery) orm.AnyQuery {
			builderEager = append(builderEager, q.IsEagerLoaded())
			return q
		})
		if q.IsEagerLoaded() {
			t.Error("the main query is eager-loaded")
		}
		var authorsPrimary, articlesPrimary []bool
		jt.Authors.OnBeforeFind(func(_ context.Context, _ *event.Event, _ *orm.Query[ormtest.JoinAuthor], primary bool) error {
			authorsPrimary = append(authorsPrimary, primary)
			return nil
		})
		jt.Articles.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.JoinArticle], primary bool) error {
			articlesPrimary = append(articlesPrimary, primary)
			if !q.IsEagerLoaded() {
				t.Error("the contained query is not eager-loaded")
			}
			return nil
		})
		if _, err := q.All(context.Background()); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(builderEager, []bool{true}) {
			t.Errorf("builder saw eager-loaded %v, want [true]", builderEager)
		}
		if !reflect.DeepEqual(authorsPrimary, []bool{true}) || !reflect.DeepEqual(articlesPrimary, []bool{false}) {
			t.Errorf("primary: authors %v, articles %v; want [true] and [false]", authorsPrimary, articlesPrimary)
		}
	})
}

// Builders reach the step a dotted path ends at and compose in call
// order, and a builder that answers with a query of another table is
// ErrQueryBuilder when the query runs.
func TestContainWithDottedPathAndWrongQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := containAuthors(t, kind, dsn)
		ormtest.TagArticles(jt)
		var order []string
		authors, err := jt.Authors.Find().
			ContainWith("Articles.Tags", func(q orm.AnyQuery) orm.AnyQuery {
				order = append(order, "first")
				return q.Where(map[string]any{"Tags.name IN": []string{"tag1", "tag3"}})
			}).
			ContainWith("Articles.Tags", func(q orm.AnyQuery) orm.AnyQuery {
				order = append(order, "second")
				return q.Where(map[string]any{"Tags.name !=": "tag1"})
			}).
			Where(map[string]any{"Authors.id": 3}).All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(order, []string{"first", "second"}) {
			t.Errorf("builders ran %v, want [first second]", order)
		}
		if len(authors) != 1 || len(authors[0].Articles) != 1 {
			t.Fatalf("authors = %+v", authors)
		}
		if got := toTags(authors[0].Articles[0].Tags); !reflect.DeepEqual(got, []ormtest.Tag{{ID: 3, Name: "tag3"}}) {
			t.Errorf("tags = %v, want only tag3", got)
		}

		_, err = jt.Authors.Find().ContainWith("Articles", func(orm.AnyQuery) orm.AnyQuery {
			return jt.Tags.Find().Any()
		}).All(context.Background())
		if !errors.Is(err, orm.ErrQueryBuilder) {
			t.Errorf("err = %v, want ErrQueryBuilder", err)
		}
	})
}
