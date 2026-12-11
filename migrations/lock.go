package migrations

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/utility"
)

const (
	lockReleaseTimeout  = 5 * time.Second
	sqliteLockRetryWait = 20 * time.Millisecond
)

// migrationLockKey guards against re-entrant lock acquisition on the same
// connection and schema table within one call stack (for example,
// RollbackToDate calling Rollback or Connect called under Migrate).
type migrationLockKey struct {
	conn        *database.Connection
	schemaTable string
}

// withMigrationLock serializes concurrent migration runs targeting the same
// database and schema table using a database-native lock:
//   - MySQL / MariaDB: session-scoped GET_LOCK / RELEASE_LOCK
//   - PostgreSQL: session-scoped pg_advisory_lock / pg_advisory_unlock
//   - SQLite: a lock table (<schemaTable>_lock) with a single-row primary key
//
// Dry-run adapters and adapters without a live connection run fn unlocked.
// Locks are always released in defer using context.WithoutCancel(ctx).
func withMigrationLock(ctx context.Context, adapter Adapter, fn func(ctx context.Context) error) error {
	if adapter == nil || adapter.Connection() == nil || adapter.IsDryRunEnabled() {
		return fn(ctx)
	}
	conn := adapter.Connection()
	key := migrationLockKey{conn: conn, schemaTable: adapter.SchemaTableName()}
	if ctx.Value(key) != nil {
		return fn(ctx)
	}
	lockedCtx := context.WithValue(ctx, key, true)
	switch adapter.AdapterType() {
	case "mysql":
		return withMySQLMigrationLock(lockedCtx, conn, adapter.SchemaTableName(), fn)
	case "postgres":
		return withPostgresMigrationLock(lockedCtx, conn, adapter.SchemaTableName(), fn)
	case "sqlite":
		return withSQLiteMigrationLock(lockedCtx, conn, adapter.SchemaTableName(), fn)
	default:
		return fn(lockedCtx)
	}
}

func mysqlLockName(schema, schemaTable string) string {
	sum := sha256.Sum256([]byte("gocake_mig\x00" + schema + "\x00" + schemaTable))
	// MySQL GET_LOCK names are limited to 64 characters.
	return "gocake_mig_" + hex.EncodeToString(sum[:24])
}

func withMySQLMigrationLock(ctx context.Context, conn *database.Connection, schemaTable string, fn func(ctx context.Context) error) error {
	lockName := mysqlLockName(conn.Driver().Schema(), schemaTable)
	return conn.Session(ctx, func(ctx context.Context) error {
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			acquired, err := mysqlTryLock(ctx, conn, lockName)
			if err != nil {
				return err
			}
			if acquired {
				break
			}
		}
		defer func() {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lockReleaseTimeout)
			defer cancel()
			if stmt, err := conn.Query(releaseCtx, "SELECT RELEASE_LOCK(?)", lockName); err == nil {
				stmt.Next()
				_ = stmt.Close()
			}
		}()
		return fn(ctx)
	})
}

func mysqlTryLock(ctx context.Context, conn *database.Connection, lockName string) (bool, error) {
	stmt, err := conn.Query(ctx, "SELECT GET_LOCK(?, 1)", lockName)
	if err != nil {
		return false, fmt.Errorf("migrations: acquire MySQL lock %q: %w", lockName, err)
	}
	defer func() { _ = stmt.Close() }()
	if !stmt.Next() {
		if err := stmt.Err(); err != nil {
			return false, fmt.Errorf("migrations: acquire MySQL lock %q: %w", lockName, err)
		}
		return false, fmt.Errorf("migrations: GET_LOCK(%q) returned no rows", lockName)
	}
	var got sql.NullInt64
	if err := stmt.Scan(&got); err != nil {
		return false, fmt.Errorf("migrations: scan GET_LOCK(%q): %w", lockName, err)
	}
	if err := stmt.Err(); err != nil {
		return false, fmt.Errorf("migrations: acquire MySQL lock %q: %w", lockName, err)
	}
	if !got.Valid {
		return false, fmt.Errorf("migrations: GET_LOCK(%q) returned NULL", lockName)
	}
	return got.Int64 == 1, nil
}

func postgresLockKey(schema, schemaTable string) int64 {
	sum := sha256.Sum256([]byte("gocake_mig\x00" + schema + "\x00" + schemaTable))
	return int64(binary.BigEndian.Uint64(sum[:8]) & math.MaxInt64)
}

func withPostgresMigrationLock(ctx context.Context, conn *database.Connection, schemaTable string, fn func(ctx context.Context) error) error {
	lockKey := postgresLockKey(conn.Driver().Schema(), schemaTable)
	return conn.Session(ctx, func(ctx context.Context) error {
		stmt, err := conn.Query(ctx, "SELECT pg_advisory_lock(?)", lockKey)
		if err != nil {
			return fmt.Errorf("migrations: acquire PostgreSQL advisory lock: %w", err)
		}
		stmt.Next()
		scanErr := stmt.Err()
		_ = stmt.Close()
		if scanErr != nil {
			return fmt.Errorf("migrations: acquire PostgreSQL advisory lock: %w", scanErr)
		}
		defer func() {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lockReleaseTimeout)
			defer cancel()
			if rel, err := conn.Query(releaseCtx, "SELECT pg_advisory_unlock(?)", lockKey); err == nil {
				rel.Next()
				_ = rel.Close()
			}
		}()
		return fn(ctx)
	})
}

func withSQLiteMigrationLock(ctx context.Context, conn *database.Connection, schemaTable string, fn func(ctx context.Context) error) error {
	lockTable := schemaTable + "_lock"
	quotedTable := conn.Driver().QuoteIdentifier(lockTable)
	createSQL := fmt.Sprintf(
		`CREATE TABLE IF NOT EXISTS %s ("id" INTEGER PRIMARY KEY CHECK ("id" = 1), "locked_at" TEXT NOT NULL, "owner" TEXT NOT NULL)`,
		quotedTable,
	)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := conn.Execute(ctx, createSQL); err != nil {
			if isSQLiteBusy(err) {
				if err := waitLockRetry(ctx, sqliteLockRetryWait); err != nil {
					return err
				}
				continue
			}
			return fmt.Errorf("migrations: create SQLite lock table %s: %w", lockTable, err)
		}
		break
	}

	owner := utility.UUID()
	insertSQL := fmt.Sprintf(`INSERT INTO %s ("id", "locked_at", "owner") VALUES (1, ?, ?)`, quotedTable)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := conn.Execute(ctx, insertSQL, time.Now().UTC().Format(time.RFC3339Nano), owner)
		if err == nil {
			break
		}
		if isSQLiteLockContention(err) {
			if err := waitLockRetry(ctx, sqliteLockRetryWait); err != nil {
				return err
			}
			continue
		}
		return fmt.Errorf("migrations: acquire SQLite lock %s: %w", lockTable, err)
	}

	defer func() {
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lockReleaseTimeout)
		defer cancel()
		deleteSQL := fmt.Sprintf(`DELETE FROM %s WHERE "id" = 1 AND "owner" = ?`, quotedTable)
		for range 20 {
			_, err := conn.Execute(releaseCtx, deleteSQL, owner)
			if err == nil || !isSQLiteBusy(err) {
				return
			}
			time.Sleep(sqliteLockRetryWait)
		}
	}()

	return fn(ctx)
}

func sqliteBaseCode(err error) (int, bool) {
	codeStr, ok := database.DriverErrorCode(err)
	if !ok {
		return 0, false
	}
	code, convErr := strconv.Atoi(codeStr)
	if convErr != nil {
		return 0, false
	}
	return code & 0xff, true
}

func isSQLiteBusy(err error) bool {
	base, ok := sqliteBaseCode(err)
	return ok && (base == 5 || base == 6) // SQLITE_BUSY or SQLITE_LOCKED
}

func isSQLiteLockContention(err error) bool {
	base, ok := sqliteBaseCode(err)
	return ok && (base == 19 || base == 5 || base == 6) // SQLITE_CONSTRAINT, SQLITE_BUSY, SQLITE_LOCKED
}

func waitLockRetry(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
