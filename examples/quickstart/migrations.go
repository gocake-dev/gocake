package main

import (
	"context"

	"github.com/gocake-dev/gocake/migrations"
)

// CreateTasks creates the tasks table.
type CreateTasks struct{ migrations.BaseMigration }

// Change creates the table; rolling back drops it.
func (m *CreateTasks) Change(ctx context.Context) error {
	return m.Table("tasks", nil).
		AddColumn("title", migrations.TypeString, migrations.Options{"limit": 100, "null": false}).
		AddColumn("done", migrations.TypeBoolean, migrations.Options{"default": false, "null": false}).
		AddTimestamps("created", "modified").
		Create(ctx)
}

// Migrations lists the migrations of the application by version.
func Migrations() *migrations.Source {
	return migrations.NewSource().Add(20260201000000, &CreateTasks{})
}
