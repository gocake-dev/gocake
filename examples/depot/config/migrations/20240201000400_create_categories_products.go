package migrations

import (
	"context"

	migration "github.com/gocake-dev/gocake/migrations"
)

// CreateCategoriesProducts creates the junction table of products and
// their categories: one row per link, keyed by both ids.
type CreateCategoriesProducts struct{ migration.BaseMigration }

// Change creates the table.
func (m *CreateCategoriesProducts) Change(ctx context.Context) error {
	return m.Table("categories_products", migration.Options{"id": false, "primary_key": []string{"category_id", "product_id"}}).
		AddColumn("category_id", migration.TypeInteger, migration.Options{"null": false}).
		AddColumn("product_id", migration.TypeInteger, migration.Options{"null": false}).
		AddIndex([]string{"product_id"}, nil).
		Create(ctx)
}
