package querytest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/collection"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// mrArticle is an article read by its id under the alias "a" only.
type mrArticle struct {
	orm.Entity
	ID int
	A  int `orm:"a,virtual"`
}

// mrTagging is a row of articles_tags with its tag.
type mrTagging struct {
	orm.Entity
	ArticleID int
	TagID     int
	Tag       *ormtest.JoinTag
}

// mrArticleTags is an article with its taggings.
type mrArticleTags struct {
	orm.Entity
	ID           int
	AuthorID     *int
	ArticlesTags []mrTagging
}

// mrAuthor is an author with its articles and their taggings.
type mrAuthor struct {
	orm.Entity
	ID       int
	Name     string
	Articles []mrArticleTags
}

// emitID is a mapper emitting each author's id as a result.
func emitID(a ormtest.JoinAuthor, _ int, e *collection.Emitter[string, int, int]) { e.Emit(a.ID) }

// bucketID is a mapper putting each author's id in one bucket.
func bucketID(a ormtest.JoinAuthor, _ int, e *collection.Emitter[string, int, int]) {
	e.EmitIntermediate(a.ID, "ids")
}

// sumBucket is a reducer emitting the sum of a bucket.
func sumBucket(values collection.Collection[any, int], _ string, e *collection.Emitter[string, int, int]) {
	e.Emit(collection.Sum(values))
}

// Ports: ORM/Query/SelectQueryTest::testMapReduceOnlyMapper, ORM/Query/SelectQueryTest::testMapReduceBothMethods, ORM/Query/SelectQueryTest::testOverwriteMapReduce
// Map reducers stack: each one works on what the one before emitted, with
// or without a reducer, and starting again from the query drops them.
// CakePHP shows the stack with getMapReducers; Go functions cannot be
// compared, so the result shows which ran.
func TestMapReduceStack(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		jt := ormtest.SeedJoins(t, kind, dsn)
		q := jt.Authors.Find().OrderByAsc("Authors.id")

		onlyMappers := orm.MapReduceMore(orm.MapReduce(q, emitID, nil),
			func(id int, _ any, e *collection.Emitter[string, int, int]) { e.Emit(id * 10) }, nil)
		got, err := onlyMappers.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if want := []int{10, 20, 30, 40}; !reflect.DeepEqual(got.ToList(), want) {
			t.Errorf("two mappers = %v, want %v", got.ToList(), want)
		}

		both := orm.MapReduceMore(orm.MapReduce(q, bucketID, sumBucket),
			func(sum int, _ any, e *collection.Emitter[string, int, int]) { e.EmitIntermediate(sum, "sums") },
			func(values collection.Collection[any, int], bucket string, e *collection.Emitter[string, int, int]) {
				e.EmitKey(collection.Sum(values)*2, bucket)
			})
		got, err = both.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if want := map[any]int{"sums": 20}; !reflect.DeepEqual(got.ToMap(), want) {
			t.Errorf("two map reducers = %v, want %v", got.ToMap(), want)
		}

		overwritten := orm.MapReduce(both.Query(), emitID, nil)
		got, err = overwritten.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if want := []int{1, 2, 3, 4}; !reflect.DeepEqual(got.ToList(), want) {
			t.Errorf("map reducer from the query = %v, want %v (the earlier ones ran)", got.ToList(), want)
		}
		if got, err := both.All(ctx); err != nil || !reflect.DeepEqual(got.ToMap(), map[any]int{"sums": 20}) {
			t.Errorf("the earlier stack changed: %v, %v", got.ToMap(), err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testResultsAreWrappedInMapReduce
// The first map reducer gets the entities as hydrated (an aliased column
// included), and the second gets what the first emitted, keyed as it was
// emitted.
func TestResultsAreWrappedInMapReduce(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		articles := orm.NewTable[mrArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: jt.Name})
		q := articles.Find().SelectAs("a", "id").Limit(2).OrderByAsc("id")
		first := orm.MapReduce(q, func(a mrArticle, _ int, e *collection.Emitter[any, int, int]) { e.Emit(a.A) }, nil)
		second := orm.MapReduceMore(first,
			func(v int, k any, e *collection.Emitter[any, int, int]) { e.EmitIntermediate(v, k) },
			func(values collection.Collection[any, int], _ any, e *collection.Emitter[any, int, int]) {
				v, _ := values.First()
				e.Emit(v + 1)
			})
		got, err := second.All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if want := []int{2, 3}; !reflect.DeepEqual(got.ToList(), want) {
			t.Errorf("got %v, want %v", got.ToList(), want)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testFirstMapReduce
// First on a map-reduced query limits the query to one entity before the
// stages run, so the reducer sums the first id alone. CakePHP's case reads
// unhydrated rows; stages work on entities here, which changes nothing
// the case checks.
func TestFirstMapReduce(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		jt := ormtest.SeedJoins(t, kind, dsn)
		q := jt.Authors.Find().Select("id").OrderByAsc("id")
		s := orm.MapReduce(q, bucketID, sumBucket)
		first, ok, err := s.First(ctx)
		if err != nil || !ok || first != 1 {
			t.Fatalf("First = %d, %v, %v; want 1", first, ok, err)
		}
		// The query keeps its one-entity result: All gives the same.
		got, err := s.All(ctx)
		if err != nil || !reflect.DeepEqual(got.ToList(), []int{1}) {
			t.Errorf("All after First = %v, %v; want [1]", got.ToList(), err)
		}
		// On a query that has run, First takes the kept result as it is.
		all := orm.MapReduce(jt.Authors.Find(), bucketID, sumBucket)
		if _, err := all.All(ctx); err != nil {
			t.Fatal(err)
		}
		if sum, _, err := all.First(ctx); err != nil || sum != 10 {
			t.Errorf("First on a run query = %d, %v; want 10", sum, err)
		}
		// Nothing found: no value.
		none := orm.MapReduce(jt.Authors.Find().Where(map[string]any{"id": 0}), bucketID, sumBucket)
		if _, ok, err := none.First(ctx); err != nil || ok {
			t.Errorf("First with nothing found = %v, %v; want false", ok, err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testFormatDeepDistantAssociationRecords
// A formatter on the query of an association three steps away (a
// belongsTo joined into a hasMany's query, under another hasMany) has run
// when the map reducer reads the main query's entities.
func TestFormatDeepDistantAssociationRecords(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		authors := orm.NewTable[mrAuthor](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: jt.Name})
		articles := orm.NewTable[mrArticleTags](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: jt.Name})
		taggings := orm.NewTable[mrTagging](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: jt.Name})
		orm.AddHasMany(authors, "Articles", articles, orm.HasManyConfig{Sort: "Articles.id"})
		orm.AddHasMany(articles, "ArticlesTags", taggings, orm.HasManyConfig{Sort: "ArticlesTags.tag_id"})
		orm.AddBelongsTo(taggings, "Tags", jt.Tags, orm.BelongsToConfig{})
		visited := func(q orm.AnyQuery) orm.AnyQuery {
			tags, ok := orm.QueryOf[ormtest.JoinTag](q)
			if !ok {
				t.Fatalf("QueryOf: %T is not a query of tags", q)
			}
			return tags.FormatResults(func(list []ormtest.JoinTag, _ orm.AnyQuery) []ormtest.JoinTag {
				for i := range list {
					list[i].Name += " - visited"
				}
				return list
			}, orm.FormatAppend).Any()
		}
		q := authors.Find().ContainWith("Articles.ArticlesTags.Tags", visited).OrderByAsc("Authors.id")
		names := orm.MapReduce(q, func(a mrAuthor, _ int, e *collection.Emitter[string, string, string]) {
			for _, article := range a.Articles {
				for _, tagging := range article.ArticlesTags {
					e.Emit(tagging.Tag.Name)
				}
			}
		}, nil)
		got, err := names.All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"tag1 - visited", "tag2 - visited", "tag1 - visited", "tag3 - visited"}; !reflect.DeepEqual(got.ToList(), want) {
			t.Errorf("got %v, want %v", got.ToList(), want)
		}
	})
}

// indexAuthors is a reshaping formatter: the authors by id.
func indexAuthors(c collection.Collection[int, ormtest.JoinAuthor], q orm.AnyQuery) (collection.Collection[int, ormtest.JoinAuthor], error) {
	return collection.IndexBy(c, func(a ormtest.JoinAuthor) int { return a.ID })
}

// Ports: ORM/Query/SelectQueryTest::testQueryWithFormatter
// A formatter may give the result another shape: here the authors keyed
// by id, so a page can look one up.
func TestQueryWithReshapingFormatter(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		q := jt.Authors.Find().OrderByAsc("id")
		var seen orm.AnyQuery
		byID := orm.Reshape(q, func(c collection.Collection[int, ormtest.JoinAuthor], q orm.AnyQuery) (collection.Collection[int, ormtest.JoinAuthor], error) {
			seen = q
			return indexAuthors(c, q)
		})
		got, err := byID.All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if keys := got.Keys().ToList(); !reflect.DeepEqual(keys, []int{1, 2, 3, 4}) {
			t.Errorf("keys = %v, want [1 2 3 4]", keys)
		}
		if seen != q.Any() {
			t.Errorf("the formatter got %v, not the query", seen)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testQueryWithStackedFormatters
// Reshaping formatters stack: the second gets the first one's result, so
// indexing by id and then taking the name gives id => name.
func TestQueryWithStackedReshapingFormatters(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		names := orm.ReshapeMore(orm.Reshape(jt.Authors.Find().OrderByAsc("id"), indexAuthors),
			func(c collection.Collection[int, ormtest.JoinAuthor], _ orm.AnyQuery) (collection.Collection[int, string], error) {
				return collection.Map(c, func(a ormtest.JoinAuthor, _ int) string { return a.Name }), nil
			})
		got, err := names.All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		want := map[int]string{1: "mariano", 2: "nate", 3: "larry", 4: "garrett"}
		if !reflect.DeepEqual(got.ToMap(), want) {
			t.Errorf("got %v, want %v", got.ToMap(), want)
		}
	})
}

// An error from a stage, or from the query, is what All and First return.
func TestShapedErrors(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		jt := ormtest.SeedJoins(t, kind, dsn)
		noReducer := orm.MapReduce(jt.Authors.Find(), bucketID, nil)
		if _, err := noReducer.All(ctx); !errors.Is(err, collection.ErrNoReducer) {
			t.Errorf("All = %v, want ErrNoReducer", err)
		}
		if _, _, err := noReducer.First(ctx); !errors.Is(err, collection.ErrNoReducer) {
			t.Errorf("First = %v, want ErrNoReducer", err)
		}
		broken := orm.MapReduce(jt.Authors.Find().Where("no_such_column = 1"), emitID, nil)
		if _, err := broken.All(ctx); err == nil {
			t.Error("a failing query gave no error")
		}
	})
}
