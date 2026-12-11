package tablefindtest

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

type findUser struct {
	orm.Entity
	ID       int
	Username string
	Password string
	Created  time.Time
	Updated  time.Time
}

func seedFindUsers(t *testing.T, kind, dsn string) *orm.Table[findUser] {
	t.Helper()
	const pw = "$2a$10$u05j8FjsvLBNdfhBhc21LOuVMpzpabVXQ9OpC2wO3pSO0q6t7HHMO"
	_, name := ormtest.OpenDB(t, kind, dsn,
		`CREATE TABLE users (id INTEGER PRIMARY KEY, username VARCHAR(255), password VARCHAR(255), created TIMESTAMP, updated TIMESTAMP)`,
		`INSERT INTO users (id, username, password, created, updated) VALUES (1, 'mariano', '`+pw+`', '2007-03-17 01:16:23', '2007-03-17 01:18:31')`,
		`INSERT INTO users (id, username, password, created, updated) VALUES (2, 'nate', '`+pw+`', '2008-03-17 01:18:23', '2008-03-17 01:20:31')`,
		`INSERT INTO users (id, username, password, created, updated) VALUES (3, 'larry', '`+pw+`', '2010-05-10 01:20:23', '2010-05-10 01:22:31')`,
		`INSERT INTO users (id, username, password, created, updated) VALUES (4, 'garrett', '`+pw+`', '2012-06-10 01:22:23', '2012-06-10 01:24:31')`,
	)
	return orm.NewTable[findUser](orm.TableConfig{Alias: "users", Table: "users", Connection: name})
}

// Ports: ORM/TableTest::testFindAllNoFieldsAndNoHydration
// AllRows with no explicit Select returns every column converted to Go types
// (including time.Time for DATETIME columns).
func TestTableFindAllNoFieldsAndNoHydration(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table := seedFindUsers(t, kind, dsn)
		const pw = "$2a$10$u05j8FjsvLBNdfhBhc21LOuVMpzpabVXQ9OpC2wO3pSO0q6t7HHMO"

		rows, err := table.Find().
			Where(map[string]any{"id IN": []int{1, 2}}).
			OrderByAsc("id").
			AllRows(ctx)
		if err != nil {
			t.Fatalf("AllRows: %v", err)
		}
		want := []map[string]any{
			{
				"id":       int64(1),
				"username": "mariano",
				"password": pw,
				"created":  time.Date(2007, 3, 17, 1, 16, 23, 0, time.UTC),
				"updated":  time.Date(2007, 3, 17, 1, 18, 31, 0, time.UTC),
			},
			{
				"id":       int64(2),
				"username": "nate",
				"password": pw,
				"created":  time.Date(2008, 3, 17, 1, 18, 23, 0, time.UTC),
				"updated":  time.Date(2008, 3, 17, 1, 20, 31, 0, time.UTC),
			},
		}
		for _, r := range rows {
			if ts, ok := r["created"].(time.Time); ok {
				r["created"] = ts.UTC()
			}
			if ts, ok := r["updated"].(time.Time); ok {
				r["updated"] = ts.UTC()
			}
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v\nwant   %#v", rows, want)
		}
	})
}

// Ports: ORM/TableTest::testFindAllSomeFieldsNoHydration
// AllRows with selected columns and aliased columns returns only those keys.
func TestTableFindAllSomeFieldsNoHydration(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table := seedFindUsers(t, kind, dsn)
		const pw = "$2a$10$u05j8FjsvLBNdfhBhc21LOuVMpzpabVXQ9OpC2wO3pSO0q6t7HHMO"

		rows, err := table.Find().
			Select("username", "password").
			OrderByAsc("username").
			AllRows(ctx)
		if err != nil {
			t.Fatalf("AllRows: %v", err)
		}
		want := []map[string]any{
			{"username": "garrett", "password": pw},
			{"username": "larry", "password": pw},
			{"username": "mariano", "password": pw},
			{"username": "nate", "password": pw},
		}
		for _, r := range rows {
			if ts, ok := r["created"].(time.Time); ok {
				r["created"] = ts.UTC()
			}
			if ts, ok := r["updated"].(time.Time); ok {
				r["updated"] = ts.UTC()
			}
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v\nwant   %#v", rows, want)
		}

		aliased, err := table.Find().
			SelectAs("foo", "username").
			Select("password").
			OrderByAsc("username").
			AllRows(ctx)
		if err != nil {
			t.Fatalf("AllRows(aliased): %v", err)
		}
		wantAliased := []map[string]any{
			{"foo": "garrett", "password": pw},
			{"foo": "larry", "password": pw},
			{"foo": "mariano", "password": pw},
			{"foo": "nate", "password": pw},
		}
		if !reflect.DeepEqual(aliased, wantAliased) {
			t.Errorf("aliased = %#v\nwant      %#v", aliased, wantAliased)
		}
	})
}

// Ports: ORM/TableTest::testFindAllConditionAutoTypes
// Conditions comparing DATETIME columns against time.Time values automatically
// bind with the column's database type, both unqualified and table-qualified
// inside OR expressions.
func TestTableFindAllConditionAutoTypes(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table := seedFindUsers(t, kind, dsn)

		rows, err := table.Find().
			Select("id", "username").
			Where(map[string]any{"created >=": time.Date(2010, 1, 22, 0, 0, 0, 0, time.UTC)}).
			OrderByAsc("id").
			AllRows(ctx)
		if err != nil {
			t.Fatalf("AllRows: %v", err)
		}
		want := []map[string]any{
			{"id": int64(3), "username": "larry"},
			{"id": int64(4), "username": "garrett"},
		}
		for _, r := range rows {
			if ts, ok := r["created"].(time.Time); ok {
				r["created"] = ts.UTC()
			}
			if ts, ok := r["updated"].(time.Time); ok {
				r["updated"] = ts.UTC()
			}
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v, want %#v", rows, want)
		}

		rows2, err := table.Find().
			Select("id", "username").
			Where(map[string]any{
				"OR": map[string]any{
					"created >=":    time.Date(2010, 1, 22, 0, 0, 0, 0, time.UTC),
					"users.created": time.Date(2008, 3, 17, 1, 18, 23, 0, time.UTC),
				},
			}).
			OrderByAsc("id").
			AllRows(ctx)
		if err != nil {
			t.Fatalf("AllRows(OR): %v", err)
		}
		want2 := []map[string]any{
			{"id": int64(2), "username": "nate"},
			{"id": int64(3), "username": "larry"},
			{"id": int64(4), "username": "garrett"},
		}
		if !reflect.DeepEqual(rows2, want2) {
			t.Errorf("rows2 = %#v, want %#v", rows2, want2)
		}
	})
}

// Ports: ORM/TableTest::testFindApplyOptions, ORM/TableTest::testSimplifiedFind
// Table.Find invokes the table's "all" finder automatically, and ApplyOptions
// applies structured FindOptions (such as Select) to the query.
func TestTableFindApplyOptionsAndSimplifiedFind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table := seedFindUsers(t, kind, dsn)

		var allCalled int
		table.AddFinder("all", func(q *orm.Query[findUser], _ ...any) (*orm.Query[findUser], error) {
			allCalled++
			return q, nil
		})

		q := table.Find().ApplyOptions(orm.FindOptions{
			Fields: []any{"id", "username"},
		}).OrderByAsc("id").Limit(1)
		if allCalled != 1 {
			t.Errorf("all finder called %d times, want 1", allCalled)
		}
		rows, err := q.AllRows(ctx)
		if err != nil {
			t.Fatalf("AllRows: %v", err)
		}
		want := []map[string]any{{"id": int64(1), "username": "mariano"}}
		for _, r := range rows {
			if ts, ok := r["created"].(time.Time); ok {
				r["created"] = ts.UTC()
			}
			if ts, ok := r["updated"].(time.Time); ok {
				r["updated"] = ts.UTC()
			}
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("rows = %#v, want %#v", rows, want)
		}
	})
}

// Ports: ORM/TableTest::testFindTypedParameters, ORM/TableTest::testFindForFinderVariadic, ORM/TableTest::testStackingFinders
// Custom finders accept positional and variadic arguments, match names
// case-insensitively, and can be stacked in sequence on a single Query.
func TestTableFindParametersVariadicAndStacking(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		authors := ormtest.SeedAuthors(t, kind, dsn)

		authors.AddFinder("withIdArgument", func(q *orm.Query[ormtest.Author], args ...any) (*orm.Query[ormtest.Author], error) {
			return q.Where(map[string]any{"Authors.id": args[0]}), nil
		})
		var variadicSeen []any
		authors.AddFinder("variadic", func(q *orm.Query[ormtest.Author], args ...any) (*orm.Query[ormtest.Author], error) {
			variadicSeen = append([]any(nil), args...)
			return q, nil
		})
		authors.AddFinder("namedLike", func(q *orm.Query[ormtest.Author], args ...any) (*orm.Query[ormtest.Author], error) {
			return q.Where(map[string]any{"Authors.name": args[0]}), nil
		})

		// Case-insensitive lookup + argument passing.
		a, err := authors.Find().Find("WithIdArgument", 2).First(ctx)
		if err != nil || a == nil || a.ID != 2 {
			t.Fatalf("WithIdArgument(2) = (%+v, %v), want id 2", a, err)
		}

		// Variadic arguments forwarded cleanly.
		if _, err := authors.Find().Find("variadic", "one", "bar").All(ctx); err != nil {
			t.Fatalf("variadic: %v", err)
		}
		if !reflect.DeepEqual(variadicSeen, []any{"one", "bar"}) {
			t.Errorf("variadicSeen = %#v, want [one bar]", variadicSeen)
		}
		if _, err := authors.Find().Find("variadic").All(ctx); err != nil {
			t.Fatalf("variadic empty: %v", err)
		}
		if len(variadicSeen) != 0 {
			t.Errorf("variadicSeen = %#v, want empty", variadicSeen)
		}

		// Stacking finders narrows the same query.
		stacked, err := authors.Find().
			Find("withIdArgument", 2).
			Find("namedLike", a.Name).
			First(ctx)
		if err != nil || stacked == nil || stacked.ID != 2 {
			t.Fatalf("stacked = (%+v, %v), want id 2", stacked, err)
		}
	})
}

type sluggableStubBehavior struct{}

func (*sluggableStubBehavior) FindNoSlug(q orm.AnyQuery, _ ...any) (orm.AnyQuery, error) {
	return q, nil
}

// Ports: ORM/TableTest::testHasFinder
// HasFinder reports true for built-in "all", table-registered finders, and
// behavior-provided finders, and false for unknown names.
func TestTableHasFinder(t *testing.T) {
	table := orm.NewTable[ormtest.Author](orm.TableConfig{Alias: "Articles"})
	table.AddBehavior("Sluggable", &sluggableStubBehavior{})

	if !table.HasFinder("all") {
		t.Error("HasFinder(all) = false, want true")
	}
	if !table.HasFinder("noSlug") {
		t.Error("HasFinder(noSlug) = false, want true")
	}
	if table.HasFinder("noFind") {
		t.Error("HasFinder(noFind) = true, want false")
	}
}
