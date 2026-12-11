package migrations

import (
	"context"

	migration "github.com/gocake-dev/gocake/migrations"
)

// CreateStockMovements creates the stock_movements table: a product has
// many movements, each adding (a delivery) or taking away (a sale) a
// quantity; the stock is their sum.
type CreateStockMovements struct{ migration.BaseMigration }

// Change creates the table.
func (m *CreateStockMovements) Change(ctx context.Context) error {
	return m.Table("stock_movements", nil).
		AddColumn("product_id", migration.TypeInteger, migration.Options{"null": false}).
		AddColumn("quantity", migration.TypeInteger, migration.Options{"null": false}).
		AddColumn("note", migration.TypeString, migration.Options{"limit": 255, "null": true}).
		AddColumn("created", migration.TypeDatetime, nil).
		AddIndex([]string{"product_id"}, nil).
		Create(ctx)
}
