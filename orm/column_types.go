package orm

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
)

// columnTypes are the database types of a table's columns, the type map
// CakePHP's Table binds an entity's values with (TableSchema::typeMap).
// Date-time types are copies whose database zone is the connection's
// session time zone, so that values are written in that zone and text
// without a zone is read in it.
type columnTypes struct {
	driver database.Driver
	types  map[string]database.Type
	// autoIncrement holds the columns the database fills in
	// (schema.Column.AutoIncrement).
	autoIncrement map[string]bool
	zone          *time.Location
	// zoned holds the date-time types built by name in the session zone
	// (buildType), guarded by mu.
	mu    sync.Mutex
	zoned map[string]database.Type
	// dateTime reads a time.Time field whose column is not a date-time
	// column (no schema type, or another type).
	dateTime *database.DateTimeType
}

// sessionTimezone is the zone the ORM writes times in on conn: the
// connection's configured "timezone", UTC when none is configured.
func sessionTimezone(conn *database.Connection) (*time.Location, error) {
	tz := conn.Driver().Config().Timezone
	if tz == "" {
		return time.UTC, nil
	}
	loc, err := database.ParseTimezone(tz)
	if err != nil {
		return nil, fmt.Errorf("orm: the time zone of connection %q: %w", conn.Driver().Config().Name, err)
	}
	return loc, nil
}

// columnTypes returns the table's column types, read from the database
// the first time (CakePHP keeps the schema it reflected) and kept. A
// column whose type TypeFactory has no constructor for is bound as it is.
func (t *Table[E]) columnTypes(ctx context.Context) (*columnTypes, error) {
	t.mu.RLock()
	ct := t.types
	t.mu.RUnlock()
	if ct != nil {
		return ct, nil
	}
	conn, err := t.Connection()
	if err != nil {
		return nil, err
	}
	s, err := t.Schema(ctx)
	if err != nil {
		return nil, err
	}
	columns, err := columnsOf(s)
	if err != nil {
		return nil, err
	}
	ct, err = newColumnTypes(conn, columns)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.schema == s {
		if t.types == nil {
			t.types = ct
		}
		return t.types, nil
	}
	return ct, nil
}

// newColumnTypes returns the types of columns on conn.
func newColumnTypes(conn *database.Connection, columns []schema.Column) (*columnTypes, error) {
	zone, err := sessionTimezone(conn)
	if err != nil {
		return nil, err
	}
	ct := &columnTypes{
		driver:        conn.Driver(),
		types:         make(map[string]database.Type, len(columns)),
		autoIncrement: map[string]bool{},
		zone:          zone,
		zoned:         map[string]database.Type{},
		dateTime:      database.NewDateTimeType("datetime").SetDatabaseTimezone(zone),
	}
	for _, c := range columns {
		if c.AutoIncrement {
			ct.autoIncrement[c.Name] = true
		}
		if !database.HasType(c.Type) {
			continue
		}
		ct.types[c.Name] = ct.buildType(c.Type)
	}
	return ct, nil
}

// buildType is database.BuildType with the date-time types in the
// session zone: the type builder of the table's queries
// (SetTypeBuilder), so that a time.Time in a condition is written as
// Save writes it. A date-time type that has a database zone of its own
// keeps it.
func (ct *columnTypes) buildType(name string) database.Type {
	ct.mu.Lock()
	defer ct.mu.Unlock()
	if typ, ok := ct.zoned[name]; ok {
		return typ
	}
	typ := database.BuildType(name)
	dt, ok := typ.(*database.DateTimeType)
	if !ok || dt.DatabaseTimezone() != nil {
		return typ
	}
	typ = dt.Clone().SetDatabaseTimezone(ct.zone)
	ct.zoned[name] = typ
	return typ
}

// toDatabase converts the value of column as its type binds it
// (database.BoundValue); a column without a type keeps the value. A
// database.Expression passes through untouched, and a column whose type is
// a database.ExpressionType turns non-nil values into their SQL expression.
func (ct *columnTypes) toDatabase(column string, value any) (any, error) {
	if _, ok := value.(database.Expression); ok {
		return value, nil
	}
	if raw, ok := value.(json.RawMessage); ok {
		if len(raw) == 0 {
			return nil, nil
		}
		if _, isJSON := ct.types[column].(*database.JSONType); !isJSON {
			value = string(raw)
		}
	}
	typ, ok := ct.types[column]
	if !ok {
		return value, nil
	}
	if et, ok := typ.(database.ExpressionType); ok && value != nil {
		expr, err := et.ToExpression(value)
		if err != nil {
			return nil, fmt.Errorf("%w %T to %s: %w", errConvert, value, typ.Name(), err)
		}
		return expr, nil
	}
	v, err := database.BoundValue(typ, value, ct.driver)
	if err != nil {
		return nil, fmt.Errorf("%w %T to %s: %w", errConvert, value, typ.Name(), err)
	}
	return v, nil
}

// timeType, dateType, and jsonRawMessageType are cached reflect types.
var (
	timeType           = reflect.TypeFor[time.Time]()
	dateType           = reflect.TypeFor[database.Date]()
	jsonRawMessageType = reflect.TypeFor[json.RawMessage]()
)

// toGo converts a database value for a field of type dst: a time.Time
// (or *time.Time) field reads it through the column's date or date-time
// type, or a datetime type in the session zone, so that text and the
// drivers' zone-less times are read in the zone they were written in,
// while DATE columns preserve their calendar date in UTC without local
// timezone shifting. A database.Date (or *database.Date) field reads
// through DateType. A string field of a binaryuuid column reads the
// UUID's text form, not its 16 bytes. A map, interface or non-byte
// slice field of a json column reads the decoded JSON (decodeJSON).
// Other values are returned as they are, for assign.
func (ct *columnTypes) toGo(dst reflect.Type, column string, value any) (any, error) {
	if ct == nil || value == nil {
		return value, nil
	}
	if typ, ok := ct.types[column].(*database.EnumType); ok && isEnumField(dst, typ) {
		v, err := typ.ToGo(value, ct.driver)
		if err != nil {
			return nil, fmt.Errorf("%w %T to %s: %w", errConvert, value, dst, err)
		}
		return v, nil
	}
	if typ, ok := ct.types[column].(*database.BinaryUUIDType); ok && isStringType(dst) {
		v, err := typ.ToGo(value, ct.driver)
		if err != nil {
			return nil, fmt.Errorf("%w %T to %s: %w", errConvert, value, dst, err)
		}
		return v, nil
	}
	if typ, ok := ct.types[column].(*database.JSONType); ok && holdsJSON(dst) {
		return decodeJSON(dst, typ, value, ct.driver)
	}
	if typ, ok := ct.types[column].(*database.DateType); ok && (isTimeType(dst) || isDateType(dst)) {
		v, err := typ.ToGo(value, ct.driver)
		if err != nil {
			return nil, fmt.Errorf("%w %T to %s: %w", errConvert, value, dst, err)
		}
		if v == nil || isDateType(dst) {
			return v, nil
		}
		return v.(database.Date).In(time.UTC), nil
	}
	if isDateType(dst) {
		v, err := database.NewDateType("date").ToGo(value, ct.driver)
		if err != nil {
			return nil, fmt.Errorf("%w %T to %s: %w", errConvert, value, dst, err)
		}
		return v, nil
	}
	if !isTimeType(dst) {
		return value, nil
	}
	v, err := ct.dateTimeOf(column).ToGo(value, ct.driver)
	if err != nil {
		return nil, fmt.Errorf("%w %T to %s: %w", errConvert, value, dst, err)
	}
	return v, nil
}

// dateTimeOf is the type a time.Time field of column is read and
// marshalled with: the column's date-time type, or a datetime type in the
// session zone when the column has none.
func (ct *columnTypes) dateTimeOf(column string) *database.DateTimeType {
	if dt, ok := ct.types[column].(*database.DateTimeType); ok {
		return dt
	}
	return ct.dateTime
}

// holdsJSON reports whether a field of type t (or a pointer to it) takes
// a json column's decoded value rather than its text: a map, an
// interface, or a slice other than []byte. A string or []byte field keeps
// the JSON text; a struct field is an association property (or a value
// type with a Scan method), never one of these.
func holdsJSON(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Map, reflect.Interface:
		return true
	case reflect.Slice:
		return t.Elem().Kind() != reflect.Uint8
	}
	return false
}

// decodeJSON reads a json column's text as JsonType::toPHP does, with
// the type's decoding options, into a value of dst's type (the element
// type when dst is a pointer, which assign then points to). A decoded
// value the field cannot hold as it is (a typed map or slice)
// is converted through encoding/json. Text that is not JSON reads as nil,
// as json_decode returns null.
func decodeJSON(dst reflect.Type, typ *database.JSONType, value any, driver database.Driver) (any, error) {
	decoded, err := typ.ToGo(value, driver)
	if err != nil {
		return nil, fmt.Errorf("%w %T to %s: %w", errConvert, value, dst, err)
	}
	if decoded == nil {
		return nil, nil
	}
	t := dst
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	out := reflect.New(t)
	if rv := reflect.ValueOf(decoded); rv.Type().AssignableTo(t) {
		out.Elem().Set(rv)
		return out.Elem().Interface(), nil
	}
	text, err := json.Marshal(decoded)
	if err == nil {
		err = json.Unmarshal(text, out.Interface())
	}
	if err != nil {
		return nil, fmt.Errorf("%w %T to %s: %w", errConvert, decoded, dst, err)
	}
	return out.Elem().Interface(), nil
}

// isStringType reports whether t is a string or a pointer to one.
func isStringType(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.String
}

// isTimeType reports whether t is time.Time or *time.Time.
func isTimeType(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t == timeType
}

// isDateType reports whether t is database.Date or *database.Date.
func isDateType(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t == dateType
}

// isEnumField reports whether a field of type t can hold values of typ's enum.
func isEnumField(t reflect.Type, typ *database.EnumType) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t == typ.EnumGoType() || t.Kind() == reflect.Interface
}

// isEnumCandidate reports whether t (or its element type) declares an
// EnumCases() method matching database.Enum[E].
func isEnumCandidate(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	m, ok := t.MethodByName("EnumCases")
	return ok && m.Type.NumIn() == 1 && m.Type.NumOut() == 1 && m.Type.Out(0).Kind() == reflect.Slice
}
