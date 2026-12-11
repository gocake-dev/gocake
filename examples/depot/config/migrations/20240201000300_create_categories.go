package migrations

import (
	"context"

	migration "github.com/gocake-dev/gocake/migrations"
)

// CreateCategories creates the categories table. Its columns "group" and
// "order" are reserved words in SQL, so every query must quote them.
type CreateCategories struct{ migration.BaseMigration }

// Change creates the table.
func (m *CreateCategories) Change(ctx context.Context) error {
	return m.Table("categories", nil).
		AddColumn("name", migration.TypeString, migration.Options{"limit": 255, "null": false}).
		AddColumn("group", migration.TypeString, migration.Options{"limit": 100, "null": true}).
		AddColumn("order", migration.TypeInteger, migration.Options{"null": false, "default": 0}).
		Create(ctx)
}
