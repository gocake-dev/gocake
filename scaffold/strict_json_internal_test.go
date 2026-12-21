package scaffold

import (
	"database/sql"
	"reflect"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
)

// A JSON media type is application/json or a complete type/subtype with a
// "+json" structured suffix.
func TestIsJSONMediaType(t *testing.T) {
	for contentType, want := range map[string]bool{
		"application/json":                true,
		"application/json; charset=utf-8": true,
		"Application/JSON":                true,
		"application/vnd.api+json":        true,
		"application/problem+json; q=1":   true,
		"foo+json":                        false,
		"+json":                           false,
		"application/+json":               false,
		"/vnd.api+json":                   false,
		"application/vnd.api+json/x":      false,
		"application/jsonx":               false,
		"text/plain":                      false,
		"json":                            false,
		"":                                false,
	} {
		if got := isJSONMediaType(contentType); got != want {
			t.Errorf("isJSONMediaType(%q) = %v, want %v", contentType, got, want)
		}
	}
}

// TestScalarAcceptsTemporalAndSQLNull verifies that strict scalar validation
// rejects empty/malformed temporal objects and containers targeting
// database/sql.Null* scalar wrappers while preserving valid date parts objects.
func TestScalarAcceptsTemporalAndSQLNull(t *testing.T) {
	cases := []struct {
		name    string
		typ     reflect.Type
		colType string
		val     any
		want    bool
	}{
		{"time empty object", reflect.TypeFor[*time.Time](), schema.TypeDatetime, map[string]any{}, false},
		{"time unknown key object", reflect.TypeFor[*time.Time](), schema.TypeDatetime, map[string]any{"foo": "bar"}, false},
		{"time array", reflect.TypeFor[*time.Time](), schema.TypeDatetime, []any{"2026-01-01"}, false},
		{"time valid date parts", reflect.TypeFor[*time.Time](), schema.TypeDatetime, map[string]any{"year": 2026, "month": 5, "day": 1}, true},
		{"time invalid date parts", reflect.TypeFor[*time.Time](), schema.TypeDatetime, map[string]any{"year": "nope"}, false},
		{"sql.NullInt64 array", reflect.TypeFor[sql.NullInt64](), schema.TypeInteger, []any{1}, false},
		{"sql.NullInt64 object", reflect.TypeFor[sql.NullInt64](), schema.TypeInteger, map[string]any{}, false},
		{"sql.NullString object", reflect.TypeFor[sql.NullString](), schema.TypeString, map[string]any{"a": 1}, false},
		{"sql.NullTime empty object", reflect.TypeFor[sql.NullTime](), schema.TypeDatetime, map[string]any{}, false},
		{"sql.NullTime parts object", reflect.TypeFor[sql.NullTime](), schema.TypeDatetime, map[string]any{"year": 2026, "month": 5, "day": 1}, false},
		{"sql.Null[int] array", reflect.TypeFor[sql.Null[int]](), schema.TypeInteger, []any{1}, false},
		{"sql.Null[[]byte] array", reflect.TypeFor[sql.Null[[]byte]](), schema.TypeBinary, []any{1}, false},
		{"sql.Null[any] object", reflect.TypeFor[sql.Null[any]](), schema.TypeString, map[string]any{"k": "v"}, false},
		{"database.TimeOfDay object", reflect.TypeFor[database.TimeOfDay](), schema.TypeTime, map[string]any{"hour": 10}, false},
		{"database.TimeOfDay array", reflect.TypeFor[database.TimeOfDay](), schema.TypeTime, []any{"10:00"}, false},
		{"database.Date valid parts", reflect.TypeFor[database.Date](), schema.TypeDate, map[string]any{"year": 2026, "month": 5, "day": 1}, true},
		{"database.Date empty object", reflect.TypeFor[database.Date](), schema.TypeDate, map[string]any{}, false},
	}
	for _, tc := range cases {
		if got := scalarAccepts(tc.typ, tc.colType, tc.val); got != tc.want {
			t.Errorf("%s: scalarAccepts(%s, %q, %#v) = %v, want %v", tc.name, tc.typ, tc.colType, tc.val, got, tc.want)
		}
	}
}
