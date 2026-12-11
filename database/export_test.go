package database

import (
	"context"
	"database/sql"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
)

// SetSqliteVersion makes d write SQL for SQLite version v, as CakePHP's
// driver tests mock version().
func SetSqliteVersion(d *Sqlite, v string) { d.version = v }

// CompileSelect is the query compiler for a select, without quoting or
// translation, as QueryCompilerTest calls QueryCompiler::compile.
func CompileSelect(q *SelectQuery, b *ValueBinder) (string, error) { return compileSelect(q, b) }

// UpdateJoinConditions returns the conditions of q's i-th join, which SQL
// refuses to write (an UPDATE has no joins in CakePHP's compiler).
func UpdateJoinConditions(q *UpdateQuery, i int) *QueryExpression { return q.joins[i].conditions }

// WasNestedTransactionRolledBack reports whether the transaction ctx
// carries for c is rollback-only because a nested Transactional failed,
// as ConnectionTest reads the protected wasNestedTransactionRolledback.
// Outside a transaction it is false.
func (c *Connection) WasNestedTransactionRolledBack(ctx context.Context) bool {
	st := c.txFrom(ctx)
	return st != nil && st.nestedRollback.Load()
}

// MysqlConfig is the go-sql-driver configuration d connects with, as
// MysqlTest reads the DSN and flags given to createPdo.
func MysqlConfig(d *Mysql) (*mysql.Config, error) { return d.mysqlConfig() }

// PostgresConnConfig is the pgx configuration d connects with, as
// PostgresTest reads the DSN given to createPdo.
func PostgresConnConfig(d *Postgres) (*pgx.ConnConfig, error) { return d.connConfig() }

// PoolStats opens (if needed) and returns database/sql pool statistics for role.
func PoolStats(c *Connection, role Role) (sql.DBStats, error) {
	db, err := c.rolePool(role)
	if err != nil {
		return sql.DBStats{}, err
	}
	return db.Stats(), nil
}

// MysqlConnectStatements and PostgresConnectStatements are the statements
// run on each new connection, as the driver tests expect exec calls.
func MysqlConnectStatements(d *Mysql) []string       { return d.connectStatements() }
func PostgresConnectStatements(d *Postgres) []string { return d.connectStatements() }

// Resendable reports whether Execute and Query send query again after it
// may have run once.
func Resendable(query string) bool { return resendable(query) }

// RetryStatement runs a statement through the retry Execute, Query and
// Transactional's BEGIN use, with the errors of getting a connection
// (prepareErrs) and of sending (sendErrs) injected in turn; nil once a
// list runs out. It returns how often the statement was sent.
func RetryStatement(ctx context.Context, c *Connection, resend bool, prepareErrs, sendErrs []error) (int, error) {
	sends := 0
	prepare := func() (int, error) {
		if len(prepareErrs) == 0 {
			return 0, nil
		}
		err := prepareErrs[0]
		prepareErrs = prepareErrs[1:]
		return 0, err
	}
	send := func(int) (int, error) {
		sends++
		if len(sendErrs) == 0 {
			return 0, nil
		}
		err := sendErrs[0]
		sendErrs = sendErrs[1:]
		return 0, err
	}
	_, err := retrying(ctx, c, resend, prepare, send)
	return sends, err
}
