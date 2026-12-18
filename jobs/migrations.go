package jobs

import (
	"context"
	"fmt"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/migrations"
)

const (
	// MigrationVersion is the timestamp version of CreateJobsTable.
	MigrationVersion int64 = 20260101000000

	// CronLocksMigrationVersion is the timestamp version of CreateCronLocksTable.
	// It is distinct from the versions of the other packages' migrations
	// (authentication.TokenMigrationVersion, realtime.MigrationVersion), so
	// that one migrations.Source can hold them all.
	CronLocksMigrationVersion int64 = 20260102000100
)

// CreateJobsTable creates the gocake_jobs table and its indexes across SQLite,
// MySQL/MariaDB, and PostgreSQL.
type CreateJobsTable struct {
	migrations.BaseMigration
}

// Change defines the reversible schema creation for gocake_jobs.
func (m *CreateJobsTable) Change(ctx context.Context) error {
	tbl := buildJobsTable(m.Adapter(), DefaultTable, m.Table)
	return tbl.Create(ctx)
}

// CreateCronLocksTable creates the gocake_cron_locks table and its index
// across SQLite, MySQL/MariaDB, and PostgreSQL.
type CreateCronLocksTable struct {
	migrations.BaseMigration
}

// Change defines the reversible schema creation for gocake_cron_locks.
//
// The table is left alone when it exists already: the migration had another
// version once, under which a database may have applied it.
func (m *CreateCronLocksTable) Change(ctx context.Context) error {
	if exists, err := m.HasTable(ctx, DefaultCronLocksTable); m.IsMigratingUp() && (err != nil || exists) {
		return err
	}
	tbl := buildCronLocksTable(m.Adapter(), DefaultCronLocksTable, m.Table)
	return tbl.Create(ctx)
}

// Migrations returns the migrations required by the jobs package.
func Migrations() []migrations.Migration {
	return []migrations.Migration{
		&CreateJobsTable{},
		&CreateCronLocksTable{},
	}
}

// MigrationSource returns a new migrations.Source containing the jobs migrations.
func MigrationSource() *migrations.Source {
	return RegisterMigrations(migrations.NewSource())
}

// RegisterMigrations adds the jobs migrations to src and returns src.
func RegisterMigrations(src *migrations.Source) *migrations.Source {
	if src == nil {
		src = migrations.NewSource()
	}
	return src.
		Add(MigrationVersion, &CreateJobsTable{}).
		Add(CronLocksMigrationVersion, &CreateCronLocksTable{})
}

// EnsureSchema creates the default gocake_jobs and gocake_cron_locks tables
// and indexes on conn if they do not already exist.
func EnsureSchema(ctx context.Context, conn *database.Connection) error {
	if err := EnsureTable(ctx, conn, DefaultTable); err != nil {
		return err
	}
	return EnsureCronLocksTable(ctx, conn, DefaultCronLocksTable)
}

// EnsureTable creates the named jobs table and indexes on conn if they do not
// already exist.
func EnsureTable(ctx context.Context, conn *database.Connection, table string) error {
	return ensureNamedTable(ctx, conn, table, DefaultTable, buildJobsTable)
}

// EnsureCronLocksTable creates the named cron locks table and index on conn if
// they do not already exist.
func EnsureCronLocksTable(ctx context.Context, conn *database.Connection, table string) error {
	return ensureNamedTable(ctx, conn, table, DefaultCronLocksTable, buildCronLocksTable)
}

type tableBuilder func(
	adapter migrations.Adapter,
	tableName string,
	newTable func(name string, options migrations.Options) *migrations.Table,
) *migrations.Table

func ensureNamedTable(ctx context.Context, conn *database.Connection, table, defaultName string, build tableBuilder) error {
	if conn == nil {
		return ErrNilConnection
	}
	if table == "" {
		table = defaultName
	}
	adapter, err := migrations.NewAdapter(conn, migrations.DefaultSchemaTable)
	if err != nil {
		return fmt.Errorf("jobs: create schema adapter: %w", err)
	}
	exists, err := adapter.HasTable(ctx, table)
	if err != nil {
		return fmt.Errorf("jobs: check table %q: %w", table, err)
	}
	if exists {
		return nil
	}

	err = retrySQLiteBusy(ctx, conn, func() error {
		exists, checkErr := adapter.HasTable(ctx, table)
		if checkErr != nil {
			return checkErr
		}
		if exists {
			return nil
		}
		tbl := build(adapter, table, func(name string, opts migrations.Options) *migrations.Table {
			return migrations.NewTable(name, opts, adapter)
		})
		return tbl.Create(ctx)
	})
	if err == nil {
		return nil
	}
	// Handle concurrent creation race between processes/goroutines.
	if existsNow, checkErr := adapter.HasTable(ctx, table); checkErr == nil && existsNow {
		return nil
	}
	return fmt.Errorf("jobs: create table %q: %w", table, err)
}

func buildCronLocksTable(
	_ migrations.Adapter,
	tableName string,
	newTable func(name string, options migrations.Options) *migrations.Table,
) *migrations.Table {
	return newTable(tableName, migrations.Options{"id": false, "primary_key": "name"}).
		AddColumn("name", migrations.TypeString, migrations.Options{"limit": 255, "null": false}).
		AddColumn("next_run_at", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": false}).
		AddColumn("locked_until", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": true}).
		AddColumn("locked_by", migrations.TypeString, migrations.Options{"limit": 255, "null": true}).
		AddColumn("last_run_at", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": true}).
		AddColumn("created", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": false, "default": "CURRENT_TIMESTAMP"}).
		AddColumn("modified", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": false, "default": "CURRENT_TIMESTAMP"}).
		AddIndex([]string{"next_run_at"}, migrations.Options{"name": "idx_" + tableName + "_next_run_at"})
}

func buildJobsTable(
	adapter migrations.Adapter,
	tableName string,
	newTable func(name string, options migrations.Options) *migrations.Table,
) *migrations.Table {
	adapterType := ""
	if adapter != nil {
		adapterType = adapter.AdapterType()
	}

	var t *migrations.Table
	if adapterType == "sqlite" {
		// SQLite auto-increment requires INTEGER PRIMARY KEY AUTOINCREMENT (already 64-bit).
		t = newTable(tableName, nil)
	} else {
		t = newTable(tableName, migrations.Options{"id": false, "primary_key": "id"}).
			AddColumn("id", migrations.TypeBigInteger, migrations.Options{"identity": true, "null": false})
	}

	t.AddColumn("queue", migrations.TypeString, migrations.Options{"limit": 255, "null": false, "default": DefaultQueue}).
		AddColumn("kind", migrations.TypeString, migrations.Options{"limit": 255, "null": false}).
		AddColumn("payload", migrations.TypeText, migrations.Options{"null": true}).
		AddColumn("state", migrations.TypeString, migrations.Options{"limit": 32, "null": false, "default": StatePending}).
		AddColumn("priority", migrations.TypeInteger, migrations.Options{"null": false, "default": 0}).
		AddColumn("attempt", migrations.TypeInteger, migrations.Options{"null": false, "default": 0}).
		AddColumn("max_attempts", migrations.TypeInteger, migrations.Options{"null": false, "default": DefaultMaxAttempts}).
		AddColumn("run_at", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": false}).
		AddColumn("locked_at", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": true}).
		AddColumn("locked_by", migrations.TypeString, migrations.Options{"limit": 255, "null": true}).
		AddColumn("last_error", migrations.TypeText, migrations.Options{"null": true}).
		AddColumn("unique_key", migrations.TypeString, migrations.Options{"limit": 255, "null": true}).
		AddColumn("created", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": false, "default": "CURRENT_TIMESTAMP"}).
		AddColumn("modified", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": false, "default": "CURRENT_TIMESTAMP"}).
		AddIndex([]string{"queue"}, migrations.Options{"name": "idx_" + tableName + "_queue"}).
		AddIndex([]string{"state"}, migrations.Options{"name": "idx_" + tableName + "_state"}).
		AddIndex([]string{"run_at"}, migrations.Options{"name": "idx_" + tableName + "_run_at"}).
		AddIndex([]string{"queue", "state", "run_at"}, migrations.Options{"name": "idx_" + tableName + "_claim"}).
		AddIndex([]string{"state", "locked_at"}, migrations.Options{"name": "idx_" + tableName + "_stale"})

	if adapterType == "mysql" {
		t.AddIndex([]string{"unique_key"}, migrations.Options{"name": "idx_" + tableName + "_unique_key"})
	} else {
		t.AddIndex([]string{"unique_key"}, migrations.Options{
			"name":   "idx_" + tableName + "_unique_key",
			"unique": true,
			"where":  "unique_key IS NOT NULL AND state IN ('pending', 'running', 'retryable')",
		})
	}
	return t
}
