package datasource_test

import (
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

type stubArticle struct {
	ID    int
	Title string
}

type stubComment struct {
	ID      int
	Comment string
}

// registerTables registers builders on the application's table locator
// for the test and removes them, and what they built, afterwards.
func registerTables(t *testing.T) {
	t.Helper()
	tables := orm.Tables()
	tables.Register("Articles", func(*orm.TableLocator, orm.TableConfig) (datasource.Repository, error) {
		return orm.NewTable[stubArticle](orm.TableConfig{Alias: "Articles"}), nil
	})
	tables.Register("Comments", func(*orm.TableLocator, orm.TableConfig) (datasource.Repository, error) {
		return orm.NewTable[stubComment](orm.TableConfig{Alias: "Comments"}), nil
	})
	tables.Register("TestPlugin.Comments", func(*orm.TableLocator, orm.TableConfig) (datasource.Repository, error) {
		return orm.NewTable[stubComment](orm.TableConfig{Alias: "Comments", Table: "test_plugin_comments"}), nil
	})
	t.Cleanup(func() {
		for _, alias := range []string{"Articles", "Comments", "TestPlugin.Comments"} {
			tables.Register(alias, nil)
			tables.Remove(alias)
		}
	})
}

// Ports: Datasource/ModelAwareTraitTest::testSetModelClass
// The default model is set once, by the embedding type (a controller sets
// its own name); a later call does not replace it.
func TestModelAwareSetModelClass(t *testing.T) {
	var m datasource.ModelAware
	if name, ok := m.ModelClass(); ok || name != "" {
		t.Errorf("zero ModelClass = %q, %v", name, ok)
	}
	m.SetDefaultModelClass("StubArticles")
	m.SetDefaultModelClass("Other")
	if name, ok := m.ModelClass(); !ok || name != "StubArticles" {
		t.Errorf("ModelClass = %q, %v, want StubArticles", name, ok)
	}
}

// Ports: Datasource/ModelAwareTraitTest::testFetchModel
// FetchModel without a name fetches the default model; with one, that
// table. Each comes from the "Table" locator, built once and shared.
// PHP's third form, a fully qualified class name, has no Go counterpart
// (specs/locators.md).
func TestModelAwareFetchModel(t *testing.T) {
	registerTables(t)
	var m datasource.ModelAware
	m.SetDefaultModelClass("Articles")
	m.SetModelType("Table")

	got, err := m.FetchModel("", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.(*orm.Table[stubArticle]); !ok || got.Alias() != "Articles" {
		t.Errorf("FetchModel() = %T %q, want the Articles table", got, got.Alias())
	}
	again, _ := m.FetchModel("Articles", "")
	if again != got {
		t.Error("a second FetchModel built another table")
	}

	got, err = m.FetchModel("Comments", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.(*orm.Table[stubComment]); !ok || got.Alias() != "Comments" {
		t.Errorf("FetchModel(Comments) = %T %q", got, got.Alias())
	}
}

// Ports: Datasource/ModelAwareTraitTest::testFetchModelException
// An empty default model is a programming error reported as such, not a
// lookup of a table named "".
func TestModelAwareFetchModelEmpty(t *testing.T) {
	var m datasource.ModelAware
	m.SetDefaultModelClass("")
	m.SetModelType("Table")
	_, err := m.FetchModel("", "")
	if !errors.Is(err, datasource.ErrModelClassEmpty) || err.Error() != "Default modelClass is empty" {
		t.Errorf("error = %v, want ErrModelClassEmpty", err)
	}
}

// Ports: Datasource/ModelAwareTraitTest::testFetchModelMissingModelException, Datasource/ModelAwareTraitTest::testLoadModelMissingModelException
// A locator that cannot find the model reports it; FetchModel returns the
// locator's error unchanged.
func TestModelAwareFetchModelMissing(t *testing.T) {
	datasource.AddFactoryLocator("Test", stubFactory())
	t.Cleanup(func() { datasource.DropFactoryLocator("Test") })
	var m datasource.ModelAware
	_, err := m.FetchModel("Magic", "Test")
	if err == nil || err.Error() != `Model class "Magic" of type "Test" could not be found.` {
		t.Errorf("error = %v", err)
	}
}

// The table locator reports an alias without a builder (and no fallback)
// as a missing table class, the error fetchModel passes on from
// TableLocator, and a type without a locator is an unknown type.
func TestModelAwareFetchModelMissingTable(t *testing.T) {
	var m datasource.ModelAware
	_, err := m.FetchModel("Magic", "")
	var missing *orm.MissingTableClassError
	if !errors.As(err, &missing) || err.Error() != "Table class for alias `Magic` could not be found." {
		t.Errorf("error = %v", err)
	}
	_, err = m.FetchModel("Magic", "Nope")
	var unknown *datasource.UnknownRepositoryTypeError
	if !errors.As(err, &unknown) {
		t.Errorf("error = %v, want UnknownRepositoryTypeError", err)
	}
}

// Ports: Datasource/ModelAwareTraitTest::testFetchModelPlugin
// A plugin's table is asked for by its plugin name; the table itself is
// known by its short alias.
func TestModelAwareFetchModelPlugin(t *testing.T) {
	registerTables(t)
	var m datasource.ModelAware
	m.SetDefaultModelClass("Articles")
	got, err := m.FetchModel("TestPlugin.Comments", "")
	if err != nil {
		t.Fatal(err)
	}
	tbl, ok := got.(*orm.Table[stubComment])
	if !ok || tbl.Alias() != "Comments" || tbl.TableName() != "test_plugin_comments" {
		t.Errorf("FetchModel(TestPlugin.Comments) = %T %q", got, got.Alias())
	}
}

// Ports: Datasource/ModelAwareTraitTest::testModelFactory
// An object's own locator for a type comes before the registered one, for
// tables and for a type of its own.
func TestModelAwareModelFactory(t *testing.T) {
	var m datasource.ModelAware
	m.SetDefaultModelClass("Articles")

	loc := stubFactory()
	loc.Set("Magic", &stubRepository{alias: "Magic"})
	m.ModelFactory("Table", loc)
	got, err := m.FetchModel("Magic", "Table")
	if err != nil {
		t.Fatal(err)
	}
	if got.Alias() != "Magic" {
		t.Errorf("Alias = %q, want Magic", got.Alias())
	}

	loc2 := stubFactory()
	loc2.Set("Foo", &stubRepository{alias: "Foo"})
	m.ModelFactory("MyType", loc2)
	got, err = m.FetchModel("Foo", "MyType")
	if err != nil {
		t.Fatal(err)
	}
	if got.Alias() != "Foo" {
		t.Errorf("Alias = %q, want Foo", got.Alias())
	}
}

// Ports: Datasource/ModelAwareTraitTest::testGetSetModelType
// The type defaults to Table and can be changed.
func TestModelAwareModelType(t *testing.T) {
	var m datasource.ModelAware
	if m.ModelType() != "Table" {
		t.Errorf("default ModelType = %q", m.ModelType())
	}
	m.SetModelType("Test")
	if m.ModelType() != "Test" {
		t.Errorf("ModelType = %q, want Test", m.ModelType())
	}
}
