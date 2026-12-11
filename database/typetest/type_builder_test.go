package typetest

import (
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// A query's type builder decides which type a value bound by name is
// converted with when the query runs: the ORM uses it to write times in
// the connection's session zone, so without it a time.Time is written
// in its own zone, as BuildType's datetime writes it.
func TestQueryTypeBuilderConvertsBoundValues(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
		zone := time.FixedZone("", 5*3600+1800)
		zoned := func(name string) database.Type {
			if name == "datetime" {
				return database.NewDateTimeType(name).SetDatabaseTimezone(zone)
			}
			return database.BuildType(name)
		}
		cond := map[string]any{"starts_at": at}
		types := map[string]string{"starts_at": "datetime"}
		for _, tc := range []struct {
			name  string
			build func(string) database.Type
			want  string
		}{
			{"default", nil, "2026-03-01 10:00:00"},
			{"zoned", zoned, "2026-03-01 15:30:00"},
		} {
			queries := map[string]interface {
				Statement() (string, []any, error)
			}{
				"select": c.SelectQuery().Select("id").From("shifts").Where(cond, types).SetTypeBuilder(tc.build),
				"update": c.UpdateQuery("shifts").Set("id", 1).Where(cond, types).SetTypeBuilder(tc.build),
				"delete": c.DeleteQuery("shifts").Where(cond, types).SetTypeBuilder(tc.build),
				"insert": c.InsertQuery("shifts").Insert("starts_at").Types(types).Values(cond).SetTypeBuilder(tc.build),
			}
			for kindOf, q := range queries {
				_, args, err := q.Statement()
				if err != nil {
					t.Fatalf("%s %s: %v", tc.name, kindOf, err)
				}
				if len(args) == 0 || args[len(args)-1] != tc.want {
					t.Errorf("%s %s: args %v, want the time bound as %q", tc.name, kindOf, args, tc.want)
				}
			}
		}
	})
}
