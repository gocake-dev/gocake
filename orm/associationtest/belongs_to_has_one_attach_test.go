package associationtest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// attachCompany is the Companies table of BelongsToTest.
type attachCompany struct {
	orm.Entity
	ID          int
	CompanyName string
	IsActive    bool
}

// attachClient is the Clients table of BelongsToTest, which belongs to a
// company.
type attachClient struct {
	orm.Entity
	ID         int
	ClientName string
	CompanyID  *int
	Company    *attachCompany
}

// attachAuthor is CakePHP's Authors fixture; Formatted is what TestApp's
// AuthorsTable::findFormatted fills.
type attachAuthor struct {
	orm.Entity
	ID        int
	Name      string
	Formatted string `orm:"formatted,virtual"`
}

// attachArticle is CakePHP's Articles fixture with its author.
type attachArticle struct {
	orm.Entity
	ID       int
	AuthorID *int
	Title    string
	Author   *attachAuthor
}

// attachUser is CakePHP's Users fixture with its profile.
type attachUser struct {
	orm.Entity
	ID       int
	Username string
	Profile  *ormtest.ProxyProfile
}

// attachTables are the tables of the attach tests, without associations.
type attachTables struct {
	companies *orm.Table[attachCompany]
	clients   *orm.Table[attachClient]
	authors   *orm.Table[attachAuthor]
	articles  *orm.Table[attachArticle]
	users     *orm.Table[attachUser]
	profiles  *orm.Table[ormtest.ProxyProfile]
	name      string
}

// seedAttach makes seedProxy's fixtures (authors, users, articles,
// profiles) and a companies table (1 active, 2 not) with two clients, one
// of each company. The authors table has TestApp's "formatted" finder.
func seedAttach(t *testing.T, kind, dsn string) attachTables {
	t.Helper()
	p := ormtest.SeedProxy(t, kind, dsn)
	name := p.Name
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE companies (id " + pk + ", company_name VARCHAR(50), is_active BOOLEAN NOT NULL)",
		"INSERT INTO companies (company_name, is_active) VALUES ('CakePHP', " + ormtest.BoolSQL(kind, true) + "), ('Gone', " + ormtest.BoolSQL(kind, false) + ")",
		"CREATE TABLE clients (id " + pk + ", client_name VARCHAR(50), company_id INTEGER NULL)",
		"INSERT INTO clients (client_name, company_id) VALUES ('first', 1), ('second', 2)",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	tables := attachTables{
		companies: orm.NewTable[attachCompany](orm.TableConfig{Alias: "Companies", Connection: name}),
		clients:   orm.NewTable[attachClient](orm.TableConfig{Alias: "Clients", Connection: name}),
		authors:   orm.NewTable[attachAuthor](orm.TableConfig{Alias: "Authors", Connection: name}),
		articles:  orm.NewTable[attachArticle](orm.TableConfig{Alias: "Articles", Connection: name}),
		users:     orm.NewTable[attachUser](orm.TableConfig{Alias: "Users", Connection: name}),
		profiles:  p.Profiles,
		name:      name,
	}
	tables.authors.AddFinder("formatted", func(q *orm.Query[attachAuthor], _ ...any) (*orm.Query[attachAuthor], error) {
		return q.FormatResults(func(authors []attachAuthor, _ orm.AnyQuery) []attachAuthor {
			for i := range authors {
				authors[i].Formatted = authors[i].Name + "!!"
			}
			return authors
		}, orm.FormatAppend), nil
	})
	return tables
}

// Ports: ORM/Association/BelongsToTest::testAttachTo
// A contained belongsTo is joined LEFT on its conditions and the key
// (target binding key = source foreign key), reading the target's
// columns under "<Name>__" aliases typed by the target's schema, so that
// the client of an inactive company is found with no company.
func TestBelongsToAttachTo(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		ts := seedAttach(t, kind, dsn)
		orm.AddBelongsTo(ts.clients, "Companies", ts.companies, orm.BelongsToConfig{
			ForeignKey: []string{"company_id"}, Conditions: map[string]any{"Companies.is_active": true},
		})
		q := ts.clients.Find().Contain("Companies").OrderByAsc("Clients.id")
		sql, err := q.SQL(ctx)
		if err != nil {
			t.Fatal(err)
		}
		sql = ormtest.Unquoted(sql)
		for _, want := range []string{
			"Companies.id AS Companies__id, Companies.company_name AS Companies__company_name",
			" FROM clients Clients LEFT JOIN companies Companies ON (Companies.is_active = :c0 AND Companies.id = Clients.company_id)",
		} {
			if !strings.Contains(sql, want) {
				t.Errorf("SQL lacks %q:\n%s", want, sql)
			}
		}
		got, err := q.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].Company == nil || got[0].Company.ID != 1 || got[0].Company.CompanyName != "CakePHP" || got[1].Company != nil {
			t.Fatalf("clients = %+v, want the first with company 1 and the second without", got)
		}
	})
}

// Ports: ORM/Association/BelongsToTest::testAttachToNoFields, ORM/Association/HasOneTest::testAttachToNoFields
// Joining an association to filter by it (CakePHP's attachTo with
// includeFields false, gocake's join calls) reads none of its columns.
func TestAttachToNoFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		ts := seedAttach(t, kind, dsn)
		orm.AddBelongsTo(ts.clients, "Companies", ts.companies, orm.BelongsToConfig{Conditions: map[string]any{"Companies.is_active": true}})
		orm.AddHasOne(ts.users, "Profiles", ts.profiles, orm.HasOneConfig{Property: "profile", Conditions: map[string]any{"Profiles.is_active": true}})
		for name, q := range map[string]interface {
			SQL(context.Context) (string, error)
		}{
			"Companies": ts.clients.Find().LeftJoinWith("Companies"),
			"Profiles":  ts.users.Find().LeftJoinWith("Profiles"),
		} {
			sql, err := q.SQL(ctx)
			if err != nil {
				t.Fatal(err)
			}
			sql = ormtest.Unquoted(sql)
			if !strings.Contains(sql, "LEFT JOIN") || strings.Contains(sql, name+"__") {
				t.Errorf("%s: SQL = %s, want it joined without its fields", name, sql)
			}
		}
	})
}

// Ports: ORM/Association/BelongsToTest::testAttachToBeforeFind, ORM/Association/BelongsToTest::testAttachToBeforeFindExtraOptions, ORM/Association/HasOneTest::testAttachToBeforeFind, ORM/Association/HasOneTest::testAttachToBeforeFindExtraOptions
// Joining an association runs the target table's Model.beforeFind on the
// query it is joined from, as not the primary query, and with the custom
// options a contain's builder gave it: a behavior's beforeFind (soft
// delete, tenancy) applies to joined targets too.
func TestAttachToBeforeFind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		ts := seedAttach(t, kind, dsn)
		orm.AddBelongsTo(ts.clients, "Companies", ts.companies, orm.BelongsToConfig{})
		orm.AddHasOne(ts.users, "Profiles", ts.profiles, orm.HasOneConfig{Property: "profile"})
		var companyOptions, profileOptions []map[string]any
		ts.companies.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[attachCompany], primary bool) error {
			if primary {
				t.Error("the joined companies query is primary")
			}
			companyOptions = append(companyOptions, q.Options())
			return nil
		})
		ts.profiles.OnBeforeFind(func(_ context.Context, _ *event.Event, q *orm.Query[ormtest.ProxyProfile], primary bool) error {
			if primary {
				t.Error("the joined profiles query is primary")
			}
			profileOptions = append(profileOptions, q.Options())
			return nil
		})
		more := func(q orm.AnyQuery) orm.AnyQuery {
			if c, ok := orm.QueryOf[attachCompany](q); ok {
				c.ApplyOptions(orm.FindOptions{Custom: map[string]any{"something": "more"}})
			}
			if p, ok := orm.QueryOf[ormtest.ProxyProfile](q); ok {
				p.ApplyOptions(orm.FindOptions{Custom: map[string]any{"something": "more"}})
			}
			return q
		}
		for _, q := range []interface {
			SQL(context.Context) (string, error)
		}{
			ts.clients.Find().Contain("Companies"),
			ts.clients.Find().ContainWith("Companies", more),
			ts.users.Find().Contain("Profiles"),
			ts.users.Find().ContainWith("Profiles", more),
		} {
			if _, err := q.SQL(ctx); err != nil {
				t.Fatal(err)
			}
		}
		for name, got := range map[string][]map[string]any{"companies": companyOptions, "profiles": profileOptions} {
			if len(got) != 2 || len(got[0]) != 0 || got[1]["something"] != "more" {
				t.Errorf("%s: beforeFind saw options %v, want none, then something=more", name, got)
			}
		}
	})
}

// Ports: ORM/Association/BelongsToTest::testDisableForeignKey, ORM/Association/HasOneTest::testDisableForeignKey
// An association with NoForeignKey is joined on its conditions alone:
// every source gets the target row they pick, whatever its key.
func TestAssociationNoForeignKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		ts := seedAttach(t, kind, dsn)
		orm.AddBelongsTo(ts.articles, "Authors", ts.authors, orm.BelongsToConfig{ForeignKey: []string{"author_id"}})
		article, err := ts.articles.Find().Contain("Authors").OrderByAsc("Articles.id").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if article.Author == nil || article.Author.Name != "mariano" {
			t.Fatalf("author by key = %+v, want mariano", article.Author)
		}
		articles := orm.NewTable[attachArticle](orm.TableConfig{Alias: "Articles", Connection: ts.name})
		orm.AddBelongsTo(articles, "Authors", ts.authors, orm.BelongsToConfig{NoForeignKey: true, Conditions: map[string]any{"Authors.name": "larry"}})
		article, err = articles.Find().Contain("Authors").OrderByAsc("Articles.id").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if article.Author == nil || article.Author.Name != "larry" {
			t.Fatalf("author by conditions = %+v, want larry", article.Author)
		}

		orm.AddHasOne(ts.users, "Profiles", ts.profiles, orm.HasOneConfig{Property: "profile", ForeignKey: []string{"user_id"}})
		user, err := ts.users.Find().Contain("Profiles").OrderByAsc("Users.id").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if user.Profile == nil || user.Profile.FirstName != "mariano" {
			t.Fatalf("profile by key = %+v, want mariano", user.Profile)
		}
		users := orm.NewTable[attachUser](orm.TableConfig{Alias: "Users", Connection: ts.name})
		orm.AddHasOne(users, "Profiles", ts.profiles, orm.HasOneConfig{Property: "profile", NoForeignKey: true, Conditions: map[string]any{"Profiles.first_name": "larry"}})
		user, err = users.Find().Contain("Profiles").OrderByAsc("Users.id").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if user.Profile == nil || user.Profile.FirstName != "larry" {
			t.Fatalf("profile by conditions = %+v, want larry", user.Profile)
		}

		// Without a key the targets cannot be matched by a query of
		// their own.
		_, err = users.Find().ContainWithOptions("Profiles", orm.ContainOptions{Strategy: orm.StrategySelect}).All(ctx)
		if !errors.Is(err, orm.ErrJoinedOnly) {
			t.Errorf("select strategy: err = %v, want ErrJoinedOnly", err)
		}
	})
}

// NoForeignKey with a foreign key, the select strategy or (hasOne)
// dependent is a set-up mistake.
func TestAssociationNoForeignKeyMistakes(t *testing.T) {
	articles := orm.NewTable[attachArticle](orm.TableConfig{Alias: "Articles"})
	authors := orm.NewTable[attachAuthor](orm.TableConfig{Alias: "Authors"})
	users := orm.NewTable[attachUser](orm.TableConfig{Alias: "Users"})
	profiles := orm.NewTable[ormtest.ProxyProfile](orm.TableConfig{Alias: "Profiles"})
	for name, add := range map[string]func(){
		"belongsTo key": func() {
			orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{NoForeignKey: true, ForeignKey: []string{"author_id"}})
		},
		"belongsTo select": func() {
			orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{NoForeignKey: true, Strategy: orm.StrategySelect})
		},
		"hasOne key": func() {
			orm.AddHasOne(users, "Profiles", profiles, orm.HasOneConfig{NoForeignKey: true, ForeignKey: []string{"user_id"}})
		},
		"hasOne dependent": func() {
			orm.AddHasOne(users, "Profiles", profiles, orm.HasOneConfig{NoForeignKey: true, Dependent: true})
		},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			add()
		}()
	}
}

// Ports: ORM/Association/BelongsToTest::testForeignKeyIgnoreDatabaseName, ORM/Association/BelongsToTest::testPropertyNoPlugin, ORM/Association/BelongsToTest::testCanBeJoined
// The defaults come from the target's alias, not its table name (which
// may name a schema) nor a plugin prefix of the association's name; a
// belongsTo is joined by default.
func TestBelongsToNameDefaults(t *testing.T) {
	companies := orm.NewTable[attachCompany](orm.TableConfig{Alias: "Companies", Table: "schema.companies"})
	clients := orm.NewTable[attachClient](orm.TableConfig{Alias: "Clients", Table: "schema.clients"})
	a := orm.AddBelongsTo(clients, "Companies", companies, orm.BelongsToConfig{})
	if !slices.Equal(a.ForeignKey(), []string{"company_id"}) {
		t.Errorf("foreign key %q, want company_id", a.ForeignKey())
	}
	if a.Strategy() != orm.StrategyJoin {
		t.Errorf("strategy %q, want join", a.Strategy())
	}
	others := orm.NewTable[attachClient](orm.TableConfig{Alias: "Clients"})
	if b := orm.AddBelongsTo(others, "Contacts.Companies", companies, orm.BelongsToConfig{}); b.Property() != "company" || b.Name() != "Companies" {
		t.Errorf("property %q, name %q; want company and Companies", b.Property(), b.Name())
	}
}

// Ports: ORM/Association/BelongsToTest::testAttachToNoFieldsSelected
// Selecting only the joined target's columns still fills the property,
// though the source's own key was not selected.
func TestBelongsToAttachToNoFieldsSelected(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ts := seedAttach(t, kind, dsn)
		orm.AddBelongsTo(ts.articles, "Authors", ts.authors, orm.BelongsToConfig{})
		got, err := ts.articles.Find().Select("Authors.name").Where(map[string]any{"Articles.id": 1}).Contain("Authors").FirstOrFail(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got.Author == nil || got.Author.Name != "mariano" {
			t.Fatalf("author = %+v, want mariano", got.Author)
		}
		if got.ID != 0 || got.Title != "" || got.AuthorID != nil {
			t.Errorf("article = %+v, want none of its own columns read", got)
		}
	})
}

// Ports: ORM/Association/BelongsToTest::testAttachToFormatResultsNoDirtyResults
// A joined association's finder may format its targets; the entity read
// from the database stays clean.
func TestBelongsToJoinedFormatterKeepsClean(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ts := seedAttach(t, kind, dsn)
		orm.AddBelongsTo(ts.articles, "Authors", ts.authors, orm.BelongsToConfig{Finder: "formatted"})
		got, err := ts.articles.Find().Where(map[string]any{"Articles.id": 1}).Contain("Authors").FirstOrFail(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got.Author == nil || got.Author.Formatted != "mariano!!" {
			t.Fatalf("author = %+v, want it formatted", got.Author)
		}
		if d := got.Dirty(); len(d) != 0 {
			t.Errorf("dirty fields %v, want none", d)
		}
	})
}

// Ports: ORM/Association/HasOneTest::testAttachTo
// An INNER joined hasOne with conditions keeps only the sources whose
// target meets them.
func TestHasOneAttachTo(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ts := seedAttach(t, kind, dsn)
		orm.AddHasOne(ts.users, "Profiles", ts.profiles, orm.HasOneConfig{
			Property: "profile", JoinType: database.JoinInner, Conditions: map[string]any{"Profiles.is_active": true},
		})
		got, err := ts.users.Find().Contain("Profiles").OrderByAsc("Users.id").All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Profile == nil || got[0].Profile.LastName != "masters" {
			t.Fatalf("users = %+v, want only larry with his profile", got)
		}
	})
}

// Ports: ORM/Association/HasOneTest::testCascadeDeleteCallbacks
// A dependent hasOne with CascadeCallbacks deletes the source's target
// through the target table, only when it meets the conditions.
func TestHasOneCascadeDeleteCallbacks(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		ts := seedAttach(t, kind, dsn)
		orm.AddHasOne(ts.users, "Profiles", ts.profiles, orm.HasOneConfig{
			Property: "profile", Dependent: true, CascadeCallbacks: true, Conditions: map[string]any{"Profiles.is_active": true},
		})
		var deleted []int
		ts.profiles.EventManager().On(orm.EventBeforeDelete, event.Func(func(_ context.Context, ev *event.Event) error {
			deleted = append(deleted, ev.Data("entity").(*ormtest.ProxyProfile).UserID)
			return nil
		}))
		for _, id := range []int{1, 3} {
			user, err := ts.users.Get(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := ts.users.Delete(ctx, user); err != nil || !ok {
				t.Fatalf("delete %d: %v %v", id, ok, err)
			}
		}
		if n := countRows(t, ts.profiles, map[string]any{"user_id": 1}); n != 1 {
			t.Errorf("%d profiles of user 1, want the inactive one left", n)
		}
		if n := countRows(t, ts.profiles, map[string]any{"user_id": 3}); n != 0 {
			t.Errorf("%d profiles of user 3, want it deleted", n)
		}
		if len(deleted) != 1 || deleted[0] != 3 {
			t.Errorf("callbacks ran for the profiles of users %v, want [3]", deleted)
		}
	})
}

// Ports: ORM/Association/HasOneTest::testCascadeDeleteCallbacksRuleFailure
// A target whose delete rule refuses stops the source's delete, and
// nothing is deleted.
func TestHasOneCascadeDeleteCallbacksRuleFailure(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		ts := seedAttach(t, kind, dsn)
		orm.AddHasOne(ts.users, "Profiles", ts.profiles, orm.HasOneConfig{Property: "profile", Dependent: true, CascadeCallbacks: true})
		ts.profiles.OnBuildRules(func(_ context.Context, _ *event.Event, rules *orm.RulesChecker[ormtest.ProxyProfile]) error {
			rules.AddDelete(orm.RuleInvoker[ormtest.ProxyProfile]{Name: "never", Rule: func(context.Context, *ormtest.ProxyProfile) (bool, error) { return false, nil }})
			return nil
		})
		user, err := ts.users.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := ts.users.Delete(ctx, user); err != nil || ok {
			t.Fatalf("delete = %v %v, want false", ok, err)
		}
		if n := countRows(t, ts.profiles, map[string]any{"Profiles.user_id": 1}); n != 1 {
			t.Errorf("%d profiles of user 1, want it kept", n)
		}
		if n := countRows(t, ts.users, map[string]any{"Users.id": 1}); n != 1 {
			t.Errorf("user 1 deleted")
		}
	})
}
