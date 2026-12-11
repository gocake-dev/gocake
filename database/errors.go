package database

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"modernc.org/sqlite"
)

// SQLite's extended result codes for violated constraints
// (SQLITE_CONSTRAINT_FOREIGNKEY, SQLITE_CONSTRAINT_PRIMARYKEY,
// SQLITE_CONSTRAINT_TRIGGER, SQLITE_CONSTRAINT_UNIQUE). SQLite reports
// ON DELETE RESTRICT foreign-key failures with SQLITE_CONSTRAINT_TRIGGER (1811).
const (
	sqliteConstraintForeignKey = 787
	sqliteConstraintPrimaryKey = 1555
	sqliteConstraintTrigger    = 1811
	sqliteConstraintUnique     = 2067
)

// MySQL and MariaDB constraint error numbers.
const (
	mysqlDuplicateEntry   = 1062
	mysqlNoReferencedRow  = 1216
	mysqlRowIsReferenced  = 1217
	mysqlRowIsReferenced2 = 1451
	mysqlNoReferencedRow2 = 1452
)

// PostgreSQL SQLSTATE codes for constraint violations.
const (
	postgresForeignKeyViolation = "23503"
	postgresUniqueViolation     = "23505"
)

// IsUniqueViolation reports whether err, or an error it wraps, is a
// statement refused because it would have duplicated a value of a unique
// index or primary key, on any of the three drivers.
//
// It lets a caller tell a lost race for a unique value (two requests
// creating the same row at once) from any other failure, and retry the
// work in a new transaction that sees the other request's row. CakePHP
// has no such helper; its callers inspect the PDOException's SQLSTATE.
func IsUniqueViolation(err error) bool {
	if sqliteErr, ok := errors.AsType[*sqlite.Error](err); ok {
		code := sqliteErr.Code()
		return code == sqliteConstraintUnique || code == sqliteConstraintPrimaryKey
	}
	if mysqlErr, ok := errors.AsType[*mysql.MySQLError](err); ok {
		return mysqlErr.Number == mysqlDuplicateEntry
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Code == postgresUniqueViolation
	}
	return false
}

// IsForeignKeyViolation reports whether err, or an error it wraps, is a
// statement refused because it violated a foreign key constraint, on any
// of the three drivers.
func IsForeignKeyViolation(err error) bool {
	if sqliteErr, ok := errors.AsType[*sqlite.Error](err); ok {
		code := sqliteErr.Code()
		return code == sqliteConstraintForeignKey ||
			(code == sqliteConstraintTrigger && strings.Contains(sqliteErr.Error(), "FOREIGN KEY"))
	}
	if mysqlErr, ok := errors.AsType[*mysql.MySQLError](err); ok {
		switch mysqlErr.Number {
		case mysqlNoReferencedRow, mysqlRowIsReferenced, mysqlRowIsReferenced2, mysqlNoReferencedRow2:
			return true
		}
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Code == postgresForeignKeyViolation
	}
	return false
}

// InvalidTextError is returned by Execute and Query, before the statement
// is sent, when a bound string argument is not text every supported
// database can hold: it is not valid UTF-8, or it contains a NUL byte.
// PostgreSQL refuses both; MySQL refuses invalid UTF-8 in a column; SQLite
// takes both. Refusing them on every driver keeps an application's
// behaviour the same on all three, and such a value can only come from a
// client (a URL segment "%00" or "%ff"), so the request is answered with
// 400 instead of a database error's 500. Binary data is bound as []byte,
// which is not checked. CakePHP has no such check.
type InvalidTextError struct {
	// Arg is the position of the argument among the statement's
	// arguments, from 0.
	Arg int
	// Reason is "invalid UTF-8" or "NUL byte".
	Reason string
}

func (e *InvalidTextError) Error() string {
	return fmt.Sprintf("argument %d of the statement is not valid text: %s", e.Arg, e.Reason)
}

// StatusCode is 400 (cakehttp.StatusCoder).
func (e *InvalidTextError) StatusCode() int { return http.StatusBadRequest }

// checkText returns an InvalidTextError for the first argument whose text
// is not valid UTF-8 or contains a NUL byte. The text of an argument is
// what database/sql would send for it: a string, a value of a named
// string type, the string a non-nil pointer points to, or the string a
// driver.Valuer returns (a Valuer that fails is left to database/sql to
// report).
func checkText(args []any) error {
	for i, a := range args {
		s, ok := argText(a)
		if !ok {
			continue
		}
		if !utf8.ValidString(s) {
			return &InvalidTextError{Arg: i, Reason: "invalid UTF-8"}
		}
		if strings.IndexByte(s, 0) >= 0 {
			return &InvalidTextError{Arg: i, Reason: "NUL byte"}
		}
	}
	return nil
}

// argText returns the text database/sql binds for an argument, and false
// when the argument is not text.
func argText(a any) (string, bool) {
	for range 8 { // a Valuer may return another Valuer; stop a cycle
		switch v := a.(type) {
		case nil:
			return "", false
		case string:
			return v, true
		case driver.Valuer:
			if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && rv.IsNil() {
				return "", false
			}
			value, err := v.Value()
			if err != nil {
				return "", false
			}
			a = value
			continue
		}
		rv := reflect.ValueOf(a)
		switch rv.Kind() {
		case reflect.Pointer:
			if rv.IsNil() {
				return "", false
			}
			a = rv.Elem().Interface()
		case reflect.String:
			return rv.String(), true
		default:
			return "", false
		}
	}
	return "", false
}
