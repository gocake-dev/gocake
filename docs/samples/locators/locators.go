// Package locators is the sample of the Table Locator page: tables
// registered by name, built once on first use, and fetched by name from
// code that does not know their Go types.
package locators

import (
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// Tag is a row of the tags table.
type Tag struct {
	ID    int
	Title string
}

// Article is a row of the articles table.
type Article struct {
	ID    int
	Title string
}

// ArticlesTable is the articles table; it needs the tags table for its
// association.
type ArticlesTable struct {
	*orm.Table[Article]
	Tags *orm.Table[Tag]
}

// RegisterTables registers a builder for each table of the application.
// A builder runs the first time its table is asked for; the Articles
// builder asks the same locator for the Tags table it depends on.
func RegisterTables(tables *orm.TableLocator) {
	tables.Register("Tags", func(_ *orm.TableLocator, config orm.TableConfig) (datasource.Repository, error) {
		return orm.NewTable[Tag](config), nil
	})
	tables.Register("Articles", func(tables *orm.TableLocator, config orm.TableConfig) (datasource.Repository, error) {
		tags, err := tables.Get("Tags")
		if err != nil {
			return nil, err
		}
		return &ArticlesTable{
			Table: orm.NewTable[Article](config),
			Tags:  tags.(*orm.Table[Tag]),
		}, nil
	})
}

// Row is the entity of tables nobody registered a builder for: it knows
// only the key.
type Row struct {
	ID int
}

// ConfigureTables stores the options the Articles table is built with
// and lets the locator build any alias it has no builder for as a table
// of Rows, named after the alias.
func ConfigureTables(tables *orm.TableLocator) error {
	tables.SetFallback(func(_ *orm.TableLocator, config orm.TableConfig) (datasource.Repository, error) {
		return orm.NewTable[Row](config), nil
	})
	return tables.SetConfig("Articles", orm.TableOptions{
		TableConfig: orm.TableConfig{Table: "blog_articles", Connection: "blog"},
	})
}

// Digest fetches its tables by alias; its default table is Articles.
type Digest struct {
	orm.LocatorAware
}

// NewDigest returns a digest that fetches from tables.
func NewDigest(tables *orm.TableLocator) *Digest {
	d := &Digest{}
	d.SetTableLocator(tables)
	d.SetDefaultTable("Articles")
	return d
}

// Sources returns the database tables the digest reads: its default
// table's and the one of each alias given.
func (d *Digest) Sources(aliases ...string) ([]string, error) {
	var names []string
	for _, alias := range append([]string{""}, aliases...) {
		table, err := d.FetchTable(alias)
		if err != nil {
			return nil, err
		}
		names = append(names, table.(interface{ TableName() string }).TableName())
	}
	return names, nil
}

// Report fetches its model by name, as CakePHP's fetchModel does. Its
// zero value fetches tables from orm.Tables().
type Report struct {
	datasource.ModelAware
}

// Subject returns the alias of the table the report is about.
func (r *Report) Subject() (string, error) {
	repo, err := r.FetchModel("", "")
	if err != nil {
		return "", err
	}
	return repo.Alias(), nil
}
