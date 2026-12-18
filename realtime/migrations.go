package realtime

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/migrations"
)

const (
	// DefaultTable is the default database table name used by DBPollBroker
	// and EnsureSchema.
	DefaultTable = "gocake_realtime_events"

	// MigrationVersion is the timestamp version of CreateRealtimeEventsTable.
	// It is distinct from the versions of the other packages' migrations
	// (authentication.TokenMigrationVersion, jobs.CronLocksMigrationVersion),
	// so that one migrations.Source can hold them all.
	MigrationVersion int64 = 20260102000200
)

// CreateRealtimeEventsTable creates the gocake_realtime_events table and its
// indexes across SQLite, MySQL/MariaDB, and PostgreSQL.
type CreateRealtimeEventsTable struct {
	migrations.BaseMigration
}

// Change defines the reversible schema creation for gocake_realtime_events.
//
// The table is left alone when it exists already: the migration had another
// version once, under which a database may have applied it.
func (m *CreateRealtimeEventsTable) Change(ctx context.Context) error {
	if exists, err := m.HasTable(ctx, DefaultTable); m.IsMigratingUp() && (err != nil || exists) {
		return err
	}
	tbl := buildRealtimeEventsTable(m.Adapter(), DefaultTable, m.Table)
	return tbl.Create(ctx)
}

// Migrations returns the migrations required by the realtime package.
func Migrations() []migrations.Migration {
	return []migrations.Migration{&CreateRealtimeEventsTable{}}
}

// MigrationSource returns a new migrations.Source containing the realtime
// migrations.
func MigrationSource() *migrations.Source {
	return RegisterMigrations(migrations.NewSource())
}

// RegisterMigrations adds the realtime migrations to src and returns src.
func RegisterMigrations(src *migrations.Source) *migrations.Source {
	if src == nil {
		src = migrations.NewSource()
	}
	return src.Add(MigrationVersion, &CreateRealtimeEventsTable{})
}

// EnsureSchema creates the default gocake_realtime_events table and indexes on
// conn if they do not already exist.
func EnsureSchema(ctx context.Context, conn *database.Connection) error {
	return EnsureTable(ctx, conn, DefaultTable)
}

// EnsureTable creates the named realtime events table and indexes on conn if
// they do not already exist.
func EnsureTable(ctx context.Context, conn *database.Connection, table string) error {
	if conn == nil {
		return ErrNilConnection
	}
	if table == "" {
		table = DefaultTable
	}
	adapter, err := migrations.NewAdapter(conn, migrations.DefaultSchemaTable)
	if err != nil {
		return fmt.Errorf("realtime: create schema adapter: %w", err)
	}
	exists, err := adapter.HasTable(ctx, table)
	if err != nil {
		return fmt.Errorf("realtime: check table %q: %w", table, err)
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
		tbl := buildRealtimeEventsTable(adapter, table, func(name string, opts migrations.Options) *migrations.Table {
			return migrations.NewTable(name, opts, adapter)
		})
		return tbl.Create(ctx)
	})
	if err == nil {
		return nil
	}
	if existsNow, checkErr := adapter.HasTable(ctx, table); checkErr == nil && existsNow {
		return nil
	}
	return fmt.Errorf("realtime: create table %q: %w", table, err)
}

func buildRealtimeEventsTable(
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
		// SQLite auto-increment requires INTEGER PRIMARY KEY AUTOINCREMENT.
		t = newTable(tableName, nil)
	} else {
		t = newTable(tableName, migrations.Options{"id": false, "primary_key": "id"}).
			AddColumn("id", migrations.TypeBigInteger, migrations.Options{"identity": true, "null": false})
	}

	return t.AddColumn("topic", migrations.TypeString, migrations.Options{"limit": 255, "null": false}).
		AddColumn("event_id", migrations.TypeString, migrations.Options{"limit": 255, "null": true}).
		AddColumn("event_name", migrations.TypeString, migrations.Options{"limit": 255, "null": true}).
		AddColumn("payload", migrations.TypeText, migrations.Options{"null": true}).
		AddColumn("retry_ns", migrations.TypeBigInteger, migrations.Options{"null": false, "default": 0}).
		AddColumn("created", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": false, "default": "CURRENT_TIMESTAMP"}).
		AddIndex([]string{"topic", "id"}, migrations.Options{"name": "idx_" + tableName + "_topic_id"}).
		AddIndex([]string{"created"}, migrations.Options{"name": "idx_" + tableName + "_created"})
}

func isSQLite(conn *database.Connection) bool {
	return conn != nil && conn.Driver().Name() == "Sqlite"
}

func isSQLiteBusy(err error) bool {
	codeStr, ok := database.DriverErrorCode(err)
	if !ok {
		return false
	}
	code, convErr := strconv.Atoi(codeStr)
	if convErr != nil {
		return false
	}
	base := code & 0xff
	return base == 5 || base == 6 // SQLITE_BUSY or SQLITE_LOCKED
}

func retrySQLiteBusy(ctx context.Context, conn *database.Connection, fn func() error) error {
	if !isSQLite(conn) {
		return fn()
	}
	const maxTries = 25
	wait := 5 * time.Millisecond
	for attempt := 0; ; attempt++ {
		err := fn()
		if err == nil || attempt >= maxTries || !isSQLiteBusy(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		wait = min(wait*2, 50*time.Millisecond)
	}
}
