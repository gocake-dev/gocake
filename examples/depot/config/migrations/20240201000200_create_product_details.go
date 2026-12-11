package migrations

import (
	"context"

	migration "github.com/gocake-dev/gocake/migrations"
)

// CreateProductDetails creates the product_details table: a product has
// one detail, whose stock-keeping unit is unique.
type CreateProductDetails struct{ migration.BaseMigration }

// Change creates the table.
func (m *CreateProductDetails) Change(ctx context.Context) error {
	return m.Table("product_details", nil).
		AddColumn("product_id", migration.TypeInteger, migration.Options{"null": false}).
		AddColumn("sku", migration.TypeString, migration.Options{"limit": 64, "null": false}).
		AddColumn("weight", migration.TypeInteger, migration.Options{"null": true}).
		AddIndex([]string{"product_id"}, nil).
		AddIndex([]string{"sku"}, migration.Options{"unique": true}).
		Create(ctx)
}
