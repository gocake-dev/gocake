package main

import (
	"context"

	"github.com/gocake-dev/gocake/migrations"
)

// CreateNotes creates the notes table with a first note in it.
type CreateNotes struct{ migrations.BaseMigration }

// Change creates the table; rolling back drops it.
func (m *CreateNotes) Change(ctx context.Context) error {
	return m.Table("notes", nil).
		AddColumn("body", migrations.TypeText, migrations.Options{"null": false}).
		Insert(migrations.Row{"body": "Hello from gocake"}).
		Create(ctx)
}

// Migrations lists the migrations of the application by version.
func Migrations() *migrations.Source {
	return migrations.NewSource().Add(20260101000000, &CreateNotes{})
}
