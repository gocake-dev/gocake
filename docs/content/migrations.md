---
title: "Migrations & Schema"
linkTitle: "Migrations"
group: "Database"
weight: 40
description: "Writing reversible database migrations, running seeds, diffing and snapshotting schemas, and inspecting tables via database/schema."
---

The packages `github.com/gocake-dev/gocake/migrations` and
`github.com/gocake-dev/gocake/database/schema` port CakePHP's Migrations
plugin and schema reflection layer across SQLite, MySQL/MariaDB, and PostgreSQL.

| CakePHP | gocake |
|---|---|
| `AbstractMigration::change()` | `migrations.BaseMigration` + `Change(ctx context.Context) error` |
| `$this->table('notes')->addColumn(...)->create()` | `m.Table("notes", nil).AddColumn(...).Create(ctx)` |
| `bin/cake migrations migrate` | `migrations.NewMigrateCommand(...)` |
| `bin/cake migrations rollback` | `migrations.NewRollbackCommand(...)` |
| `bin/cake migrations status` | `migrations.NewStatusCommand(...)` |
| `bin/cake migrations seed` | `migrations.NewSeedCommand(...)` |
| `Schema\Collection::describe(...)` | `schema.NewCollection(conn)` + `col.Describe(ctx, table)` |

## Writing a reversible migration and reflecting schema

Embed `migrations.BaseMigration` and implement `Change(ctx)` (for automatic
rollback via `RecordingAdapter`) or `Up(ctx)` / `Down(ctx)`. Inspect live
tables using `github.com/gocake-dev/gocake/database/schema`:

```go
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
```
