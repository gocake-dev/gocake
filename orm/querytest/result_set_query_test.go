package querytest

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/collection"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// rsArticle is CakePHP's Articles fixture with its columns tagged for
// JSON by column name, as an entity that is encoded is.
type rsArticle struct {
	orm.Entity
	ID        int    `json:"id"`
	AuthorID  int    `json:"author_id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Published string `json:"published"`
}

// rsFixture is ResultSetTest's fixtureData: the three articles in id
// order.
var rsFixture = []rsArticle{
	{ID: 1, AuthorID: 1, Title: "First Article", Body: "First Article Body", Published: "Y"},
	{ID: 2, AuthorID: 3, Title: "Second Article", Body: "Second Article Body", Published: "Y"},
	{ID: 3, AuthorID: 1, Title: "Third Article", Body: "Third Article Body", Published: "Y"},
}

// rsColumns returns an article's columns, so entities compare without
// their state.
func rsColumns(a rsArticle) [5]any {
	return [5]any{a.ID, a.AuthorID, a.Title, a.Body, a.Published}
}

// rsEqual reports whether two article lists hold the same rows in order.
func rsEqual(got, want []rsArticle) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if rsColumns(got[i]) != rsColumns(want[i]) {
			return false
		}
	}
	return true
}

// rsRow is a fixture article as the unhydrated row AllRows returns: an
// integer column reads as int64.
func rsRow(a rsArticle) map[string]any {
	return map[string]any{"id": int64(a.ID), "author_id": int64(a.AuthorID), "title": a.Title, "body": a.Body, "published": a.Published}
}

// rsArticles makes the join fixtures and a table over articles reading
// into rsArticle.
func rsArticles(t *testing.T, kind, dsn string) (*orm.Table[rsArticle], ormtest.JoinTables) {
	t.Helper()
	jt := ormtest.SeedJoins(t, kind, dsn)
	return orm.NewTable[rsArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: jt.Name}), jt
}

// A query's result is a plain slice: iterating it twice gives the same
// rows (PHP's rewind), it counts its rows, and the collection functions a
// page uses to group or summarise rows work on it without another query.
//
// Ports: ORM/ResultSetTest::testRewind, ORM/ResultSetTest::testCount, ORM/ResultSetTest::testGroupBy, ORM/ResultSetTest::testDebugInfo, ORM/ResultSetTest::testCollectionMinAndMax
func TestQueryResultAsCollection(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, _ := rsArticles(t, kind, dsn)
		ctx := context.Background()
		results, err := articles.Find().OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rs := collection.New(results)
		var first, second []rsArticle
		for _, a := range rs.All() {
			first = append(first, a)
		}
		for _, a := range rs.All() {
			second = append(second, a)
		}
		if !rsEqual(first, rsFixture) || !rsEqual(second, first) {
			t.Errorf("iterated %+v, then %+v", first, second)
		}

		if rs.Count() != 3 || len(results) != 3 {
			t.Errorf("Count = %d, len = %d, want 3", rs.Count(), len(results))
		}

		groups, err := collection.GroupBy(rs, func(a rsArticle) int { return a.AuthorID })
		if err != nil {
			t.Fatal(err)
		}
		byAuthor := groups.ToMap()
		if len(byAuthor) != 2 || !rsEqual(byAuthor[1], []rsArticle{rsFixture[0], rsFixture[2]}) ||
			!rsEqual(byAuthor[3], []rsArticle{rsFixture[1]}) {
			t.Errorf("grouped by author %+v", byAuthor)
		}

		info := rs.DebugInfo(-1)
		if info.Count != 3 || info.Lazy || len(info.Items) != 3 ||
			!rsEqual([]rsArticle{info.Items[0], info.Items[1], info.Items[2]}, rsFixture) {
			t.Errorf("DebugInfo = %+v", info)
		}

		byID := func(a rsArticle) any { return a.ID }
		lowest, err := articles.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		highest, err := articles.Get(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		if minimum, ok := rs.Min(byID, collection.SortNumeric); !ok || rsColumns(minimum) != rsColumns(*lowest) {
			t.Errorf("Min = %+v, %v, want %+v", minimum, ok, *lowest)
		}
		if maximum, ok := rs.Max(byID, collection.SortNumeric); !ok || rsColumns(maximum) != rsColumns(*highest) {
			t.Errorf("Max = %+v, %v, want %+v", maximum, ok, *highest)
		}
	})
}

// An aggregate read under an alias is a value of the row like any column,
// so the smallest and largest group can be picked from the rows a
// grouped query returns.
//
// Ports: ORM/ResultSetTest::testCollectionMinAndMaxWithAggregateField
func TestQueryResultMinAndMaxOfAggregate(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, _ := rsArticles(t, kind, dsn)
		rows, err := articles.Find().
			SelectAs("counter", database.FunctionsBuilder{}.Count("*")).
			GroupBy("Articles.author_id").
			AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		counter := func(r map[string]any) any { return r["counter"] }
		rs := collection.New(rows)
		lowest, okMin := rs.Min(counter, collection.SortNumeric)
		highest, okMax := rs.Max(counter, collection.SortNumeric)
		if !okMin || !okMax {
			t.Fatalf("no rows: %v", rows)
		}
		if lo, hi := ormtest.ToInt64(t, lowest["counter"]), ormtest.ToInt64(t, highest["counter"]); lo != 1 || hi != 2 {
			t.Errorf("min counter %d, max %d; want 1 and 2 (rows %v)", lo, hi, rows)
		}
	})
}

// The first row of a result is the same row however often it is asked
// for: reading it does not consume the result.
//
// Ports: ORM/ResultSetTest::testFirst
func TestQueryResultFirstRepeated(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, _ := rsArticles(t, kind, dsn)
		rows, err := articles.Find().OrderByAsc("Articles.id").AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		rs := collection.New(rows)
		for range 2 {
			if row, ok := rs.First(); !ok || !reflect.DeepEqual(row, rsRow(rsFixture[0])) {
				t.Errorf("First = %v, %v, want %v", row, ok, rsRow(rsFixture[0]))
			}
		}
	})
}

// A result written as JSON is a list of objects keyed by column, in the
// fixture's order: what an API action sends for a find.
//
// Ports: ORM/ResultSetTest::testJsonSerialize
func TestQueryResultJSON(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, _ := rsArticles(t, kind, dsn)
		results, err := articles.Find().OrderByAsc("Articles.id").All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(collection.New(results))
		if err != nil {
			t.Fatal(err)
		}
		want := `[{"id":1,"author_id":1,"title":"First Article","body":"First Article Body","published":"Y"},` +
			`{"id":2,"author_id":3,"title":"Second Article","body":"Second Article Body","published":"Y"},` +
			`{"id":3,"author_id":1,"title":"Third Article","body":"Third Article Body","published":"Y"}]`
		if string(got) != want {
			t.Errorf("JSON\n%s\nwant\n%s", got, want)
		}
	})
}

// A result stored and read back (a cache, a queue message) holds the same
// rows: PHP serializes the ResultSet, Go encodes the slice. Read back, the
// rows iterate, count and give their first row as before, hydrated into
// entities or as plain rows. Entity state is not part of the encoding
// (specs/deviations/ORM.tsv, EntityTest::testPhpSerialize); the columns
// are.
//
// Ports: ORM/ResultSetTest::testSerialization, ORM/ResultSetTest::testIteratorAfterSerializationHydrated, ORM/ResultSetTest::testIteratorAfterSerializationNoHydration, ORM/ResultSetTest::testCountAfterSerialize, ORM/ResultSetTest::testFirstAfterSerialize
func TestQueryResultRoundTrip(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		articles, _ := rsArticles(t, kind, dsn)
		ctx := context.Background()
		results, err := articles.Find().OrderByAsc("Articles.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(collection.New(results))
		if err != nil {
			t.Fatal(err)
		}
		var back collection.Collection[int, rsArticle]
		if err := json.Unmarshal(encoded, &back); err != nil {
			t.Fatal(err)
		}
		if !rsEqual(back.ToList(), results) || !rsEqual(back.ToList(), rsFixture) {
			t.Errorf("read back %+v", back.ToList())
		}
		i := 0
		for k, a := range back.All() {
			if k != i || rsColumns(a) != rsColumns(rsFixture[i]) {
				t.Errorf("row %d (key %d) = %+v", i, k, a)
			}
			i++
		}
		if back.Count() != 3 {
			t.Errorf("Count after a round trip = %d", back.Count())
		}

		rows, err := articles.Find().OrderByAsc("Articles.id").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(collection.New(rows))
		if err != nil {
			t.Fatal(err)
		}
		var plain []map[string]any
		if err := json.Unmarshal(raw, &plain); err != nil {
			t.Fatal(err)
		}
		rs := collection.New(plain)
		for i, row := range plain {
			want := rsRow(rsFixture[i])
			for col, v := range want {
				if n, isInt := v.(int64); isInt {
					v = float64(n) // JSON numbers decode as float64 into any
				}
				if row[col] != v {
					t.Errorf("row %d %s = %v (%T), want %v", i, col, row[col], row[col], v)
				}
			}
			if len(row) != len(want) {
				t.Errorf("row %d has %d columns, want %d", i, len(row), len(want))
			}
		}
		firstRow, ok := rs.First()
		again, _ := rs.First()
		if !ok || firstRow["title"] != "First Article" || !reflect.DeepEqual(firstRow, again) {
			t.Errorf("First after a round trip = %v, then %v", firstRow, again)
		}
	})
}

// A formatter that returns the rows it is given leaves every row in the
// result, and asking a result whether it is empty reads no row away.
//
// Ports: ORM/ResultSetTest::testIsEmptyDoesNotConsumeData
func TestQueryResultIsEmptyKeepsRows(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		c, _ := datasource.Get(jt.Name)
		conn := c.(*database.Connection)
		ctx := context.Background()
		if _, err := conn.Execute(ctx, "INSERT INTO comments (article_id, user_id, comment) VALUES "+
			"(1, 4, 'Second Comment for First Article'), (1, 1, 'Third Comment for First Article'), "+
			"(1, 1, 'Fourth Comment for First Article'), (2, 2, 'Second Comment for Second Article')"); err != nil {
			t.Fatal(err)
		}
		rows, err := jt.Comments.Find().
			FormatResults(func(rows []ormtest.JoinComment, _ orm.AnyQuery) []ormtest.JoinComment { return rows }, orm.FormatAppend).
			All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rs := collection.New(rows)
		if rs.IsEmpty() {
			t.Fatal("IsEmpty = true")
		}
		if n := len(rs.ToList()); n != 6 {
			t.Errorf("%d comments after IsEmpty, want 6", n)
		}
	})
}
