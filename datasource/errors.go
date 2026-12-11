package datasource

import (
	"fmt"
	"net/http"
	"strings"
)

// RecordNotFoundError is returned when a query that must find a record
// finds none, CakePHP's RecordNotFoundException (Query.FirstOrFail).
// It answers a request with 404: a URL that names a missing record is a
// page that does not exist.
type RecordNotFoundError struct {
	// Table is the database table that was searched.
	Table string
}

func (e *RecordNotFoundError) Error() string {
	return fmt.Sprintf("record not found in table `%s`", e.Table)
}

// StatusCode is 404 (cakehttp.StatusCoder).
func (e *RecordNotFoundError) StatusCode() int { return http.StatusNotFound }

// InvalidPrimaryKeyError is returned when a primary key value does not
// fit the table's primary key: nil, or a different number of values than
// the key has columns. It is CakePHP's InvalidPrimaryKeyException (from
// Table::get) and, like it, a programming error rather than a client's
// (500).
type InvalidPrimaryKeyError struct {
	// Table is the database table that was searched.
	Table string
	// Key holds the values given; empty for nil.
	Key []any
}

func (e *InvalidPrimaryKeyError) Error() string {
	parts := make([]string, 0, len(e.Key))
	for _, v := range e.Key {
		parts = append(parts, exportValue(v))
	}
	if len(parts) == 0 {
		parts = append(parts, "NULL")
	}
	return fmt.Sprintf("record not found in table `%s` with primary key `[%s]`", e.Table, strings.Join(parts, ", "))
}

// exportValue writes v as PHP's var_export does for the scalars a key
// holds: strings quoted, nil as NULL.
func exportValue(v any) string {
	switch v := v.(type) {
	case nil:
		return "NULL"
	case string:
		return "'" + strings.ReplaceAll(strings.ReplaceAll(v, `\`, `\\`), "'", `\'`) + "'"
	case bool:
		if v {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprint(v)
	}
}
