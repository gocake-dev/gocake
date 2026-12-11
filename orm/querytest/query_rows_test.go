package querytest

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Query/UnhydratedSelectQueryTest::testUnhydratedFindReturnsUnhydratedSelectQuery, ORM/Query/UnhydratedSelectQueryTest::testFirstReturnsArrayOrNull, ORM/Query/UnhydratedSelectQueryTest::testFirstOrFailReturnsArrayOrThrows, ORM/Query/UnhydratedSelectQueryTest::testAllAndIterationProduceArrays, ORM/Query/UnhydratedSelectQueryTest::testEnableHydrationIsNotLocked, ORM/Query/UnhydratedSelectQueryTest::testFinderReceivesUnhydratedSelectQuery
// A report or an export reads rows as maps without building entities:
// AllRows, FirstRow and FirstRowOrFail return maps keyed by column, with
// the values converted by the columns' types; a missing row is nil, or
// the RecordNotFoundError a request answers with 404. The result's shape
// is the method's (Go's static type, CakePHP's unhydratedFind), so the
// same query, a finder's included, still reads entities with All.
func TestUnhydratedRows(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()

		row, err := articles.Find().Where(map[string]any{"id": 1}).FirstRow(ctx)
		if err != nil {
			t.Fatal(err)
		}
		created := row["created"].(time.Time)
		want := map[string]any{
			"id": int64(1), "user_id": int64(7), "title": "First", "body": "Body one",
			"published": true, "score": 1.5, "order": int64(3), "created": created,
		}
		if !reflect.DeepEqual(row, want) {
			t.Errorf("row = %#v\nwant %#v", row, want)
		}
		if want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC); !created.Equal(want) {
			t.Errorf("created = %v, want %v", created, want)
		}
		missing, err := articles.Find().Where(map[string]any{"id": 99999}).FirstRow(ctx)
		if err != nil || missing != nil {
			t.Errorf("FirstRow of no row = %v, %v; want nil, nil", missing, err)
		}

		row, err = articles.Find().Where(map[string]any{"id": 1}).FirstRowOrFail(ctx)
		if err != nil || row["id"] != int64(1) {
			t.Errorf("FirstRowOrFail = %v, %v", row, err)
		}
		_, err = articles.Find().Where(map[string]any{"id": 99999}).FirstRowOrFail(ctx)
		var notFound *datasource.RecordNotFoundError
		if !errors.As(err, &notFound) {
			t.Errorf("FirstRowOrFail of no row: err = %v, want a RecordNotFoundError", err)
		}

		q := articles.Find().Find("all").Where(map[string]any{"id >": 0}).OrderByAsc("Articles.id").Limit(2)
		rows, err := q.AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[0]["id"] != int64(1) || rows[1]["id"] != int64(2) || rows[1]["body"] != nil {
			t.Errorf("AllRows = %v", rows)
		}
		entities, err := q.All(ctx)
		if err != nil || len(entities) != 2 || entities[0].Title != "First" {
			t.Errorf("All on the same query = %v, %v", entities, err)
		}
		none, err := articles.Find().Where(map[string]any{"id": 99999}).AllRows(ctx)
		if err != nil || none == nil || len(none) != 0 {
			t.Errorf("AllRows of no row = %#v, %v; want an empty list", none, err)
		}
	})
}

// Rows hold what was selected: an alias is a key of its own, the value
// typed by the column it names, and another table's "<Alias>__<column>"
// nests under Alias, as CakePHP's result set groups a row by alias. A
// beforeFind listener's SetResult is returned as ToArray gives it.
func TestUnhydratedRowsSelection(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()
		rows, err := articles.Find().
			Select("id").
			SelectAs("headline", "Articles.title").
			SelectAs("Others__total", database.NewIdentifierExpression("Articles.order")).
			Select(database.NewIdentifierExpression("Articles.score")).
			OrderByAsc("Articles.id").AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := []map[string]any{
			{"id": int64(1), "headline": "First", "Others": map[string]any{"total": int64(3)}},
			{"id": int64(2), "headline": "Second", "Others": map[string]any{"total": int64(4)}},
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v\nwant %#v", rows, want)
		}

		q := articles.Find()
		q.SetResult([]ormtest.Article{{ID: 5, Title: "Cached"}})
		rows, err = q.AllRows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0]["id"] != 5 || rows[0]["title"] != "Cached" {
			t.Errorf("rows of SetResult = %v", rows)
		}
	})
}

// Ports: ORM/Query/UnhydratedSelectQueryTest::testInteroperatesWithContainEagerLoading
// Contained associations come back as rows too, under their property: a
// map (nil for none) for belongsTo, so an API can return the rows as
// they are.
func TestUnhydratedContainBelongsTo(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		stories, authors, _ := ormtest.SeedStories(t, kind, dsn)
		orm.AddBelongsTo(stories, "Authors", authors, orm.BelongsToConfig{})
		rows, err := stories.Find().Contain("Authors").OrderByAsc("Stories.id").AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		mariano := map[string]any{"id": int64(1), "name": "mariano"}
		want := []map[string]any{
			{"id": int64(1), "author_id": int64(1), "title": "First Article", "author": mariano},
			{"id": int64(2), "author_id": int64(3), "title": "Second Article", "author": map[string]any{"id": int64(3), "name": "larry"}},
			{"id": int64(3), "author_id": int64(1), "title": "Third Article", "author": mariano},
			{"id": int64(4), "author_id": nil, "title": "Anonymous", "author": nil},
		}
		if !reflect.DeepEqual(rows, want) {
			t.Fatalf("rows = %#v\nwant %#v", rows, want)
		}
		// Two rows holding one author hold copies, as PHP arrays are.
		rows[0]["author"].(map[string]any)["name"] = "changed"
		if rows[2]["author"].(map[string]any)["name"] != "mariano" {
			t.Error("the rows of one author share a map")
		}
	})
}

// hasMany gives a list of rows (empty for none), and contain paths nest:
// each tale row holds its notes.
func TestUnhydratedContainHasMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		penmen, tales, name := ormtest.SeedTales(t, kind, dsn)
		remarks := orm.NewTable[ormtest.Remark](orm.TableConfig{Alias: "Notes", Table: "notes", Connection: name})
		orm.AddHasMany(penmen, "Tales", tales, orm.HasManyConfig{ForeignKey: []string{"author_id"}})
		orm.AddHasMany(tales, "Notes", remarks, orm.HasManyConfig{ForeignKey: []string{"tale_id"}})
		rows, err := penmen.Find().Contain("Tales.Notes").OrderByAsc("Authors.id").AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 4 {
			t.Fatalf("rows = %v", rows)
		}
		for _, r := range rows {
			slices.SortFunc(r["tales"].([]map[string]any), func(a, b map[string]any) int {
				return int(a["id"].(int64) - b["id"].(int64))
			})
		}
		notes := rows[0]["tales"].([]map[string]any)[0]["notes"].([]map[string]any)
		slices.SortFunc(notes, func(a, b map[string]any) int { return int(a["id"].(int64) - b["id"].(int64)) })
		want := []map[string]any{
			{"id": int64(1), "name": "mariano", "tales": []map[string]any{
				{"id": int64(1), "author_id": int64(1), "title": "First Article", "notes": []map[string]any{
					{"id": int64(1), "tale_id": int64(1), "body": "one"},
					{"id": int64(2), "tale_id": int64(1), "body": "two"},
				}},
				{"id": int64(3), "author_id": int64(1), "title": "Third Article", "notes": []map[string]any{}},
			}},
			{"id": int64(2), "name": "nate", "tales": []map[string]any{}},
			{"id": int64(3), "name": "larry", "tales": []map[string]any{
				{"id": int64(2), "author_id": int64(3), "title": "Second Article", "notes": []map[string]any{
					{"id": int64(3), "tale_id": int64(2), "body": "three"},
				}},
			}},
			{"id": int64(4), "name": "garrett", "tales": []map[string]any{}},
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v\nwant %#v", rows, want)
		}
	})
}

// belongsToMany gives a list of rows, each with its junction row under
// the junction property, keyed by the junction table's columns.
func TestUnhydratedContainBelongsToMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoinData(t, kind, dsn)
		rows, err := tables.Posts.Find().Contain("Tags").OrderByAsc("Posts.id").AllRows(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 3 {
			t.Fatalf("rows = %v", rows)
		}
		link := func(id, post, tag int64) map[string]any {
			return map[string]any{"id": id, "post_id": post, "tag_id": tag, "active": int64(1), "foo": nil,
				"crazy": nil, "user_id": nil, "highlighted": nil, "author_id": nil}
		}
		for _, r := range rows {
			slices.SortFunc(r["tags"].([]map[string]any), func(a, b map[string]any) int {
				return int(a["id"].(int64) - b["id"].(int64))
			})
		}
		want := []map[string]any{
			{"id": int64(1), "title": "First Post", "body": "First Body", "tags": []map[string]any{
				{"id": int64(1), "name": "tag1", "_joinData": link(1, 1, 1)},
				{"id": int64(2), "name": "tag2", "_joinData": link(2, 1, 2)},
			}},
			{"id": int64(2), "title": "Second Post", "body": "Second Body", "tags": []map[string]any{
				{"id": int64(1), "name": "tag1", "_joinData": link(3, 2, 1)},
				{"id": int64(3), "name": "tag3", "_joinData": link(4, 2, 3)},
			}},
			{"id": int64(3), "title": "Third Post", "body": "Third Body", "tags": []map[string]any{}},
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v\nwant %#v", rows, want)
		}
	})
}
