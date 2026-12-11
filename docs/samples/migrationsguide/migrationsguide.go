// Package migrationsguide holds tested samples for migrations and database/schema.
package migrationsguide

import (
	"context"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/migrations"
)

// CreateNotes creates a notes table using a reversible Change migration.
type CreateNotes struct {
	migrations.BaseMigration
}

// Change defines the notes table columns and index.
func (m *CreateNotes) Change(ctx context.Context) error {
	return m.Table("notes", nil).
		AddColumn("title", migrations.TypeString, migrations.Options{"limit": 120, "null": false}).
		AddColumn("body", migrations.TypeText, migrations.Options{"null": true}).
		AddIndex([]string{"title"}, migrations.Options{"unique": true}).
		Create(ctx)
}

// DescribeNotes inspects the notes table via database/schema.
func DescribeNotes(ctx context.Context, conn *database.Connection) (*schema.TableSchema, error) {
	col, err := schema.NewCollection(conn)
	if err != nil {
		return nil, err
	}
	return col.Describe(ctx, "notes")
}
