package associationtest

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// SiteUser is a row of the users fixture, with the login of the same name,
// its one site author and its site authors, all by username.
type SiteUser struct {
	orm.Entity
	ID          int
	Username    string
	AuthUser    *Login
	SiteAuthor  *ormtest.SiteAuthor
	SiteAuthors []ormtest.SiteAuthor
}

// Login is a row of the auth_users fixture.
type Login struct {
	orm.Entity
	ID       int
	Username string
}

// seedBindingKeys makes the users, auth_users and site_authors fixtures of
// BindingKeyTest (the same usernames, inserted in a different order in
// auth_users) and returns the connection's name.
func seedBindingKeys(t *testing.T, kind, dsn string) string {
	t.Helper()
	name := ormtest.Connect(t, kind, dsn)
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE users (id " + pk + ", username VARCHAR(256))",
		"INSERT INTO users (username) VALUES ('mariano'), ('nate'), ('larry'), ('garrett')",
		"CREATE TABLE auth_users (id " + pk + ", username VARCHAR(256))",
		"INSERT INTO auth_users (username) VALUES ('mariano'), ('larry'), ('chartjes'), ('garrett'), ('nate')",
		"CREATE TABLE site_authors (id INTEGER PRIMARY KEY, name VARCHAR(255), site_id INTEGER)",
		"INSERT INTO site_authors (id, name, site_id) VALUES (1, 'mark', 1), (2, 'juan', 2), (3, 'jose', 2), (4, 'andy', 1)",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return name
}

// Ports: ORM/BindingKeyTest::testBelongsto
// A belongsTo whose foreign key refers to a column other than the
// target's primary key (username to username here) attaches the row with
// that value, joined or selected: each user gets the login of its name,
// whatever that login's id.
func TestBindingKeyBelongsTo(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := seedBindingKeys(t, kind, dsn)
		for _, strategy := range []orm.Strategy{orm.StrategyJoin, orm.StrategySelect} {
			users := orm.NewTable[SiteUser](orm.TableConfig{Alias: "Users", Connection: name})
			logins := orm.NewTable[Login](orm.TableConfig{Alias: "AuthUsers", Connection: name})
			orm.AddBelongsTo(users, "AuthUsers", logins, orm.BelongsToConfig{BindingKey: []string{"username"}, ForeignKey: []string{"username"}, Strategy: strategy})
			got, err := users.Find().Contain("AuthUsers").All(ctx)
			if err != nil {
				t.Fatal(strategy, err)
			}
			names := map[string]string{}
			ids := map[int]int{}
			for _, u := range got {
				if u.AuthUser == nil {
					t.Errorf("%s: user %s has no login", strategy, u.Username)
					continue
				}
				names[u.Username] = u.AuthUser.Username
				ids[u.ID] = u.AuthUser.ID
			}
			if want := map[string]string{"mariano": "mariano", "nate": "nate", "larry": "larry", "garrett": "garrett"}; !reflect.DeepEqual(names, want) {
				t.Errorf("%s: logins by username = %v, want %v", strategy, names, want)
			}
			if want := map[int]int{1: 1, 2: 5, 3: 2, 4: 4}; !reflect.DeepEqual(ids, want) {
				t.Errorf("%s: login ids by user id = %v, want %v", strategy, ids, want)
			}
		}
	})
}

// Ports: ORM/BindingKeyTest::testHasOne
// A hasOne whose foreign key (the author's name) holds a source column
// other than its primary key (the username) attaches the row holding that
// value, joined or selected: a user renamed to jose gets author 3.
func TestBindingKeyHasOne(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := seedBindingKeys(t, kind, dsn)
		for i, strategy := range []orm.Strategy{orm.StrategyJoin, orm.StrategySelect} {
			users := orm.NewTable[SiteUser](orm.TableConfig{Alias: "Users", Connection: name})
			authors := orm.NewTable[ormtest.SiteAuthor](orm.TableConfig{Alias: "SiteAuthors", Connection: name})
			orm.AddHasOne(users, "SiteAuthors", authors, orm.HasOneConfig{BindingKey: []string{"username"}, ForeignKey: []string{"name"}, Strategy: strategy})
			if i == 0 {
				if _, err := users.UpdateAll(ctx, map[string]any{"username": "jose"}, map[string]any{"username": "garrett"}); err != nil {
					t.Fatal(err)
				}
			}
			u, err := users.Find().Contain("SiteAuthors").Where(map[string]any{"username": "jose"}).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(strategy, err)
			}
			if u.SiteAuthor == nil || u.SiteAuthor.ID != 3 {
				t.Errorf("%s: jose's site author = %+v, want 3", strategy, u.SiteAuthor)
			}
		}
	})
}

// Ports: ORM/BindingKeyTest::testHasMany
// A hasMany by a binding key other than the primary key collects every
// target row holding the source's value, read by the sources' keys or
// through the sources' query as a subquery: garrett's name is put on
// authors 3 and 4 through the association, and garrett gets both.
func TestBindingKeyHasMany(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := seedBindingKeys(t, kind, dsn)
		for i, strategy := range []orm.Strategy{orm.StrategySubquery, orm.StrategySelect} {
			users := orm.NewTable[SiteUser](orm.TableConfig{Alias: "Users", Connection: name})
			authors := orm.NewTable[ormtest.SiteAuthor](orm.TableConfig{Alias: "SiteAuthors", Connection: name})
			assoc := orm.AddHasMany(users, "SiteAuthors", authors, orm.HasManyConfig{BindingKey: []string{"username"}, ForeignKey: []string{"name"}, Strategy: strategy})
			if i == 0 {
				if n, err := assoc.UpdateAll(ctx, map[string]any{"name": "garrett"}, map[string]any{"id >": 2}); err != nil || n != 2 {
					t.Fatal(n, err)
				}
			}
			got, err := users.Find().Contain("SiteAuthors").Where(map[string]any{"username": "garrett"}).All(ctx)
			if err != nil {
				t.Fatal(strategy, err)
			}
			var ids []int
			for _, u := range got {
				for _, a := range u.SiteAuthors {
					ids = append(ids, a.ID)
				}
			}
			sort.Ints(ids)
			if want := []int{3, 4}; !reflect.DeepEqual(ids, want) {
				t.Errorf("%s: garrett's site authors = %v, want %v", strategy, ids, want)
			}
		}
	})
}
