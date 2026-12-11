package migrations

import (
	"context"

	migration "github.com/gocake-dev/gocake/migrations"
)

// CreateSuppliers creates the suppliers table.
type CreateSuppliers struct{ migration.BaseMigration }

// Change creates the table.
func (m *CreateSuppliers) Change(ctx context.Context) error {
	return m.Table("suppliers", nil).
		AddColumn("name", migration.TypeString, migration.Options{"limit": 255, "null": false}).
		AddColumn("email", migration.TypeString, migration.Options{"limit": 255, "null": true}).
		AddColumn("created", migration.TypeDatetime, nil).
		AddColumn("modified", migration.TypeDatetime, nil).
		Create(ctx)
}
