package tabletest

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// locatorRow is the entity of the tables the locator tests build.
type locatorRow struct {
	orm.Entity
	ID int
}

// rowTable builds a table of locatorRows with the configuration the
// locator passes, as an application's builder does.
func rowTable(_ *orm.TableLocator, config orm.TableConfig) (datasource.Repository, error) {
	return orm.NewTable[locatorRow](config), nil
}

// usersTable is MyUsersTable: a table type of its own, with a table name
// it chooses unless the options name one.
type usersTable struct{ *orm.Table[locatorRow] }

func buildUsers(_ *orm.TableLocator, config orm.TableConfig) (datasource.Repository, error) {
	if config.Table == "" {
		config.Table = "users"
	}
	return &usersTable{orm.NewTable[locatorRow](config)}, nil
}

// pluginComments is TestPluginCommentsTable, a plugin's own table type.
type pluginComments struct{ *orm.Table[locatorRow] }

func buildPluginComments(_ *orm.TableLocator, config orm.TableConfig) (datasource.Repository, error) {
	return &pluginComments{orm.NewTable[locatorRow](config)}, nil
}

// pluginTwoComments is TestPluginTwo's CommentsTable.
type pluginTwoComments struct{ *orm.Table[locatorRow] }

func buildPluginTwoComments(_ *orm.TableLocator, config orm.TableConfig) (datasource.Repository, error) {
	return &pluginTwoComments{orm.NewTable[locatorRow](config)}, nil
}

// newLocator is the test application's locator: Articles and Authors of
// the app, the plugins' tables, and generic tables for the rest.
func newLocator() *orm.TableLocator {
	l := orm.NewTableLocator()
	l.Register("Articles", rowTable)
	l.Register("Authors", rowTable)
	l.Register("MyUsers", buildUsers)
	l.Register("TestPlugin.TestPluginComments", buildPluginComments)
	l.Register("TestPlugin.Comments", buildPluginComments)
	l.Register("TestPluginTwo.Comments", buildPluginTwoComments)
	l.SetFallback(rowTable)
	return l
}

func get(t *testing.T, l *orm.TableLocator, alias string, options orm.TableOptions) datasource.Repository {
	t.Helper()
	r, err := l.GetWith(alias, options)
	if err != nil {
		t.Fatalf("GetWith(%q): %v", alias, err)
	}
	return r
}

func tableName(r datasource.Repository) string {
	return r.(interface{ TableName() string }).TableName()
}

func withTable(name string) orm.TableOptions {
	return orm.TableOptions{TableConfig: orm.TableConfig{Table: name}}
}

// Ports: ORM/Locator/TableLocatorTest::testGetConfig, ORM/Locator/TableLocatorTest::testConfigPlugin
// Options stored for an alias (plugin aliases included) are what the
// table is later built with, so an application configures tables in one
// place before anything uses them.
func TestLocatorConfig(t *testing.T) {
	l := newLocator()
	if got := l.Config("Tests"); !reflect.DeepEqual(got, orm.TableOptions{}) {
		t.Errorf("Config(Tests) = %+v, want none", got)
	}
	data := orm.TableOptions{TableConfig: orm.TableConfig{Connection: "testing", Table: "tests"}}
	if err := l.SetConfig("Tests", data); err != nil {
		t.Fatal(err)
	}
	if err := l.SetConfig("TestPlugin.TestPluginComments", data); err != nil {
		t.Fatal(err)
	}
	want := map[string]orm.TableOptions{"Tests": data, "TestPlugin.TestPluginComments": data}
	if got := l.Configs(); !reflect.DeepEqual(got, want) {
		t.Errorf("Configs = %+v, want %+v", got, want)
	}
}

// Ports: ORM/Locator/TableLocatorTest::testConfigOnDefinedInstance, ORM/Locator/TableLocatorTest::testGetExistingWithConfigData, ORM/Locator/TableLocatorTest::testGetWithSameOption
// A table is built once; configuring it afterwards, or asking for it with
// other options, would be silently ignored, so both are errors. Asking
// with the same options returns it.
func TestLocatorConfigureBuilt(t *testing.T) {
	l := newLocator()
	get(t, l, "Users", orm.TableOptions{})
	err := l.SetConfig("Users", withTable("my_users"))
	var constructed *orm.TableConstructedError
	if !errors.As(err, &constructed) || err.Error() != "You cannot configure `Users`, it has already been constructed." {
		t.Errorf("SetConfig error = %v", err)
	}
	_, err = l.GetWith("Users", withTable("my_users"))
	var exists *datasource.RepositoryExistsError
	if !errors.As(err, &exists) || err.Error() != "You cannot configure `Users`, it already exists in the registry." {
		t.Errorf("GetWith error = %v", err)
	}

	same := orm.TableOptions{ClassName: "MyUsers"}
	first := get(t, l, "Members", same)
	if again := get(t, l, "Members", same); again != first {
		t.Error("the same options built the table again")
	}
}

// Ports: ORM/Locator/TableLocatorTest::testExists, ORM/Locator/TableLocatorTest::testExistsPlugin, ORM/Locator/TableLocatorTest::testCasing
// Exists reports built tables only, under the exact registry alias: the
// configuration alone does not build one, a plugin table is not kept
// under its short alias, and aliases are case-sensitive.
func TestLocatorExists(t *testing.T) {
	l := newLocator()
	if l.Exists("Articles") {
		t.Error("Exists before Get")
	}
	if err := l.SetConfig("Articles", withTable("articles")); err != nil {
		t.Fatal(err)
	}
	if l.Exists("Articles") {
		t.Error("SetConfig built the table")
	}
	upper := get(t, l, "Articles", withTable("articles"))
	if !l.Exists("Articles") || l.Exists("articles") {
		t.Error("Exists is not by exact alias")
	}
	lower := get(t, l, "articles", orm.TableOptions{})
	if !l.Exists("articles") || lower == upper {
		t.Error("articles and Articles are not two tables")
	}

	if err := l.SetConfig("TestPlugin.Comments", withTable("comments")); err != nil {
		t.Fatal(err)
	}
	if l.Exists("Comments") || l.Exists("TestPlugin.Comments") {
		t.Error("SetConfig built the plugin table")
	}
	get(t, l, "TestPlugin.Comments", withTable("comments"))
	if l.Exists("Comments") || !l.Exists("TestPlugin.Comments") {
		t.Error("a plugin table is not kept under plugin.alias only")
	}
}

// Ports: ORM/Locator/TableLocatorTest::testGet, ORM/Locator/TableLocatorTest::testGetWithGetConfig, ORM/Locator/TableLocatorTest::testGetWithConnectionName
// Options reach the table: its database table, its connection, and the
// registry alias it is kept under, while its own alias drops the plugin.
func TestLocatorGetOptions(t *testing.T) {
	l := newLocator()
	articles := get(t, l, "Articles", withTable("my_articles"))
	if tableName(articles) != "my_articles" {
		t.Errorf("table = %q", tableName(articles))
	}
	if again := get(t, l, "Articles", orm.TableOptions{}); again != articles {
		t.Error("a second Get built the table again")
	}
	comments := get(t, l, "TestPlugin.Comments", orm.TableOptions{}).(*pluginComments)
	if comments.Alias() != "Comments" || comments.RegistryAlias() != "TestPlugin.Comments" {
		t.Errorf("alias = %q, registry alias = %q", comments.Alias(), comments.RegistryAlias())
	}

	if err := l.SetConfig("Authors", withTable("my_authors")); err != nil {
		t.Fatal(err)
	}
	if got := tableName(get(t, l, "Authors", orm.TableOptions{})); got != "my_authors" {
		t.Errorf("configured table = %q", got)
	}

	name := ormtest.Connect(t, "sqlite", testdb.New(t, "sqlite"))
	datasource.Alias(name, "orm_locator_testing")
	t.Cleanup(func() { datasource.DropAlias("orm_locator_testing") })
	posts := get(t, l, "Posts", orm.TableOptions{TableConfig: orm.TableConfig{Connection: "orm_locator_testing"}})
	conn, err := posts.(*orm.Table[locatorRow]).Connection()
	if err != nil {
		t.Fatal(err)
	}
	if tableName(posts) != "posts" || conn.ConfigName() != name {
		t.Errorf("table %q on connection %q, want posts on %q", tableName(posts), conn.ConfigName(), name)
	}
}

// Ports: ORM/Locator/TableLocatorTest::testGetFallbacks, ORM/Locator/TableLocatorTest::testSetFallbackClassName, ORM/Locator/TableLocatorTest::testGenericInstances
// An alias with no builder is built by the fallback (CakePHP's generic
// Table), its table named after the class name unless the options name
// one; the locator lists the tables it built that way.
func TestLocatorFallback(t *testing.T) {
	l := newLocator()
	for _, c := range []struct {
		alias     string
		options   orm.TableOptions
		table     string
		wantAlias string
	}{
		{"Droids", orm.TableOptions{}, "droids", "Droids"},
		{"R2D2", orm.TableOptions{ClassName: "Droids"}, "droids", "R2D2"},
		{"C3P0", orm.TableOptions{ClassName: "Droids", TableConfig: orm.TableConfig{Table: "rebels"}}, "rebels", "C3P0"},
		{"Funky.Chipmunks", orm.TableOptions{}, "chipmunks", "Chipmunks"},
		{"Awesome", orm.TableOptions{ClassName: "Funky.Monkies"}, "monkies", "Awesome"},
	} {
		r := get(t, l, c.alias, c.options)
		if tableName(r) != c.table || r.Alias() != c.wantAlias {
			t.Errorf("%s: table %q alias %q, want %q %q", c.alias, tableName(r), r.Alias(), c.table, c.wantAlias)
		}
	}

	l = newLocator()
	foos := get(t, l, "Foos", orm.TableOptions{})
	bars := get(t, l, "Bars", orm.TableOptions{})
	get(t, l, "Articles", orm.TableOptions{})
	want := map[string]datasource.Repository{"Foos": foos, "Bars": bars}
	if got := l.GenericInstances(); !maps.Equal(got, want) {
		t.Errorf("GenericInstances = %v, want Foos and Bars", got)
	}
	l.Remove("Foos")
	if _, ok := l.GenericInstances()["Foos"]; ok {
		t.Error("a removed table is still a generic instance")
	}

	l.SetFallback(buildUsers)
	if _, ok := get(t, l, "FooBar", orm.TableOptions{}).(*usersTable); !ok {
		t.Error("SetFallback's builder did not build FooBar")
	}
}

// Ports: ORM/Locator/TableLocatorTest::testExceptionForAliasWhenFallbackTurnedOff
// With fallbacks off, or none set, an alias nobody registered is an
// error naming it, not a table of the wrong type.
func TestLocatorNoFallback(t *testing.T) {
	l := newLocator()
	l.AllowFallback(false)
	_, err := l.Get("Droids")
	var missing *orm.MissingTableClassError
	if !errors.As(err, &missing) || err.Error() != "Table class for alias `Droids` could not be found." {
		t.Errorf("error = %v", err)
	}
	_, err = l.GetWith("Robots", orm.TableOptions{ClassName: "Droids"})
	if err == nil || err.Error() != "Table class for alias `Droids` could not be found." {
		t.Errorf("error = %v, want the class name in it", err)
	}
	if l.Exists("Droids") || l.Exists("Robots") {
		t.Error("a failed build was stored")
	}
	if _, err := orm.NewTableLocator().Get("Droids"); !errors.As(err, &missing) {
		t.Errorf("without a fallback builder: error = %v", err)
	}
}

// Ports: ORM/Locator/TableLocatorTest::testGetWithConfigClassName, ORM/Locator/TableLocatorTest::testGetPluginWithClassNameOption, ORM/Locator/TableLocatorTest::testInstanceSetButNotOptions
// ClassName chooses the builder, from the configuration or the options;
// the table is kept under the alias asked for only. A table stored with
// Set is returned whatever the options, as nothing was built with them.
func TestLocatorClassName(t *testing.T) {
	l := newLocator()
	if err := l.SetConfig("MyUsersTableAlias", orm.TableOptions{ClassName: "MyUsers"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := get(t, l, "MyUsersTableAlias", orm.TableOptions{}).(*usersTable); !ok {
		t.Error("the configured ClassName was not used")
	}

	table := get(t, l, "Comments", orm.TableOptions{ClassName: "TestPlugin.TestPluginComments"})
	if _, ok := table.(*pluginComments); !ok {
		t.Errorf("Comments is a %T", table)
	}
	if l.Exists("TestPluginComments") || l.Exists("TestPlugin.TestPluginComments") || !l.Exists("Comments") {
		t.Error("the table is not kept under its alias only")
	}
	if again := get(t, l, "Comments", orm.TableOptions{}); again != table {
		t.Error("a second Get built the table again")
	}

	set := l.Set("Articles", orm.NewTable[locatorRow](orm.TableConfig{Alias: "Articles"}))
	if got := get(t, l, "Articles", orm.TableOptions{ClassName: "Articles"}); got != set {
		t.Error("GetWith replaced the table Set stored")
	}
}

// Ports: ORM/Locator/TableLocatorTest::testGetWithConventions, ORM/Locator/TableLocatorTest::testGetPlugin, ORM/Locator/TableLocatorTest::testGetMultiplePlugins
// Each alias is built by the builder registered for it, so two plugins
// and the application can each have a Comments table of their own type.
func TestLocatorBuilders(t *testing.T) {
	l := newLocator()
	if _, ok := get(t, l, "MyUsers", orm.TableOptions{}).(*usersTable); !ok {
		t.Error("MyUsers is not the registered type")
	}
	table := get(t, l, "TestPlugin.TestPluginComments", orm.TableOptions{})
	if _, ok := table.(*pluginComments); !ok {
		t.Errorf("plugin table is a %T", table)
	}
	if l.Exists("TestPluginComments") || !l.Exists("TestPlugin.TestPluginComments") {
		t.Error("the plugin table is not kept under its long form only")
	}
	if again := get(t, l, "TestPlugin.TestPluginComments", orm.TableOptions{}); again != table {
		t.Error("the long form built the table again")
	}

	for range 2 {
		app := get(t, l, "Comments", orm.TableOptions{})
		one := get(t, l, "TestPlugin.Comments", orm.TableOptions{})
		two := get(t, l, "TestPluginTwo.Comments", orm.TableOptions{})
		if _, ok := app.(*orm.Table[locatorRow]); !ok {
			t.Errorf("app Comments is a %T", app)
		}
		if _, ok := one.(*pluginComments); !ok {
			t.Errorf("TestPlugin.Comments is a %T", one)
		}
		if _, ok := two.(*pluginTwoComments); !ok {
			t.Errorf("TestPluginTwo.Comments is a %T", two)
		}
	}
}

// Ports: ORM/Locator/TableLocatorTest::testConfigAndBuild, ORM/Locator/TableLocatorTest::testConfigWithSingleValidator, ORM/Locator/TableLocatorTest::testConfigWithMultipleValidators
// Stored options build the table, whichever builder ClassName picks;
// Clear forgets them with the tables. Validators given as options are
// the table's own. (The schema option of testConfigAndBuild waits for
// Table's schema option, ORM-12.)
func TestLocatorConfigAndBuild(t *testing.T) {
	l := newLocator()
	l.Clear()
	if len(l.Configs()) != 0 {
		t.Fatal("Configs after Clear")
	}
	options := orm.TableOptions{TableConfig: orm.TableConfig{Connection: "test"}}
	if err := l.SetConfig("users", options); err != nil {
		t.Fatal(err)
	}
	if got := l.Config("users"); !reflect.DeepEqual(got, options) {
		t.Errorf("Config = %+v", got)
	}
	table := get(t, l, "users", withTable("users")).(*orm.Table[locatorRow])
	if table.TableName() != "users" || table.Alias() != "users" {
		t.Errorf("table %q alias %q", table.TableName(), table.Alias())
	}
	l.Clear()
	if len(l.Configs()) != 0 {
		t.Error("Clear kept the configuration")
	}
	if err := l.SetConfig("users", options); err != nil {
		t.Fatal(err)
	}
	mine := get(t, l, "users", orm.TableOptions{ClassName: "MyUsers"}).(*usersTable)
	if mine.TableName() != "users" || mine.Alias() != "users" {
		t.Errorf("MyUsers table %q alias %q", mine.TableName(), mine.Alias())
	}

	one, two, three := validation.NewValidator(), validation.NewValidator(), validation.NewValidator()
	if err := l.SetConfig("members", orm.TableOptions{TableConfig: orm.TableConfig{
		Validators: map[string]*validation.Validator{"default": one, "secondary": two, "tertiary": three},
	}}); err != nil {
		t.Fatal(err)
	}
	members := get(t, l, "members", orm.TableOptions{}).(*orm.Table[locatorRow])
	for name, want := range map[string]*validation.Validator{"default": one, "secondary": two, "tertiary": three} {
		if got, err := members.Validator(t.Context(), name); err != nil || got != want {
			t.Errorf("Validator(%s) = %p, %v; want %p", name, got, err, want)
		}
	}
}

// Ports: ORM/Locator/TableLocatorTest::testSet, ORM/Locator/TableLocatorTest::testSetPlugin, ORM/Locator/TableLocatorTest::testRemove, ORM/Locator/TableLocatorTest::testRemovePlugin
// Set stores a table as it is; Remove forgets one alias only, and the
// next Get builds a new table.
func TestLocatorSetRemove(t *testing.T) {
	l := newLocator()
	mock := orm.NewTable[locatorRow](orm.TableConfig{Alias: "Articles"})
	if l.Set("Articles", mock) != datasource.Repository(mock) || get(t, l, "Articles", orm.TableOptions{}) != datasource.Repository(mock) {
		t.Error("Get does not return the table Set stored")
	}
	plugin := &pluginComments{mock}
	if l.Set("TestPlugin.Comments", plugin) != datasource.Repository(plugin) || get(t, l, "TestPlugin.Comments", orm.TableOptions{}) != datasource.Repository(plugin) {
		t.Error("Get does not return the plugin table Set stored")
	}

	l = newLocator()
	first := get(t, l, "Comments", orm.TableOptions{})
	l.Remove("Comments")
	if l.Exists("Comments") {
		t.Error("Exists after Remove")
	}
	if second := get(t, l, "Comments", orm.TableOptions{}); second == first || !l.Exists("Comments") {
		t.Error("Get after Remove did not build a new table")
	}

	l = newLocator()
	app := get(t, l, "Comments", orm.TableOptions{})
	get(t, l, "TestPlugin.Comments", orm.TableOptions{})
	two := get(t, l, "TestPluginTwo.Comments", orm.TableOptions{})
	l.Remove("TestPlugin.Comments")
	if !l.Exists("Comments") || l.Exists("TestPlugin.Comments") || !l.Exists("TestPluginTwo.Comments") {
		t.Error("Remove(TestPlugin.Comments) removed another alias")
	}
	if get(t, l, "Comments", orm.TableOptions{}) != app || get(t, l, "TestPluginTwo.Comments", orm.TableOptions{}) != two {
		t.Error("the other tables were rebuilt")
	}
	l.Remove("Comments")
	if l.Exists("Comments") || l.Exists("TestPlugin.Comments") || !l.Exists("TestPluginTwo.Comments") {
		t.Error("Remove(Comments) removed another alias")
	}
	if get(t, l, "TestPluginTwo.Comments", orm.TableOptions{}) != two {
		t.Error("TestPluginTwo.Comments was rebuilt")
	}
}

// Ports: ORM/TableRegistryTest::testGetLocator, ORM/TableRegistryTest::testLocatorDefault, ORM/TableRegistryTest::testSetLocator
// The application's locator is the "Table" repository type, and
// replacing it replaces what model fetching by name finds.
func TestTableRegistry(t *testing.T) {
	original := orm.Tables()
	t.Cleanup(func() { orm.SetTables(original) })
	if f, err := datasource.FactoryLocator("Table"); err != nil || f != datasource.Locator(original) {
		t.Errorf("FactoryLocator(Table) = %v, %v; want orm.Tables()", f, err)
	}
	l := orm.NewTableLocator()
	orm.SetTables(l)
	if orm.Tables() != l {
		t.Error("Tables does not return the locator SetTables set")
	}
	if f, _ := datasource.FactoryLocator("Table"); f != datasource.Locator(l) {
		t.Error("SetTables did not register the locator as the Table type")
	}
}

// Ports: ORM/Locator/LocatorAwareTraitTest::testGetTableLocator, ORM/Locator/LocatorAwareTraitTest::testSetTableLocator, ORM/Locator/LocatorAwareTraitTest::testFetchTable, ORM/Locator/LocatorAwareTraitTest::testFetchTableException, ORM/Locator/LocatorAwareTraitTest::testFetchTableExceptionForEmptyString
// Code that embeds LocatorAware fetches tables by alias from the
// application's locator or its own, its default table when given none;
// with neither there is nothing to fetch, which is an error.
func TestLocatorAware(t *testing.T) {
	var subject orm.LocatorAware
	if subject.TableLocator() != orm.Tables() {
		t.Error("the default locator is not orm.Tables()")
	}
	l := newLocator()
	subject.SetTableLocator(l)
	if subject.TableLocator() != l {
		t.Error("SetTableLocator was ignored")
	}

	subject.SetDefaultTable("Articles")
	articles, err := subject.FetchTable("")
	if err != nil || articles.Alias() != "Articles" || !l.Exists("Articles") {
		t.Errorf("FetchTable() = %v, %v", articles, err)
	}
	comments, err := subject.FetchTable("Comments")
	if err != nil || comments.Alias() != "Comments" {
		t.Errorf("FetchTable(Comments) = %v, %v", comments, err)
	}
	users, err := subject.FetchTable("MyUsers")
	if _, ok := users.(*usersTable); !ok || err != nil {
		t.Errorf("FetchTable(MyUsers) = %T, %v", users, err)
	}

	// PHP tells a null default table from an empty one; both are "" here.
	var empty orm.LocatorAware
	empty.SetTableLocator(l)
	empty.SetDefaultTable("")
	if _, err := empty.FetchTable(""); !errors.Is(err, orm.ErrNoTableAlias) {
		t.Errorf("FetchTable without a default: error = %v", err)
	}
}

// Ports: ORM/Locator/TableContainerTest::testTableContainer, ORM/Locator/TableContainerTest::testTableContainerMissingTable
// A container that delegates to a TableContainer resolves table class
// ids to the locator's tables, the same one each time, and reports
// other ids as not found.
func TestTableContainer(t *testing.T) {
	ctx := context.Background()
	source := &orm.TableContainer{}
	source.SetTableLocator(newLocator())
	c := core.NewContainer(nil)
	c.Delegate(source)
	table, err := c.Get(ctx, "ArticlesTable")
	if err != nil {
		t.Fatal(err)
	}
	if table.(datasource.Repository).Alias() != "Articles" {
		t.Errorf("ArticlesTable is %v", table)
	}
	if again, _ := c.Get(ctx, "ArticlesTable"); again != table {
		t.Error("the container built the table twice")
	}
	for _, id := range []string{"FakeTable", "Articles", "Table"} {
		if c.Has(id) {
			t.Errorf("Has(%q) = true", id)
		}
		if _, err := c.Get(ctx, id); !errors.Is(err, core.ErrServiceNotFound) {
			t.Errorf("Get(%q) error = %v, want not found", id, err)
		}
	}
	if !source.Has("TestPlugin.CommentsTable") {
		t.Error("Has(TestPlugin.CommentsTable) = false")
	}
}
