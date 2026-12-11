package associationtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// tenantCompany is BelongsToTest's Companies with the composite key
// (id, tenant_id) of testAttachToMultiPrimaryKey.
type tenantCompany struct {
	orm.Entity
	ID          int
	TenantID    int
	CompanyName string
	IsActive    bool
}

// tenantClient belongs to a tenantCompany by (company_id,
// company_tenant_id).
type tenantClient struct {
	orm.Entity
	ID              int
	ClientName      string
	CompanyID       *int
	CompanyTenantID *int
	Company         *tenantCompany
}

// siteUser is HasOneTest's Users with the composite key (id, site_id).
type siteUser struct {
	orm.Entity
	ID       int
	SiteID   int
	Username string
	Profile  *siteProfile
}

// siteProfile refers to a siteUser by (user_id, user_site_id).
type siteProfile struct {
	orm.Entity
	ID         int
	UserID     int
	UserSiteID int
	FirstName  string
	IsActive   bool
}

// multiKeyTables are the tables of the multi-column key attach tests.
type multiKeyTables struct {
	companies *orm.Table[tenantCompany]
	clients   *orm.Table[tenantClient]
	users     *orm.Table[siteUser]
	profiles  *orm.Table[siteProfile]
}

// seedMultiKeys makes two companies sharing id 1 under tenants 1 and 2
// (and an inactive one), clients of each, two users sharing id 1 under
// sites 1 and 2, and a profile of each: a join on one key column alone
// would match both rows.
func seedMultiKeys(t *testing.T, kind, dsn string) multiKeyTables {
	t.Helper()
	name := ormtest.Connect(t, kind, dsn)
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	yes, no := ormtest.BoolSQL(kind, true), ormtest.BoolSQL(kind, false)
	for _, stmt := range []string{
		"CREATE TABLE companies (id INTEGER NOT NULL, tenant_id INTEGER NOT NULL, company_name VARCHAR(50), is_active BOOLEAN NOT NULL, PRIMARY KEY (id, tenant_id))",
		"INSERT INTO companies (id, tenant_id, company_name, is_active) VALUES (1, 1, 'CakePHP', " + yes + "), (1, 2, 'Other', " + yes + "), (2, 1, 'Gone', " + no + ")",
		"CREATE TABLE clients (id INTEGER NOT NULL PRIMARY KEY, client_name VARCHAR(50), company_id INTEGER NULL, company_tenant_id INTEGER NULL)",
		"INSERT INTO clients (id, client_name, company_id, company_tenant_id) VALUES (1, 'first', 1, 2), (2, 'second', 1, 1), (3, 'third', 2, 1), (4, 'fourth', NULL, 1)",
		"CREATE TABLE users (id INTEGER NOT NULL, site_id INTEGER NOT NULL, username VARCHAR(50), PRIMARY KEY (id, site_id))",
		"INSERT INTO users (id, site_id, username) VALUES (1, 1, 'mariano'), (1, 2, 'nate'), (2, 1, 'larry')",
		"CREATE TABLE profiles (id INTEGER NOT NULL PRIMARY KEY, user_id INTEGER NOT NULL, user_site_id INTEGER NOT NULL, first_name VARCHAR(50), is_active BOOLEAN NOT NULL)",
		"INSERT INTO profiles (id, user_id, user_site_id, first_name, is_active) VALUES (1, 1, 2, 'nate', " + yes + "), (2, 1, 1, 'mariano', " + yes + "), (3, 2, 1, 'larry', " + no + ")",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return multiKeyTables{
		companies: orm.NewTable[tenantCompany](orm.TableConfig{Alias: "Companies", Connection: name, PrimaryKey: []string{"id", "tenant_id"}}),
		clients:   orm.NewTable[tenantClient](orm.TableConfig{Alias: "Clients", Connection: name}),
		users:     orm.NewTable[siteUser](orm.TableConfig{Alias: "Users", Connection: name, PrimaryKey: []string{"id", "site_id"}}),
		profiles:  orm.NewTable[siteProfile](orm.TableConfig{Alias: "Profiles", Connection: name}),
	}
}

// Ports: ORM/Association/BelongsToTest::testAttachToMultiPrimaryKey, ORM/Association/HasOneTest::testAttachToMultiPrimaryKey
// A belongsTo or hasOne whose key has several columns is joined on each
// pair (with its conditions), CakePHP's orientation for each kind: the
// client of tenant 2's company 1 gets that company, not tenant 1's, and
// a user gets the profile of its own site.
func TestAttachToMultiPrimaryKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		ts := seedMultiKeys(t, kind, dsn)
		orm.AddBelongsTo(ts.clients, "Companies", ts.companies, orm.BelongsToConfig{
			ForeignKey: []string{"company_id", "company_tenant_id"},
			Conditions: map[string]any{"Companies.is_active": true},
		})
		orm.AddHasOne(ts.users, "Profiles", ts.profiles, orm.HasOneConfig{
			ForeignKey: []string{"user_id", "user_site_id"},
			Conditions: map[string]any{"Profiles.is_active": true},
		})
		clients := ts.clients.Find().Contain("Companies").OrderByAsc("Clients.id")
		users := ts.users.Find().Contain("Profiles").OrderByAsc("Users.id").OrderByAsc("Users.site_id")
		for q, want := range map[interface {
			SQL(context.Context) (string, error)
		}]string{
			clients: " FROM clients Clients LEFT JOIN companies Companies ON (Companies.is_active = :c0 AND Companies.id = Clients.company_id AND Companies.tenant_id = Clients.company_tenant_id)",
			users:   " FROM users Users LEFT JOIN profiles Profiles ON (Profiles.is_active = :c0 AND Users.id = Profiles.user_id AND Users.site_id = Profiles.user_site_id)",
		} {
			sql, err := q.SQL(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(ormtest.Unquoted(sql), want) {
				t.Errorf("SQL lacks %q:\n%s", want, ormtest.Unquoted(sql))
			}
		}
		gotClients, err := clients.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, c := range gotClients {
			if c.Company == nil {
				names = append(names, c.ClientName+":-")
			} else {
				names = append(names, fmt.Sprintf("%s:%s/%d", c.ClientName, c.Company.CompanyName, c.Company.TenantID))
			}
		}
		if got := strings.Join(names, " "); got != "first:Other/2 second:CakePHP/1 third:- fourth:-" {
			t.Errorf("clients = %s", got)
		}
		gotUsers, err := users.All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		names = nil
		for _, u := range gotUsers {
			if u.Profile == nil {
				names = append(names, u.Username+":-")
			} else {
				names = append(names, u.Username+":"+u.Profile.FirstName)
			}
		}
		if got := strings.Join(names, " "); got != "mariano:mariano nate:nate larry:-" {
			t.Errorf("users = %s", got)
		}
	})
}

// Ports: ORM/Association/BelongsToTest::testAttachToMultiPrimaryKeyMismatch, ORM/Association/HasOneTest::testAttachToMultiPrimaryKeyMismatch
// A foreign key with fewer columns than the key it refers to (here the
// defaults' one column against a composite primary key) cannot be
// joined: the association refuses it when it is added, with CakePHP's
// message, rather than joining on part of the key.
func TestAttachToMultiPrimaryKeyMismatch(t *testing.T) {
	companies := orm.NewTable[tenantCompany](orm.TableConfig{Alias: "Companies", PrimaryKey: []string{"id", "tenant_id"}})
	clients := orm.NewTable[tenantClient](orm.TableConfig{Alias: "Clients"})
	users := orm.NewTable[siteUser](orm.TableConfig{Alias: "Users", PrimaryKey: []string{"id", "site_id"}})
	profiles := orm.NewTable[siteProfile](orm.TableConfig{Alias: "Profiles"})
	for want, add := range map[string]func(){
		"orm: Cannot match provided foreignKey for `Companies`, got `(company_id)` but expected foreign key for `(id, tenant_id)`": func() {
			orm.AddBelongsTo(clients, "Companies", companies, orm.BelongsToConfig{ForeignKey: []string{"company_id"}})
		},
		"orm: Cannot match provided foreignKey for `Profiles`, got `(user_id)` but expected foreign key for `(id, site_id)`": func() {
			orm.AddHasOne(users, "Profiles", profiles, orm.HasOneConfig{Conditions: map[string]any{"Profiles.is_active": true}})
		},
	} {
		func() {
			defer func() {
				if r := recover(); r != want {
					t.Errorf("panic = %v, want %q", r, want)
				}
			}()
			add()
		}()
	}
}

// siteKeyAuthor is a site author with its articles, matched by (author_id,
// site_id).
type siteKeyAuthor struct {
	orm.Entity
	ID           int
	Name         string
	SiteID       int
	Articles     []ormtest.SiteArticle
	FirstArticle *ormtest.SiteArticle
}

// siteKeyArticle is a site article with its author.
type siteKeyArticle struct {
	orm.Entity
	ID       int
	AuthorID *int
	SiteID   int
	Title    *string
	Body     *string
	Author   *ormtest.SiteAuthor
}

// siteKeyTables are CompositeKeysTest's site tables with entities
// that hold their associations, those without, and the connection's name.
type siteKeyTables struct {
	authors     *orm.Table[siteKeyAuthor]
	articles    *orm.Table[siteKeyArticle]
	articleRows *orm.Table[ormtest.SiteArticle]
	authorRows  *orm.Table[ormtest.SiteAuthor]
	name        string
}

// seedSiteKeyTables seeds CompositeKeysTest's fixtures and returns a
// func making fresh tables of them (without associations), for one
// association set-up each.
func seedSiteKeyTables(t *testing.T, kind, dsn string) func() siteKeyTables {
	t.Helper()
	_, _, name := ormtest.SeedCompositeKeys(t, kind, dsn)
	return func() siteKeyTables {
		return siteKeyTables{
			authors:     orm.NewTable[siteKeyAuthor](orm.TableConfig{Alias: "SiteAuthors", Table: "site_authors", Connection: name, PrimaryKey: []string{"id", "site_id"}}),
			articles:    orm.NewTable[siteKeyArticle](orm.TableConfig{Alias: "SiteArticles", Table: "site_articles", Connection: name, PrimaryKey: []string{"id", "site_id"}}),
			articleRows: orm.NewTable[ormtest.SiteArticle](orm.TableConfig{Alias: "SiteArticles", Table: "site_articles", Connection: name, PrimaryKey: []string{"id", "site_id"}}),
			authorRows:  orm.NewTable[ormtest.SiteAuthor](orm.TableConfig{Alias: "SiteAuthors", Table: "site_authors", Connection: name, PrimaryKey: []string{"id", "site_id"}}),
			name:        name,
		}
	}
}

// titles lists the titles of articles.
func titles(articles []ormtest.SiteArticle) string {
	var out []string
	for _, a := range articles {
		out = append(out, fmt.Sprintf("%d:%s", a.ID, *a.Title))
	}
	return "[" + strings.Join(out, ",") + "]"
}

// Ports: ORM/Query/CompositeKeysTest::testHasManyEager, ORM/Association/HasManyTest::testEagerLoaderMultipleKeys
// A hasMany whose foreign key has two columns reads each author's
// articles matching both (author 1 of site 1 has article 1, not article
// 3 of site 2), with the select strategy (a tuple IN of the keys) and
// with the subquery strategy (a join on both columns), into entities and
// into rows; a contain's conditions narrow the articles read.
func TestHasManyEagerCompositeKeys(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := seedSiteKeyTables(t, kind, dsn)
		for _, strategy := range []orm.Strategy{orm.StrategySelect, orm.StrategySubquery} {
			ts := tables()
			authors := ts.authors
			a := orm.AddHasMany(authors, "SiteArticles", ts.articleRows, orm.HasManyConfig{
				Property: "articles", Strategy: strategy, Sort: map[string]any{"SiteArticles.id": "ASC"},
				ForeignKey: []string{"author_id", "site_id"},
			})
			if a.Strategy() != strategy {
				t.Errorf("%s: strategy %q", strategy, a.Strategy())
			}
			log := ormtest.LogQueries(t, ts.name)
			got, err := authors.Find().Contain("SiteArticles").OrderByAsc("SiteAuthors.id").All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var list []string
			for _, au := range got {
				list = append(list, fmt.Sprintf("%s%s", au.Name, titles(au.Articles)))
			}
			if s := strings.Join(list, " "); s != "mark[1:First Article] juan[] jose[2:Second Article] andy[]" {
				t.Errorf("%s: authors = %s", strategy, s)
			}
			queries := log("FROM site_articles")
			if len(queries) != 1 {
				t.Fatalf("%s: article queries = %q", strategy, queries)
			}
			if strategy == orm.StrategySubquery {
				want := "ON (SiteArticles.author_id = SiteAuthors.SiteAuthors__id AND SiteArticles.site_id = SiteAuthors.SiteAuthors__site_id)"
				if !strings.Contains(queries[0], want) {
					t.Errorf("subquery join lacks %q:\n%s", want, queries[0])
				}
			} else if want := "(SiteArticles.author_id, SiteArticles.site_id) IN"; kind != "sqlite" && !strings.Contains(queries[0], want) {
				t.Errorf("select filter lacks %q:\n%s", want, queries[0])
			}

			rows, err := authors.Find().ContainWithOptions("SiteArticles", orm.ContainOptions{
				Conditions: map[string]any{"SiteArticles.id": 2},
			}).OrderByAsc("SiteAuthors.id").AllRows(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var counts []string
			for _, r := range rows {
				linked, _ := r["articles"].([]map[string]any)
				counts = append(counts, fmt.Sprintf("%v:%d", r["name"], len(linked)))
			}
			if s := strings.Join(counts, " "); s != "mark:0 juan:0 jose:1 andy:0" {
				t.Errorf("%s: rows = %s", strategy, s)
			}
		}
	})
}

// Ports: ORM/Query/CompositeKeysTest::testHasOneEager
// A hasOne whose foreign key has two columns finds each author's article
// of the author's own site, joined or read by a query of its own.
func TestHasOneEagerCompositeKeys(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := seedSiteKeyTables(t, kind, dsn)
		for _, strategy := range []orm.Strategy{orm.StrategyJoin, orm.StrategySelect} {
			ts := tables()
			orm.AddHasOne(ts.authors, "SiteArticles", ts.articleRows, orm.HasOneConfig{
				Property: "first_article", Strategy: strategy, ForeignKey: []string{"author_id", "site_id"},
			})
			got, err := ts.authors.Find().Where(map[string]any{"SiteAuthors.id IN": []any{1, 3}}).
				Contain("SiteArticles").OrderByAsc("SiteAuthors.id").All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var list []string
			for _, au := range got {
				if au.FirstArticle == nil {
					list = append(list, au.Name+":-")
					continue
				}
				list = append(list, fmt.Sprintf("%s:%d/%d/%d", au.Name, au.FirstArticle.ID, *au.FirstArticle.AuthorID, au.FirstArticle.SiteID))
			}
			if s := strings.Join(list, " "); s != "mark:1/1/1 jose:2/3/2" {
				t.Errorf("%s: authors = %s", strategy, s)
			}
		}
	})
}

// Ports: ORM/Query/CompositeKeysTest::testBelongsToEager
// A belongsTo whose foreign key has two columns finds the author of the
// article's site, joined or read by a query of its own (into rows too).
func TestBelongsToEagerCompositeKeys(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := seedSiteKeyTables(t, kind, dsn)
		for _, strategy := range []orm.Strategy{orm.StrategyJoin, orm.StrategySelect} {
			ts := tables()
			orm.AddBelongsTo(ts.articles, "SiteAuthors", ts.authorRows, orm.BelongsToConfig{
				Property: "author", Strategy: strategy, ForeignKey: []string{"author_id", "site_id"},
			})
			q := ts.articles.Find().Where(map[string]any{"SiteArticles.id IN": []any{1, 2}}).
				Contain("SiteAuthors").OrderByAsc("SiteArticles.id").OrderByAsc("SiteArticles.site_id")
			got, err := q.All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var list []string
			for _, ar := range got {
				if ar.Author == nil {
					list = append(list, fmt.Sprintf("%d/%d:-", ar.ID, ar.SiteID))
					continue
				}
				list = append(list, fmt.Sprintf("%d/%d:%s/%d/%d", ar.ID, ar.SiteID, ar.Author.Name, ar.Author.ID, ar.Author.SiteID))
			}
			// Article 1 of site 2 (author 1) has no author 1 on site 2.
			if s := strings.Join(list, " "); s != "1/1:mark/1/1 2/2:jose/3/2" {
				t.Errorf("%s: articles = %s", strategy, s)
			}
			rows, err := q.AllRows(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 2 || fmt.Sprint(rows[1]["author"].(map[string]any)["name"]) != "jose" {
				t.Errorf("%s: rows = %v", strategy, rows)
			}
		}
	})
}

// Ports: ORM/Query/CompositeKeysTest::testDeleteDependent
// Deleting an author deletes the articles of a dependent hasMany whose
// foreign key holds both of its key's columns, and only those: author 3
// of site 2 takes article 2 (site 2), not article 4 (author 3 of site
// 1); with CascadeCallbacks, author 1 of site 1 takes article 1, not
// article 3 (author 1 of site 2).
func TestDeleteDependentCompositeKeys(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tables := seedSiteKeyTables(t, kind, dsn)
		for _, c := range []struct {
			callbacks bool
			key       []any
			left      string
		}{
			{false, []any{3, 2}, "[1:First Article,3:Third Article,4:Fourth Article]"},
			{true, []any{1, 1}, "[3:Third Article,4:Fourth Article]"},
		} {
			ts := tables()
			a := orm.AddHasMany(ts.authors, "SiteArticles", ts.articleRows, orm.HasManyConfig{
				Property: "articles", ForeignKey: []string{"author_id", "site_id"}, Dependent: true, CascadeCallbacks: c.callbacks,
			})
			author, err := ts.authors.Get(ctx, c.key)
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := ts.authors.Delete(ctx, author); err != nil || !ok {
				t.Fatalf("Delete = %v, %v", ok, err)
			}
			left, err := a.Find().Where(map[string]any{"author_id": author.ID, "site_id": author.SiteID}).First(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if left != nil {
				t.Errorf("callbacks %v: article %+v left", c.callbacks, left)
			}
			all, err := ts.articleRows.Find().OrderByAsc("SiteArticles.id").All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got := titles(all); got != c.left {
				t.Errorf("callbacks %v: articles = %s, want %s", c.callbacks, got, c.left)
			}
		}
	})
}

// Unlinking a hasMany's rows when both its foreign key and the target's
// primary key have two columns matches each target by all of them: jose
// (author 3 of site 2) unlinks article 2, and article 4 (author 3 of site
// 1) is untouched. site_id is NOT NULL, so the row is deleted rather than
// nulled (HasMany::_foreignKeyAcceptsNull needs every column nullable).
func TestHasManyUnlinkCompositeKeys(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		ts := seedSiteKeyTables(t, kind, dsn)()
		a := orm.AddHasMany(ts.authors, "SiteArticles", ts.articleRows, orm.HasManyConfig{
			Property: "articles", ForeignKey: []string{"author_id", "site_id"},
		})
		jose, err := ts.authors.Find().Where(map[string]any{"SiteAuthors.id": 3, "SiteAuthors.site_id": 2}).Contain("SiteArticles").First(ctx)
		if err != nil || jose == nil {
			t.Fatalf("jose = %v, %v", jose, err)
		}
		if got := titles(jose.Articles); got != "[2:Second Article]" {
			t.Fatalf("jose's articles = %s", got)
		}
		if ok, err := a.Unlink(ctx, jose, jose.Articles); err != nil || !ok {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		if len(jose.Articles) != 0 {
			t.Errorf("property still holds %s", titles(jose.Articles))
		}
		all, err := ts.articleRows.Find().OrderByAsc("SiteArticles.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := titles(all); got != "[1:First Article,3:Third Article,4:Fourth Article]" {
			t.Errorf("articles = %s", got)
		}
	})
}
