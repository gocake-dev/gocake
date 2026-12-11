package associationtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Crew is a source whose associations bind on its code, not its id.
type Crew struct {
	orm.Entity
	ID      int
	Code    string
	Name    string
	Members []CrewMember
	Badge   *CrewBadge
}

// CrewMember belongs to a Crew by crew_code.
type CrewMember struct {
	orm.Entity
	ID       int
	CrewCode string
	Name     string
}

// CrewBadge is a Crew's one badge, by crew_code.
type CrewBadge struct {
	orm.Entity
	ID       int
	CrewCode string
	Label    string
}

// A dependent hasMany or hasOne deletes by the source's binding key. An
// entity read without that column has no value for it (CakePHP's entity
// has no such property, so DependentDeleteHelper skips the cascade); the
// Go field's zero value must not stand in for it, or deleting a crew read
// with only its id would delete the rows of another crew whose code is
// the empty string. A binding key that was read, even as "", or that code
// set, still cascades.
func TestDependentDeleteSkipsUnloadedBindingKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "code VARCHAR(20) NOT NULL, name VARCHAR(50)", "crews")
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		for _, stmt := range []string{
			"CREATE TABLE crew_members (id " + pk + ", crew_code VARCHAR(20) NOT NULL, name VARCHAR(50))",
			"CREATE TABLE crew_badges (id " + pk + ", crew_code VARCHAR(20) NOT NULL, label VARCHAR(50))",
			"INSERT INTO crews (code, name) VALUES ('red', 'Red'), ('', 'Blank'), ('blue', 'Blue')",
			"INSERT INTO crew_members (crew_code, name) VALUES ('red', 'r1'), ('', 'b1'), ('', 'b2'), ('blue', 'u1')",
			"INSERT INTO crew_badges (crew_code, label) VALUES ('red', 'R'), ('', 'B'), ('blue', 'U')",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		crews := orm.NewTable[Crew](orm.TableConfig{Alias: "Crews", Connection: name})
		members := orm.NewTable[CrewMember](orm.TableConfig{Alias: "CrewMembers", Connection: name})
		badges := orm.NewTable[CrewBadge](orm.TableConfig{Alias: "CrewBadges", Connection: name})
		orm.AddHasMany(crews, "Members", members, orm.HasManyConfig{Property: "members", ForeignKey: []string{"crew_code"}, BindingKey: []string{"code"}, Dependent: true})
		orm.AddHasOne(crews, "Badge", badges, orm.HasOneConfig{Property: "badge", ForeignKey: []string{"crew_code"}, BindingKey: []string{"code"}, Dependent: true})
		left := func(table string) []string {
			t.Helper()
			var out []string
			if table == "members" {
				rows, err := members.Find().OrderBy("id").All(ctx)
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range rows {
					out = append(out, r.Name)
				}
				return out
			}
			rows, err := badges.Find().OrderBy("id").All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range rows {
				out = append(out, r.Label)
			}
			return out
		}
		same := func(got []string, want ...string) bool {
			if len(got) != len(want) {
				return false
			}
			for i := range got {
				if got[i] != want[i] {
					return false
				}
			}
			return true
		}

		// Red read with only its id: no code, so nothing cascades, and
		// the blank crew's rows stay.
		red, err := crews.Find().Select("id").Where(map[string]any{"name": "Red"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := crews.Delete(ctx, red); err != nil || !ok {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		if got := left("members"); !same(got, "r1", "b1", "b2", "u1") {
			t.Errorf("members after deleting a crew read without its code = %v", got)
		}
		if got := left("badges"); !same(got, "R", "B", "U") {
			t.Errorf("badges after deleting a crew read without its code = %v", got)
		}

		// The blank crew read in full: its code "" was loaded, so its
		// rows go.
		blank, err := crews.Find().Where(map[string]any{"name": "Blank"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := crews.Delete(ctx, blank); err != nil || !ok {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		if got := left("members"); !same(got, "r1", "u1") {
			t.Errorf("members after deleting the blank crew = %v", got)
		}
		if got := left("badges"); !same(got, "R", "U") {
			t.Errorf("badges after deleting the blank crew = %v", got)
		}

		// Blue read without its code, then given it in code: it cascades.
		blue, err := crews.Find().Select("id").Where(map[string]any{"name": "Blue"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := orm.SetColumnValue(blue, "code", "blue"); err != nil {
			t.Fatal(err)
		}
		if ok, err := crews.Delete(ctx, blue); err != nil || !ok {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		if got := left("members"); !same(got, "r1") {
			t.Errorf("members after deleting blue with its code set = %v", got)
		}
		if got := left("badges"); !same(got, "R") {
			t.Errorf("badges after deleting blue with its code set = %v", got)
		}
	})
}

// A cached partial read must keep what the read left out: the cache
// copies the entity on the way in and on every hit, and a copy that
// forgot the unloaded columns would let the zero code of a crew read with
// only its id stand in for the real one on a cache hit, so the cascade
// would delete the blank crew's members (REV-136).
func TestCachedPartialReadKeepsUnloadedColumns(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "code VARCHAR(20) NOT NULL, name VARCHAR(50)", "crews")
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		for _, stmt := range []string{
			"CREATE TABLE crew_members (id " + pk + ", crew_code VARCHAR(20) NOT NULL, name VARCHAR(50))",
			"INSERT INTO crews (code, name) VALUES ('red', 'Red'), ('', 'Blank')",
			"INSERT INTO crew_members (crew_code, name) VALUES ('red', 'r1'), ('', 'b1')",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		crews := orm.NewTable[Crew](orm.TableConfig{Alias: "Crews", Connection: name})
		members := orm.NewTable[CrewMember](orm.TableConfig{Alias: "CrewMembers", Connection: name})
		orm.AddHasMany(crews, "Members", members, orm.HasManyConfig{Property: "members", ForeignKey: []string{"crew_code"}, BindingKey: []string{"code"}, Dependent: true})
		cacher := &datasource.QueryCacher{Key: "red-crew", Engine: cache.NewArrayEngine(0)}
		read := func() *Crew {
			t.Helper()
			red, err := crews.Find().Select("id", "name").Where(map[string]any{"name": "Red"}).Cache(cacher).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return red
		}
		read()
		red := read() // a cache hit
		if ok, err := crews.Delete(ctx, red); err != nil || !ok {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		n, err := members.Find().Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n != 2 {
			t.Errorf("members after deleting a cached crew read without its code = %d, want 2", n)
		}
	})
}
