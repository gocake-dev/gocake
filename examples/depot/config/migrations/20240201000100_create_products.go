package migrations

import (
	"context"

	migration "github.com/gocake-dev/gocake/migrations"
)

// CreateProducts creates the products table; a product belongs to a
// supplier.
type CreateProducts struct{ migration.BaseMigration }

// Change creates the table.
func (m *CreateProducts) Change(ctx context.Context) error {
	return m.Table("products", nil).
		AddColumn("supplier_id", migration.TypeInteger, migration.Options{"null": false}).
		AddColumn("name", migration.TypeString, migration.Options{"limit": 255, "null": false}).
		AddColumn("price", migration.TypeDecimal, migration.Options{"precision": 10, "scale": 2, "null": false}).
		AddColumn("created", migration.TypeDatetime, nil).
		AddColumn("modified", migration.TypeDatetime, nil).
		AddIndex([]string{"supplier_id"}, nil).
		Create(ctx)
}
