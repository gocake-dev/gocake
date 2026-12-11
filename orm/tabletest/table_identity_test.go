package tabletest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// identityUser is the users table of TableTest's identity cases.
type identityUser struct {
	ID       int
	Username string
}

// newTablePanic returns what NewTable panics with for config, nil when it
// does not panic.
func newTablePanic(config orm.TableConfig) (recovered any) {
	defer func() { recovered = recover() }()
	orm.NewTable[identityUser](config)
	return nil
}

// Ports: ORM/TableTest::testSetAlias
// The alias names the table in every query and error: an alias given is
// kept, a table given without one names the table, and an application's
// table type passes its alias in its constructor (Go has no class name
// for CakePHP's UsersTable or SpecialThingTable to derive it from; see
// specs/orm.md). setAlias is a TableConfig given again: a table is
// configured once, before it is shared between requests.
func TestTableAlias(t *testing.T) {
	for _, c := range []struct {
		config orm.TableConfig
		want   string
	}{
		{orm.TableConfig{Alias: "users"}, "users"},
		{orm.TableConfig{Table: "stuffs"}, "stuffs"},
		{orm.TableConfig{Alias: "Users", Table: "users"}, "Users"},
		{orm.TableConfig{Alias: "SpecialThing"}, "SpecialThing"},
		{orm.TableConfig{Alias: "AnotherOne", Table: "special_things"}, "AnotherOne"},
	} {
		if got := orm.NewTable[identityUser](c.config).Alias(); got != c.want {
			t.Errorf("%+v: Alias() = %q, want %q", c.config, got, c.want)
		}
	}
}

// Ports: ORM/TableTest::testTableMethod
// The database table defaults to the alias underscored, so LoveBoats
// reads love_boats; a table given is used as it is, a schema-qualified
// name included.
func TestTableName(t *testing.T) {
	for _, c := range []struct {
		config orm.TableConfig
		want   string
	}{
		{orm.TableConfig{Table: "users"}, "users"},
		{orm.TableConfig{Alias: "Users"}, "users"},
		{orm.TableConfig{Alias: "SpecialThings"}, "special_things"},
		{orm.TableConfig{Alias: "LoveBoats"}, "love_boats"},
		{orm.TableConfig{Alias: "LoveBoats", Table: "other"}, "other"},
		{orm.TableConfig{Alias: "LoveBoats", Table: "database.other"}, "database.other"},
	} {
		if got := orm.NewTable[identityUser](c.config).TableName(); got != c.want {
			t.Errorf("%+v: TableName() = %q, want %q", c.config, got, c.want)
		}
	}
}

// Ports: ORM/TableTest::testGetAliasException, ORM/TableTest::testGetTableException
// A table with neither an alias nor a table name cannot name itself in
// a query. CakePHP throws when the name is first asked for; gocake's
// names are fixed by NewTable, so NewTable panics there (a set-up
// mistake) with ErrNoTableName.
func TestNewTableWithoutNamePanics(t *testing.T) {
	got := newTablePanic(orm.TableConfig{})
	err, ok := got.(error)
	if !ok || !errors.Is(err, orm.ErrNoTableName) {
		t.Fatalf("NewTable(TableConfig{}) panicked with %v, want ErrNoTableName", got)
	}
	if want := "orm: you must specify either the Alias or the Table of a TableConfig"; err.Error() != want {
		t.Errorf("panic message %q, want %q", err, want)
	}
	if got := newTablePanic(orm.TableConfig{Table: "users"}); got != nil {
		t.Errorf("a table name alone panicked: %v", got)
	}
}

// Ports: ORM/TableTest::testSetConnection
// A table reads and writes through the connection configured under its
// connection name: Connection returns the very connection the
// datasource manager keeps under that name, on every call.
func TestTableConnection(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		want, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		table := orm.NewTable[identityUser](orm.TableConfig{Table: "users", Connection: name})
		for range 2 {
			got, err := table.Connection()
			if err != nil || got != want.(*database.Connection) {
				t.Fatalf("Connection() = %p, %v; want %p", got, err, want)
			}
		}
		if got := orm.NewTable[identityUser](orm.TableConfig{Table: "users"}).DebugInfo().DefaultConnection; got != "default" {
			t.Errorf("a table without a connection name uses %q, want default", got)
		}
	})
}

// Ports: ORM/TableTest::testDisplaySet
// Without title, name or label a table guesses its first required
// string column, here the string key id; a configured display field
// replaces the guess.
func TestTableDisplayFieldSet(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.Connect(t, kind, dsn)
		c, _ := datasource.Get(name)
		if _, err := c.(*database.Connection).Execute(ctx, "CREATE TABLE users (id VARCHAR(20) NOT NULL PRIMARY KEY, foo VARCHAR(20) NOT NULL)"); err != nil {
			t.Fatal(err)
		}
		guessed := orm.NewTable[identityUser](orm.TableConfig{Table: "users", Connection: name})
		if got, err := guessed.DisplayField(ctx); err != nil || !slices.Equal(got, []string{"id"}) {
			t.Errorf("guessed display field %q, %v; want [id]", got, err)
		}
		set := orm.NewTable[identityUser](orm.TableConfig{Table: "users", Connection: name, DisplayField: []string{"foo"}})
		if got, err := set.DisplayField(ctx); err != nil || !slices.Equal(got, []string{"foo"}) {
			t.Errorf("configured display field %q, %v; want [foo]", got, err)
		}
	})
}

// Ports: ORM/TableTest::testDisplayNameFallback
// Past title, name and label the guess takes the first string column
// that is required and is not a password, token or secret: a nullable
// title or an integer *_id column would show nothing useful, and a
// secret must never be listed. When nothing qualifies, the key names
// the row.
func TestGuessDisplayFieldFallsBackByType(t *testing.T) {
	str := func(name string) schema.Column { return schema.Column{Name: name, Type: schema.TypeString} }
	integer := func(name string) schema.Column { return schema.Column{Name: name, Type: schema.TypeInteger} }
	nullable := str("nullable_title")
	yes := true
	nullable.Null = &yes
	for _, c := range []struct {
		columns []schema.Column
		want    string
	}{
		{[]schema.Column{integer("id"), str("custom_title")}, "custom_title"},
		{[]schema.Column{integer("id"), str("name"), str("custom_title")}, "name"},
		{[]schema.Column{integer("id"), integer("title_id"), str("custom_name")}, "custom_name"},
		{[]schema.Column{integer("id"), nullable, str("custom_name")}, "custom_name"},
		{[]schema.Column{integer("id"), nullable, str("password"), str("user_secret"), str("api_token")}, "id"},
	} {
		if got := orm.GuessDisplayField(c.columns, []string{"id"}, nil); !slices.Equal(got, []string{c.want}) {
			t.Errorf("columns %v: guessed %q, want [%s]", c.columns, got, c.want)
		}
	}
}

// identityArticleTag is a row of a junction table keyed by both its
// foreign keys.
type identityArticleTag struct {
	ArticleID int
	TagID     int
}

// Ports: ORM/TableTest::testDisplayIdFallback
// A table with nothing to show falls back to its key: a string id is
// itself the display field, and a junction table keyed by two columns
// names a row by both, so that a list of its rows tells them apart.
func TestTableDisplayFieldFallsBackToKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.Connect(t, kind, dsn)
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		for _, q := range []string{
			"CREATE TABLE users (id VARCHAR(20) NOT NULL PRIMARY KEY, foo VARCHAR(20))",
			"CREATE TABLE articles_tags (article_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (article_id, tag_id))",
			"INSERT INTO articles_tags (article_id, tag_id) VALUES (1, 2)",
		} {
			if _, err := conn.Execute(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		users := orm.NewTable[identityUser](orm.TableConfig{Table: "users", Connection: name})
		if got, err := users.DisplayField(ctx); err != nil || !slices.Equal(got, []string{"id"}) {
			t.Errorf("users display field %q, %v; want [id]", got, err)
		}
		junction := orm.NewTable[identityArticleTag](orm.TableConfig{Alias: "ArticlesTags", Connection: name, PrimaryKey: []string{"article_id", "tag_id"}})
		got, err := junction.DisplayField(ctx)
		if err != nil || !slices.Equal(got, []string{"article_id", "tag_id"}) {
			t.Fatalf("junction display field %q, %v; want [article_id tag_id]", got, err)
		}
		// The list's value joins both columns, as its key does.
		list, err := junction.FindList(ctx)
		if err != nil || len(list) != 1 || fmt.Sprint(list[0].Value) != "1 2" {
			t.Errorf("FindList = %v, %v; want one entry valued \"1 2\"", list, err)
		}
	})
}

// identityArticle is an article with an author and tags, for DebugInfo.
type identityArticle struct {
	orm.Entity
	ID           int
	AuthorID     int
	Title        string
	Author       *ormtest.Author
	Tags         []ormtest.Tag
	ArticlesTags []identityArticleTag
}

// Ports: ORM/TableTest::testDebugInfo
// DebugInfo is what a developer sees when dumping a table: its names,
// entity type, associations in the order they were added, behaviors, and both the connection name it was given
// and the connection that name resolves to through an alias, the way a
// test suite points "default" at its test database.
func TestTableDebugInfo(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		alias := "identity_default_" + kind
		datasource.Alias(name, alias)
		t.Cleanup(func() { datasource.DropAlias(alias) })

		articles := orm.NewTable[identityArticle](orm.TableConfig{Alias: "articles", Connection: alias})
		authors := orm.NewTable[ormtest.Author](orm.TableConfig{Alias: "Authors", Connection: alias})
		tags := orm.NewTable[ormtest.Tag](orm.TableConfig{Alias: "Tags", Connection: alias})
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{})
		orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{})
		articlesTags := orm.NewTable[identityArticleTag](orm.TableConfig{Alias: "ArticlesTags", Connection: alias, PrimaryKey: []string{"article_id", "tag_id"}})
		orm.AddHasMany(articles, "ArticlesTags", articlesTags, orm.HasManyConfig{})
		articles.AddBehavior("Timestamp", &orm.TimestampBehavior{})
		want := orm.TableDebugInfo{
			RegistryAlias:     "articles",
			Table:             "articles",
			Alias:             "articles",
			EntityType:        "tabletest.identityArticle",
			Associations:      []string{"Authors", "Tags", "ArticlesTags"},
			Behaviors:         []string{"Timestamp"},
			DefaultConnection: alias,
			ConnectionName:    name,
		}
		if got := articles.DebugInfo(); fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", want) {
			t.Errorf("DebugInfo() =\n%#v\nwant\n%#v", got, want)
		}

		locator := orm.NewTableLocator()
		locator.Register("Foo.Articles", func(_ *orm.TableLocator, config orm.TableConfig) (datasource.Repository, error) {
			config.Alias, config.Connection = "Articles", alias
			return orm.NewTable[identityUser](config), nil
		})
		plugin, err := locator.Get("Foo.Articles")
		if err != nil {
			t.Fatal(err)
		}
		want = orm.TableDebugInfo{
			RegistryAlias:     "Foo.Articles",
			Table:             "articles",
			Alias:             "Articles",
			EntityType:        "tabletest.identityUser",
			Associations:      []string{},
			Behaviors:         []string{},
			DefaultConnection: alias,
			ConnectionName:    name,
		}
		if got := plugin.(*orm.Table[identityUser]).DebugInfo(); fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", want) {
			t.Errorf("plugin table DebugInfo() =\n%#v\nwant\n%#v", got, want)
		}
	})
}

// A table whose connection is not configured can still be described:
// DebugInfo leaves the resolved name empty instead of failing.
func TestTableDebugInfoWithoutConnection(t *testing.T) {
	info := orm.NewTable[identityUser](orm.TableConfig{Table: "users", Connection: "identity_missing"}).DebugInfo()
	if info.DefaultConnection != "identity_missing" || info.ConnectionName != "" {
		t.Errorf("DebugInfo() connections = %q, %q; want identity_missing and none", info.DefaultConnection, info.ConnectionName)
	}
}
