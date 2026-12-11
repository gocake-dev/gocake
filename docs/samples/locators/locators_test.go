package locators

import (
	"errors"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

func TestTablesAreBuiltOnceByName(t *testing.T) {
	tables := orm.NewTableLocator()
	RegisterTables(tables)

	first, err := tables.Get("Articles")
	if err != nil {
		t.Fatal(err)
	}
	articles := first.(*ArticlesTable)
	if articles.Tags.Alias() != "Tags" {
		t.Errorf("Tags alias = %q", articles.Tags.Alias())
	}
	again, _ := tables.Get("Articles")
	if again != first {
		t.Error("the table was built twice")
	}
	tags, _ := tables.Get("Tags")
	if tags != datasource.Repository(articles.Tags) {
		t.Error("Articles got a different Tags table from the one the locator holds")
	}

	_, err = tables.Get("Comments")
	var missing *orm.MissingTableClassError
	if !errors.As(err, &missing) {
		t.Errorf("Get(Comments) error = %v, want MissingTableClassError", err)
	}
}

func TestConfiguredAndFallbackTables(t *testing.T) {
	tables := orm.NewTableLocator()
	RegisterTables(tables)
	if err := ConfigureTables(tables); err != nil {
		t.Fatal(err)
	}
	got, err := NewDigest(tables).Sources("Comments", "Tags")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"blog_articles", "comments", "tags"}; !slices.Equal(got, want) {
		t.Errorf("Sources = %v, want %v", got, want)
	}
	if _, ok := tables.GenericInstances()["Comments"]; !ok || len(tables.GenericInstances()) != 1 {
		t.Errorf("GenericInstances = %v, want Comments only", tables.GenericInstances())
	}
	err = tables.SetConfig("Articles", orm.TableOptions{TableConfig: orm.TableConfig{Table: "posts"}})
	var built *orm.TableConstructedError
	if !errors.As(err, &built) {
		t.Errorf("SetConfig on a built table: error = %v", err)
	}
	if _, err := (&Digest{}).FetchTable(""); !errors.Is(err, orm.ErrNoTableAlias) {
		t.Errorf("FetchTable without a default table: error = %v", err)
	}
}

func TestReportFetchesItsModel(t *testing.T) {
	RegisterTables(orm.Tables())
	t.Cleanup(func() {
		for _, alias := range []string{"Articles", "Tags"} {
			orm.Tables().Register(alias, nil)
			orm.Tables().Remove(alias)
		}
	})

	var r Report
	r.SetDefaultModelClass("Articles")
	got, err := r.Subject()
	if err != nil {
		t.Fatal(err)
	}
	if got != "Articles" {
		t.Errorf("Subject = %q, want Articles", got)
	}
}
