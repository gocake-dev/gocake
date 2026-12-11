package migrations

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// ErrForeignKeysEnforced is returned when a SQLite table must be copied to
// change its columns inside a transaction that enforces foreign keys:
// dropping the original would delete its rows first and fire the child
// tables' ON DELETE actions, and SQLite ignores PRAGMA foreign_keys inside
// a transaction. Run the change through the Manager or outside a
// transaction, where SqliteAdapter suspends enforcement itself.
var ErrForeignKeysEnforced = errors.New("SQLite cannot copy a table inside a transaction that enforces foreign keys")

// ErrNamedConstraint is returned when a SQLite primary or foreign key is
// asked for by its constraint name: SQLite keeps no names for them. The
// plugin throws InvalidArgumentException from hasPrimaryKey and
// BadMethodCallException when dropping a foreign key by name; here both
// are this one error, which wraps errors.ErrUnsupported.
var ErrNamedConstraint = fmt.Errorf("SQLite does not support named constraints: %w", errors.ErrUnsupported)

// fkSuspendedKey marks a context whose transaction runs on a connection
// on which the adapter switched foreign keys off: they are checked before
// commit instead.
type fkSuspendedKey struct{ a *SqliteAdapter }

// Transactional runs fn in a transaction of the adapter's connection. When
// the server connection enforces foreign keys, enforcement is switched
// off before BEGIN (the one place SQLite honours it), every key of the
// database is checked before commit, and enforcement is switched on again
// afterwards: SQLite's documented way to alter tables, so copying a parent
// table neither cascades into its children nor trips their keys.
// Enforcement is switched on again in a defer, so also when fn panics; a
// connection on which that fails is discarded rather than returned to the
// pool without enforcement.
func (a *SqliteAdapter) Transactional(ctx context.Context, fn func(ctx context.Context) error) error {
	if a.conn.InTransaction(ctx) {
		return a.conn.Transactional(ctx, fn)
	}
	return a.conn.Session(ctx, func(ctx context.Context) (err error) {
		enforced, err := a.foreignKeysEnforced(ctx)
		if err != nil {
			return err
		}
		if !enforced {
			return a.conn.Transactional(ctx, fn)
		}
		if err := a.conn.DisableForeignKeys(ctx); err != nil {
			return err
		}
		defer func() {
			// Even when ctx was cancelled or fn panicked: the server
			// connection goes back to the pool.
			if rerr := a.enforceForeignKeys(context.WithoutCancel(ctx)); rerr != nil {
				err = errors.Join(err, rerr)
			}
		}()
		return a.conn.Transactional(context.WithValue(ctx, fkSuspendedKey{a}, true), func(ctx context.Context) error {
			if err := fn(ctx); err != nil {
				return err
			}
			return a.checkAllForeignKeys(ctx)
		})
	})
}

// enforceForeignKeys switches enforcement on again on the server
// connection ctx pins, and discards that connection when it cannot.
func (a *SqliteAdapter) enforceForeignKeys(ctx context.Context) error {
	err := a.conn.EnableForeignKeys(ctx)
	if err == nil {
		return nil
	}
	err = fmt.Errorf("enforce foreign keys again: %w", err)
	if derr := a.conn.DiscardSession(ctx); derr != nil {
		return errors.Join(err, fmt.Errorf("discard the connection: %w", derr))
	}
	return err
}

// foreignKeysEnforced reads PRAGMA foreign_keys on the connection ctx
// runs on.
func (a *SqliteAdapter) foreignKeysEnforced(ctx context.Context) (bool, error) {
	rows, err := fetchAll(ctx, a.conn, "PRAGMA foreign_keys")
	if err != nil {
		return false, err
	}
	return len(rows) > 0 && rows[0]["foreign_keys"].String != "" && rows[0]["foreign_keys"].String != "0", nil
}

// checkAllForeignKeys fails when a row of the database lacks the row its
// foreign key references, as enforcement would have refused it.
func (a *SqliteAdapter) checkAllForeignKeys(ctx context.Context) error {
	rows, err := fetchAll(ctx, a.conn, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	if len(rows) > 0 {
		return fmt.Errorf("integrity constraint violation: FOREIGN KEY constraint on `%s` failed", rows[0]["table"].String)
	}
	return nil
}

// addForeignKeyInstructions copies the table with the key's definition
// appended to its CREATE statement (SQLite cannot add a constraint to an
// existing table). The plugin drops the table's indexes and makes them on
// the copy itself; here they are kept and made again like for any other
// copy, which leaves the same indexes. Its `PRAGMA foreign_keys = ON` is
// not ported: inside the alter's transaction SQLite ignores it.
func (a *SqliteAdapter) addForeignKeyInstructions(ctx context.Context, table string, fk *ForeignKey) (alterInstructions, error) {
	def, err := a.foreignKeySQL(fk)
	if err != nil {
		return alterInstructions{}, err
	}
	ins := a.beginAlterByCopyTable(table)
	ins.step(func(ctx context.Context, st *alterState) error {
		sql := strings.TrimRightFunc(st.createSQL, unicode.IsSpace)
		sql = strings.TrimSuffix(sql, ")") + "," + def + ")"
		_, err := a.conn.Execute(ctx, sql)
		return err
	})
	ins.step(func(ctx context.Context, st *alterState) error {
		return a.calculateNewTableColumns(ctx, st, table, "", "")
	})
	return a.endAlterByCopyTable(ctx, ins, table, "", "", true)
}

// dropForeignKeyByColumnsInstructions copies the table without the
// FOREIGN KEY clauses on exactly columns (in order, compared
// case-insensitively, however the CREATE statement quotes them). A table
// without such a key is an error wrapping ErrInvalidArgument. A key
// written inside a column's definition (`REFERENCES` without FOREIGN KEY)
// is found but not dropped, as in the plugin.
func (a *SqliteAdapter) dropForeignKeyByColumnsInstructions(ctx context.Context, table string, columns []string) (alterInstructions, error) {
	has, err := a.HasForeignKey(ctx, table, columns, "")
	if err != nil {
		return alterInstructions{}, err
	}
	if !has {
		return alterInstructions{}, fmt.Errorf("%w: No foreign key on column(s) `%s` exists", ErrInvalidArgument, strings.Join(columns, ", "))
	}
	quoted := make([]string, len(columns))
	for i, c := range columns {
		quoted[i] = possiblyQuotedIdentifier(c)
	}
	pattern := regexp.MustCompile(`(?is),[^,]+?\(\s*` + strings.Join(quoted, `\s*,\s*`) + `\s*\)\s*REFERENCES[^,]*\([^)]*\)[^,)]*`)
	ins := a.beginAlterByCopyTable(table)
	ins.step(func(ctx context.Context, st *alterState) error {
		_, err := a.conn.Execute(ctx, pattern.ReplaceAllLiteralString(st.createSQL, ""))
		return err
	})
	ins.step(func(ctx context.Context, st *alterState) error {
		return a.calculateNewTableColumns(ctx, st, table, "", "")
	})
	return a.endAlterByCopyTable(ctx, ins, table, "", "", true)
}

// possiblyQuotedIdentifier is the plugin's possiblyQuotedIdentifierRegex
// without spaces around the bare name: the identifier in brackets,
// backquotes, double or single quotes (a quote inside doubled), or bare
// when it has no quote.
func possiblyQuotedIdentifier(name string) string {
	q := regexp.QuoteMeta(name)
	alternatives := []string{
		`\[` + q + `\]`,
		"`" + strings.ReplaceAll(q, "`", "``") + "`",
		`"` + strings.ReplaceAll(q, `"`, `""`) + `"`,
		`'` + strings.ReplaceAll(q, `'`, `''`) + `'`,
	}
	if !strings.ContainsAny(name, "`\"'") {
		alternatives = append(alternatives, q)
	}
	return "(?:" + strings.Join(alternatives, "|") + ")"
}

// foreignKeySQL is the plugin's SQLite getForeignKeySqlDefinition.
func (a *SqliteAdapter) foreignKeySQL(fk *ForeignKey) (string, error) {
	ref, err := referencedTableName(fk)
	if err != nil {
		return "", err
	}
	def := ""
	if fk.Name() != "" {
		def = " CONSTRAINT " + a.QuoteColumnName(fk.Name())
	}
	def += " FOREIGN KEY (" + quoteAll(fk.Columns(), a.QuoteColumnName, ",") + ")" +
		" REFERENCES " + a.QuoteTableName(ref) + " (" + quoteAll(fk.ReferencedColumns(), a.QuoteColumnName, ",") + ")"
	if fk.OnDelete() != "" {
		def += " ON DELETE " + fk.OnDelete()
	}
	if fk.OnUpdate() != "" {
		def += " ON UPDATE " + fk.OnUpdate()
	}
	return def, nil
}
