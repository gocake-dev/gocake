package querytest

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Query/SelectQueryTest::testApplyOptions
// A finder or paginator hands the query all its clauses at once: each
// option lands in the clause its builder method fills (a raw join before
// the association joins, contain registered), so an options struct and
// the method calls build the same SQL.
func TestApplyOptions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		tables := ormtest.SeedJoins(t, kind, dsn)
		orm.AddBelongsTo(tables.Articles, "Authors", tables.Authors, orm.BelongsToConfig{Property: "author"})
		ctx := context.Background()
		limit, offset := 1, 5
		q := tables.Articles.Find().ApplyOptions(orm.FindOptions{
			Fields:     []any{"field_a", "field_b"},
			Conditions: map[string]any{"field_a": 1, "field_b": "something"},
			Limit:      &limit,
			Order:      map[string]any{"a": "ASC"},
			Offset:     &offset,
			Group:      []any{"field_a"},
			Having:     map[string]any{"field_a >": 100},
			Contain:    []string{"Authors"},
			Join:       []orm.QueryJoin{{Table: "table_a", Conditions: []any{"a > b"}}},
		})
		sql, err := q.SQL(ctx)
		if err != nil {
			t.Fatal(err)
		}
		sql = ormtest.Unquoted(sql)
		for _, want := range []string{
			"SELECT Articles.field_a AS Articles__field_a, Articles.field_b AS Articles__field_b ",
			" FROM articles Articles INNER JOIN table_a table_a ON a > b LEFT JOIN authors Authors ON ",
			" WHERE (field_a = :c0 AND field_b = :c1) GROUP BY field_a HAVING field_a > :c2 ORDER BY a ASC LIMIT 1 OFFSET 5",
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("SQL lacks %q:\n%s", want, sql)
			}
		}
		if got := q.Contained(); !reflect.DeepEqual(got, []string{"Authors"}) {
			t.Errorf("Contained = %v; want [Authors]", got)
		}

		// The same options run: article 3 is the second of mariano's.
		limit, page := 1, 2
		got, err := tables.Articles.Find().ApplyOptions(orm.FindOptions{
			Conditions: map[string]any{"a.name": "mariano"},
			Join:       []orm.QueryJoin{{Table: "authors", Alias: "a", Conditions: map[string]any{"a.id": database.NewIdentifierExpression("Articles.author_id")}}},
			Order:      "Articles.id",
			Limit:      &limit,
			Page:       &page,
			Contain:    []string{"Authors"},
		}).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].ID != 3 || got[0].Author == nil || got[0].Author.Name != "mariano" {
			t.Errorf("found %+v; want article 3 with its author", got)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testApplyOptionsSelectWhere, ORM/Query/SelectQueryTest::testApplyOptionsIgnoreNull
// CakePHP's newer option names (select, where, orderBy, groupBy) are the
// same fields here, and an option left unset adds nothing: an empty
// FindOptions leaves the query reading every column.
func TestApplyOptionsSelectWhere(t *testing.T) {
	ctx := context.Background()
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		sql, err := articles.Find().ApplyOptions(orm.FindOptions{
			Fields:     []any{"field_a", "field_b"},
			Conditions: map[string]any{"field_a": 1, "field_b": "something"},
			Order:      []any{"field_a"},
			Group:      []any{"field_b"},
		}).SQL(ctx)
		if err != nil {
			t.Fatal(err)
		}
		want := "SELECT Articles.field_a AS Articles__field_a, Articles.field_b AS Articles__field_b FROM articles Articles WHERE (field_a = :c0 AND field_b = :c1) GROUP BY field_b ORDER BY field_a"
		if got := ormtest.Unquoted(sql); got != want {
			t.Errorf("SQL = %s\nwant %s", got, want)
		}

		plain, err := articles.Find().SQL(ctx)
		if err != nil {
			t.Fatal(err)
		}
		empty, err := articles.Find().ApplyOptions(orm.FindOptions{}).SQL(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if empty != plain {
			t.Errorf("empty options: %s\nwant %s", empty, plain)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testApplyOptionsPageIsLast
// Page is applied after Limit whatever the order the options are
// written in, so page 3 of 5 skips 10 rows rather than paging by the
// default limit.
func TestApplyOptionsPageIsLast(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()
		page, limit := 3, 5
		sql, err := articles.Find().ApplyOptions(orm.FindOptions{Page: &page, Limit: &limit}).SQL(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(sql, " LIMIT 5 OFFSET 10") {
			t.Errorf("SQL = %s; want LIMIT 5 OFFSET 10", sql)
		}

		// Page alone pages by the query's limit, or the default one.
		for _, tc := range []struct {
			q    *orm.Query[ormtest.Article]
			want string
		}{
			{articles.Find().Limit(10).Page(3), " LIMIT 10 OFFSET 20"},
			{articles.Find().Page(2), " LIMIT 25 OFFSET 25"},
			{articles.Find().Page(2, 4), " LIMIT 4 OFFSET 4"},
		} {
			sql, err := tc.q.SQL(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(sql, tc.want) {
				t.Errorf("SQL = %s; want it to end with %s", sql, tc.want)
			}
		}
		if _, err := articles.Find().Page(0).All(ctx); !errors.Is(err, database.ErrInvalidQuery) {
			t.Errorf("page 0: err = %v; want ErrInvalidQuery", err)
		}
	})
}

// Ports: ORM/Query/SelectQueryTest::testGetOptions
// Options that are not clauses are kept for the finders and beforeFind
// listeners that read them; a later ApplyOptions adds to them and wins
// for a name given twice, and the clauses applied are not among them.
func TestQueryOptions(t *testing.T) {
	articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles"})
	q := articles.Find().ApplyOptions(orm.FindOptions{
		Fields: []any{"id", "name"},
		Custom: map[string]any{"doABarrelRoll": true},
	})
	if got := q.Options(); !reflect.DeepEqual(got, map[string]any{"doABarrelRoll": true}) {
		t.Errorf("Options = %v; want doABarrelRoll true", got)
	}
	q.ApplyOptions(orm.FindOptions{Custom: map[string]any{"doABarrelRoll": false, "doAwesome": true}})
	want := map[string]any{"doABarrelRoll": false, "doAwesome": true}
	got := q.Options()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Options = %v; want %v", got, want)
	}
	got["doAwesome"] = false
	if q.Options()["doAwesome"] != true {
		t.Error("changing what Options returned changed the query's options")
	}
}

// Ports: ORM/Query/SelectQueryTest::testGetRepository
// A query knows the table it reads, so code handed only the query (a
// beforeFind listener, a paginator) can reach the table's schema and
// associations.
func TestQueryRepository(t *testing.T) {
	articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles"})
	if got := articles.Find().Repository(); got != articles {
		t.Errorf("Repository = %v; want the table", got)
	}
}
