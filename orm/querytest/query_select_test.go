package querytest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// selectedArticle is Article with virtual fields that selected aliases
// fill: a value read under an alias needs a field of that name.
type selectedArticle struct {
	ID          int
	UserID      int64
	Title       string
	Body        *string
	Published   bool
	Score       float64
	Order       int `orm:"order"`
	Created     time.Time
	Extra       int       `orm:"extra,virtual"`
	MyField     int       `orm:"my_field,virtual"`
	UpdatedTime time.Time `orm:"updated_time,virtual"`
}

// selectList returns the SELECT list of the query's SQL without the
// drivers' quotes, one entry per field.
func selectList(t *testing.T, sql string) []string {
	t.Helper()
	sql = strings.NewReplacer(`"`, "", "`", "").Replace(sql)
	rest, ok := strings.CutPrefix(sql, "SELECT ")
	list, _, found := strings.Cut(rest, " FROM ")
	if !ok || !found {
		t.Fatalf("not a SELECT: %s", sql)
	}
	return strings.Split(list, ", ")
}

// aliased is the select list entry of an Articles column.
func aliased(columns ...string) []string {
	out := make([]string, len(columns))
	for i, c := range columns {
		out[i] = "Articles." + c + " AS Articles__" + c
	}
	return out
}

// Ports: ORM/Query/SelectQueryTest::testSelectAllExcept, ORM/Query/SelectQueryTest::testSelectAllExceptWithMulitpleCalls
// SelectAllExcept reads every column but the named ones, so a list page
// can leave out a large text column; a second call adds what the first
// left out unless overwrite drops what was selected, and the entity read
// has the excluded fields at their zero value.
func TestSelectAllExcept(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()
		for _, tc := range []struct {
			q    *orm.Query[ormtest.Article]
			want []string
		}{
			{articles.Find().SelectAllExcept([]string{"body"}, false),
				aliased("id", "user_id", "title", "published", "score", "order", "created")},
			{articles.Find().SelectAllExcept([]string{"body"}, false).SelectAllExcept([]string{"published"}, false),
				aliased("id", "user_id", "title", "published", "score", "order", "created", "body")},
			{articles.Find().SelectAllExcept([]string{"body"}, false).SelectAllExcept([]string{"published", "body"}, false),
				aliased("id", "user_id", "title", "published", "score", "order", "created")},
			{articles.Find().SelectAllExcept([]string{"body"}, false).SelectAllExcept([]string{"published", "body"}, true),
				aliased("id", "user_id", "title", "score", "order", "created")},
		} {
			sql, err := tc.q.SQL(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got := selectList(t, sql); strings.Join(got, ", ") != strings.Join(tc.want, ", ") {
				t.Errorf("select = %v\nwant %v", got, tc.want)
			}
		}
		a, err := articles.Find().SelectAllExcept([]string{"body", "published"}, false).Where(map[string]any{"Articles.id": 1}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if a.ID != 1 || a.Title != "First" || a.Body != nil || a.Published {
			t.Errorf("entity = %+v; want id and title read, body and published left out", a)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testSelectAlso
// SelectAlso (or an alias with auto fields on) reads a computed value
// beside every column, in the order the fields were chosen, so an index
// page can show a derived figure without losing the entity's columns.
func TestSelectAlso(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[selectedArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: name})
		ctx := context.Background()
		rest := aliased("user_id", "title", "body", "published", "score", "order", "created")
		extra := "Articles.id AS extra"
		for _, tc := range []struct {
			q    *orm.Query[selectedArticle]
			want []string
		}{
			{articles.Find().SelectAs("extra", "Articles.id").EnableAutoFields(true),
				append([]string{extra, aliased("id")[0]}, rest...)},
			{articles.Find().Select("id").SelectAs("extra", "Articles.id").EnableAutoFields(true),
				append([]string{aliased("id")[0], extra}, rest...)},
			{articles.Find().SelectAs("extra", "Articles.id").SelectAlso("id"),
				append([]string{extra, aliased("id")[0]}, rest...)},
		} {
			q := tc.q.Where(map[string]any{"Articles.user_id": 8})
			sql, err := q.SQL(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got := selectList(t, sql); strings.Join(got, ", ") != strings.Join(tc.want, ", ") {
				t.Errorf("select = %v\nwant %v", got, tc.want)
			}
			a, err := q.FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if a.Extra != 2 || a.ID != 2 || a.UserID != 8 || a.Title != "Second" {
				t.Errorf("entity = %+v; want extra 2 beside the columns of article 2", a)
			}
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testAutoFields, ORM/Query/SelectQueryTest::testAutoFieldsCount
// A selected expression replaces the default columns unless auto fields
// are on; with them the entity has both. Count ignores the selection.
func TestSelectAutoFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		addThirdArticle(t, kind, name)
		articles := orm.NewTable[selectedArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: name})
		ctx := context.Background()
		a, err := articles.Find().SelectAs("my_field", "(SELECT 20)").EnableAutoFields(true).OrderByAsc("Articles.id").FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if a.MyField != 20 || a.ID != 1 || a.Title != "First" {
			t.Errorf("auto fields entity = %+v; want my_field 20 and the columns", a)
		}
		a, err = articles.Find().SelectAs("my_field", "(SELECT 20)").FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if a.MyField != 20 || a.ID != 0 || a.Title != "" {
			t.Errorf("entity = %+v; want only my_field", a)
		}
		n, err := articles.Find().SelectAs("my_field", "(SELECT (2 + 2))").EnableAutoFields(true).Count(ctx)
		if err != nil || n != 3 {
			t.Errorf("Count = %d, %v; want 3", n, err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testSelectTypeInferSimpleAliases
// A column read under another alias is converted with that column's type,
// so a timestamp aliased into a time field is the instant stored; a
// value under an alias no field has is read and dropped.
func TestSelectTypeInferSimpleAliases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[selectedArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: name})
		ctx := context.Background()
		a, err := articles.Find().Select("created").SelectAs("updated_time", "created").SelectAs("nowhere", "title").
			Where(map[string]any{"Articles.id": 2}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
		if !a.Created.Equal(want) || !a.UpdatedTime.Equal(want) {
			t.Errorf("created = %v, updated_time = %v; want both %v", a.Created, a.UpdatedTime, want)
		}
		if a.Title != "" || a.ID != 0 {
			t.Errorf("entity = %+v; want only the two times", a)
		}
	})
}
