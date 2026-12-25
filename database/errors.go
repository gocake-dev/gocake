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
	_, _, _, ok := UniqueViolationTarget(err)
	return ok
}

// UniqueViolationTarget extracts the violated column names, constraint/index
// name, and primary-key flag from a driver unique-constraint error across
// SQLite, MySQL/MariaDB, and PostgreSQL. When err is not a unique violation,
// ok is false.
func UniqueViolationTarget(err error) (columns []string, constraint string, isPrimary bool, ok bool) {
	if sqliteErr, match := errors.AsType[*sqlite.Error](err); match {
		code := sqliteErr.Code()
		if code != sqliteConstraintUnique && code != sqliteConstraintPrimaryKey {
			return nil, "", false, false
		}
		isPrimary = code == sqliteConstraintPrimaryKey || strings.Contains(sqliteErr.Error(), "PRIMARY KEY constraint failed")
		msg := sqliteErr.Error()
		if _, after, found := strings.Cut(msg, "UNIQUE constraint failed: "); found {
			if idx := strings.LastIndex(after, " ("); idx >= 0 && strings.HasSuffix(after, ")") {
				after = after[:idx]
			}
			after = strings.TrimSpace(after)
			if rest, hasIdx := strings.CutPrefix(after, "index '"); hasIdx {
				if end := strings.IndexByte(rest, '\''); end >= 0 {
					constraint = rest[:end]
				}
			} else {
				for part := range strings.SplitSeq(after, ",") {
					part = strings.TrimSpace(part)
					if _, col, hasDot := strings.Cut(part, "."); hasDot {
						part = col
					}
					part = strings.Trim(part, "\"`[]")
					if part != "" {
						columns = append(columns, part)
					}
				}
			}
		}
		return columns, constraint, isPrimary, true
	}
	if mysqlErr, match := errors.AsType[*mysql.MySQLError](err); match {
		if mysqlErr.Number != mysqlDuplicateEntry {
			return nil, "", false, false
		}
		msg := mysqlErr.Message
		if idx := strings.LastIndex(msg, " for key "); idx >= 0 {
			key := strings.TrimSpace(msg[idx+len(" for key "):])
			key = strings.Trim(key, "'`\"")
			if dot := strings.LastIndexByte(key, '.'); dot >= 0 {
				key = key[dot+1:]
				key = strings.Trim(key, "'`\"")
			}
			constraint = key
			isPrimary = strings.EqualFold(constraint, "PRIMARY")
		}
		return nil, constraint, isPrimary, true
	}
	if pgErr, match := errors.AsType[*pgconn.PgError](err); match {
		if pgErr.Code != postgresUniqueViolation {
			return nil, "", false, false
		}
		constraint = pgErr.ConstraintName
		if _, after, found := strings.Cut(pgErr.Detail, "Key ("); found {
			if keyList, _, found := strings.Cut(after, ")=("); found {
				columns = parseUniqueKeyColumns(keyList)
			}
		}
		return columns, constraint, false, true
	}
	return nil, "", false, false
}

func parseUniqueKeyColumns(raw string) []string {
	var parts []string
	depth := 0
	start := 0
	for i := range len(raw) {
		switch raw[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, raw[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, raw[start:])
	var cols []string
	for _, p := range parts {
		col := extractColumnIdent(p)
		if col == "" {
			return nil
		}
		cols = append(cols, col)
	}
	return cols
}

func extractColumnIdent(expr string) string {
	s := strings.TrimSpace(expr)
	for {
		if hasBalancedOuterParens(s) {
			s = strings.TrimSpace(s[1 : len(s)-1])
			continue
		}
		if open := strings.IndexByte(s, '('); open > 0 && isIdentWord(s[:open]) && hasBalancedOuterParens(s[open:]) {
			s = strings.TrimSpace(s[open+1 : len(s)-1])
			continue
		}
		if idx := strings.Index(s, "::"); idx >= 0 {
			s = strings.TrimSpace(s[:idx])
			continue
		}
		break
	}
	s = strings.Trim(s, "\"`")
	if !isIdentWord(s) {
		return ""
	}
	return s
}

func hasBalancedOuterParens(s string) bool {
	if len(s) < 2 || s[0] != '(' || s[len(s)-1] != ')' {
		return false
	}
	depth := 0
	for i := range len(s) {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 && i < len(s)-1 {
				return false
			}
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}

func isIdentWord(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && (i == 0 || !isDigit) {
			return false
		}
	}
	return true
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
