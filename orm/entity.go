package orm

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gocake-dev/gocake/utility"
)

// field is an entity field mapped to a column, a virtual field or an
// association property.
type field struct {
	index  []int
	column string
	name   string
	// hidden is a field left out of JSON (json:"-"), Entity::$_hidden.
	hidden bool
}

// entityInfo is what fieldsOf learns about an entity type.
type entityInfo struct {
	columns    []field // stored in the table
	virtual    []field // set from request data, never stored
	properties []field // hold associated entities
	unmapped   []field // exported, tagged `orm:"-"`: unknown to the ORM
	// matching is the field tagged `orm:"_matchingData"`, nil if none.
	matching *field
	err      error
}

var fieldCache sync.Map // reflect.Type -> *entityInfo

// entityFields returns the column fields of the entity type E: each
// exported field of the struct, named by its `orm:"column"` tag or else by
// its name in snake case (UserID -> user_id). A tag of "-" skips a field;
// embedded structs other than orm.Entity (and value types) are flattened
// as encoding/json promotes them; virtual fields (`orm:"name,virtual"`)
// and association properties (fields holding structs, see infoOf) are not
// columns.
func entityFields[E any]() ([]field, error) {
	return fieldsOf(reflect.TypeFor[E]())
}

// fieldsOf is entityFields for a type known at run time.
func fieldsOf(t reflect.Type) ([]field, error) {
	info := infoOf(t)
	return info.columns, info.err
}

// attributesOf returns the columns and the virtual fields of t: what
// request data may set and ColumnValue reads.
func attributesOf(t reflect.Type) ([]field, error) {
	info := infoOf(t)
	if info.err != nil {
		return nil, info.err
	}
	return append(slices.Clip(info.columns), info.virtual...), nil
}

// infoOf sorts the exported fields of the struct type t into columns,
// virtual fields and association properties, once per type. A field whose
// type is a struct, a pointer to a struct or a slice of either (value
// types excepted, see isValueType) holds associated entities; its name is
// its tag or its name in snake case, as a column's is. The field tagged
// `orm:"_matchingData"` is none of these (see Query.Matching). Untagged
// embedded structs other than orm.Entity (and value types) have their
// exported fields flattened; embedded pointer structs are refused.
func infoOf(t reflect.Type) *entityInfo {
	if f, ok := fieldCache.Load(t); ok {
		return f.(*entityInfo)
	}
	info := &entityInfo{}
	if t.Kind() != reflect.Struct {
		info.err = fmt.Errorf("orm: entity type %s is not a struct", t)
		return info
	}
	seen := map[string]string{}
	if err := collectEntityFields(t, t, nil, seen, info); err != nil {
		info.err = err
		return info
	}
	if len(info.columns) == 0 {
		info.err = fmt.Errorf("orm: entity type %s has no column fields", t)
	}
	fieldCache.Store(t, info)
	return info
}

// collectEntityFields walks the fields of cur (at index prefix within root),
// flattening untagged embedded structs other than orm.Entity and value types.
func collectEntityFields(root, cur reflect.Type, prefix []int, seen map[string]string, info *entityInfo) error {
	for i := range cur.NumField() {
		sf := cur.Field(i)
		tag, tagged := sf.Tag.Lookup("orm")
		idx := append(slices.Clip(prefix), i)
		if tag == "-" {
			if sf.IsExported() && !sf.Anonymous {
				info.unmapped = append(info.unmapped, field{index: idx, name: sf.Name})
			}
			continue
		}
		if sf.Anonymous && !tagged {
			if sf.Type == entityType {
				continue
			}
			if sf.Type.Kind() == reflect.Struct && !isValueType(sf.Type) {
				if err := collectEntityFields(root, sf.Type, idx, seen, info); err != nil {
					return err
				}
				continue
			}
			return fmt.Errorf("orm: entity %s: embedded field %s of type %s must be a struct (or tagged)", root, sf.Name, sf.Type)
		}
		if !sf.IsExported() {
			continue
		}
		name, option, _ := strings.Cut(tag, ",")
		if name == "" {
			name = utility.FieldName(sf.Name)
		}
		if option != "" && option != "virtual" {
			return fmt.Errorf("orm: entity %s: unknown option %q in the tag of %s", root, option, sf.Name)
		}
		if prev, dup := seen[name]; dup {
			return fmt.Errorf("orm: entity %s maps fields %s and %s to the column %q", root, prev, sf.Name, name)
		}
		seen[name] = sf.Name
		f := field{index: idx, column: name, name: sf.Name, hidden: sf.Tag.Get("json") == "-"}
		switch {
		case name == MatchingProperty:
			if sf.Type.Kind() != reflect.Struct || option != "" {
				return fmt.Errorf("orm: entity %s: the %s field %s must be a struct, without options", root, MatchingProperty, sf.Name)
			}
			info.matching = &f
		case option == "virtual":
			info.virtual = append(info.virtual, f)
		case holdsEntities(sf.Type):
			info.properties = append(info.properties, f)
		default:
			info.columns = append(info.columns, f)
		}
	}
	return nil
}

// holdsEntities reports whether a field of type t holds associated
// entities: a struct, a pointer to one or a slice of either, other than a
// value type.
func holdsEntities(t reflect.Type) bool {
	if isValueType(t) {
		return false
	}
	if t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct && !isValueType(t)
}

var (
	scannerType = reflect.TypeFor[sql.Scanner]()
	valuerType  = reflect.TypeFor[driver.Valuer]()
)

// isValueType reports whether t (or the type t points to) is a column
// value rather than an entity: time.Time, or a type database/sql reads
// with Scan or writes with Value (database.Date, database.TimeOfDay,
// sql.Null[T], a type of the application's own).
func isValueType(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t == reflect.TypeFor[time.Time]() || reflect.PointerTo(t).Implements(scannerType) || t.Implements(valuerType)
}

// hiddenFields are the columns and virtual fields of entity type t that
// are left out of JSON (tagged json:"-"), Entity::getHidden.
func hiddenFields(t reflect.Type) []string {
	info := infoOf(t)
	var out []string
	for _, f := range append(slices.Clip(info.columns), info.virtual...) {
		if f.hidden {
			out = append(out, f.column)
		}
	}
	return out
}

// PropertyValue returns the value of the association property of entity
// (a struct or a pointer to one) named property ("tags"), Entity::get for
// associated data: a *T or a []T. ok is false when the entity is nil or
// has no such property.
func PropertyValue(entity any, property string) (value any, ok bool) {
	v := reflect.ValueOf(entity)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil, false
	}
	info := infoOf(v.Type())
	if info.err != nil {
		return nil, false
	}
	for _, f := range info.properties {
		if f.column == property {
			return v.FieldByIndex(f.index).Interface(), true
		}
	}
	return nil, false
}

// ClearProperty sets the association property of entity (a pointer to a
// struct) named property ("tags") to its zero value, and reports whether
// the entity has such a property. It changes the field only: the entity's
// dirty state is left as it is, so it is meant for a copy that is about to
// be serialized without the associated records, not for an entity that is
// saved afterwards.
func ClearProperty(entity any, property string) bool {
	v := reflect.ValueOf(entity)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return false
	}
	v = v.Elem()
	info := infoOf(v.Type())
	if info.err != nil {
		return false
	}
	for _, f := range info.properties {
		if f.column == property {
			fv := v.FieldByIndex(f.index)
			if !fv.CanSet() {
				return false
			}
			fv.SetZero()
			return true
		}
	}
	return false
}

// ColumnValue returns the value of the field of entity (a struct or a
// pointer to one) that maps to column or to a virtual field, Entity::get.
// ok is false when the entity has no such field or is nil; a nil pointer field gives nil.
func ColumnValue(entity any, column string) (value any, ok bool) {
	v := reflect.ValueOf(entity)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil, false
	}
	fields, err := attributesOf(v.Type())
	if err != nil {
		return nil, false
	}
	for _, f := range fields {
		if f.column == column {
			fv := v.FieldByIndex(f.index)
			if fv.Kind() == reflect.Pointer && fv.IsNil() {
				return nil, true
			}
			return reflect.Indirect(fv).Interface(), true
		}
	}
	return nil, false
}

// ColumnType returns the Go type of the field of entity (a struct or a
// pointer to one, possibly nil) that maps to column or to a virtual field,
// without a pointer: a *bool field is bool. It stands in for a schema's
// column type where only the entity is at hand (a form deciding that a
// boolean is a checkbox). ok is false when the entity has no such field.
func ColumnType(entity any, column string) (reflect.Type, bool) {
	t := reflect.TypeOf(entity)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return nil, false
	}
	fields, err := attributesOf(t)
	if err != nil {
		return nil, false
	}
	for _, f := range fields {
		if f.column == column {
			ft := t.FieldByIndex(f.index).Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			return ft, true
		}
	}
	return nil, false
}

// ErrUnknownColumn is returned when an entity has no field for a column.
var ErrUnknownColumn = errors.New("entity has no field for the column")

// SetColumnValue sets the field of entity (a pointer to a struct) that
// maps to column, Entity::set: value is converted as a database value is
// (a time.Time fits a time.Time or *time.Time field), and the field is
// marked dirty when the entity is a DirtyTracker and the value changes
// (times compare by instant; a list always changes); a changed field's
// earlier value is kept as its original (see Original). It returns
// ErrUnknownColumn when the entity has no such column, and an error
// wrapping the conversion failure when the value does not fit.
func SetColumnValue(entity any, column string, value any) error {
	v := reflect.ValueOf(entity)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return fmt.Errorf("orm: SetColumnValue needs a pointer to a struct, not %T", entity)
	}
	fields, err := attributesOf(v.Elem().Type())
	if err != nil {
		return err
	}
	for _, f := range fields {
		if f.column != column {
			continue
		}
		fv := v.Elem().FieldByIndex(f.index)
		before := valueOf(fv)
		if err := assign(fv, value); err != nil {
			return fmt.Errorf("orm: %s: %w", column, err)
		}
		after := valueOf(fv)
		same := sameValue(before, after)
		if l, ok := entity.(loadTracker); ok {
			l.markLoaded(column)
		}
		if k, ok := entity.(originalKeeper); ok && !same {
			k.keepOriginal(column, before)
		}
		// Entity::isModified: a value equal to the one the field has
		// leaves it as it was; a list always counts as changed.
		if d, ok := entity.(DirtyTracker); ok && (!same || isList(after)) {
			d.SetDirty(column, true)
		}
		return nil
	}
	return fmt.Errorf("orm: %w %q", ErrUnknownColumn, column)
}

// HasColumn reports whether entity (a struct or a pointer to one) has a
// field for column.
func HasColumn(entity any, column string) bool {
	_, ok := ColumnValue(entity, column)
	return ok
}

// hydrate sets the fields of the entity e points to from a row's values,
// read through the column types (columnTypes.toGo); the entity is clean,
// as one CakePHP's ResultSet hydrates, and records the columns of its
// type that fields leaves out (columnLoaded).
func hydrate(e any, fields []field, types *columnTypes, values []any) error {
	v := reflect.ValueOf(e).Elem()
	for i, f := range fields {
		dst := v.FieldByIndex(f.index)
		value, err := types.toGo(dst.Type(), f.column, values[i])
		if err != nil {
			return fmt.Errorf("column %s: %w", f.column, err)
		}
		if err := assign(dst, value); err != nil {
			return fmt.Errorf("column %s: %w", f.column, err)
		}
	}
	if d, ok := e.(DirtyTracker); ok {
		d.Clean()
	}
	if l, ok := e.(loadTracker); ok {
		l.setUnloaded(unloadedColumns(v.Type(), fields))
	}
	snapshotEntity(e, fields)
	return nil
}

// snapshotEntity records the current values of the loaded columns of e in
// its embedded Entity snapshot so Table.Save can detect subsequent direct
// Go struct field mutations.
func snapshotEntity(e any, fields []field) {
	st, ok := e.(snapshotTracker)
	if !ok {
		return
	}
	rv := reflect.ValueOf(e)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return
	}
	v := rv.Elem()
	snap := make(map[string]any, len(fields))
	for _, f := range fields {
		if !columnLoaded(e, f.column) {
			continue
		}
		snap[f.column] = snapshotValue(v.FieldByIndex(f.index))
	}
	st.setSnapshot(snap)
}

// snapshotValue returns a copy of fv's value suitable for equality
// comparison later (cloning byte slices so in-place mutations are caught).
func snapshotValue(fv reflect.Value) any {
	val := valueOf(fv)
	if b, ok := val.([]byte); ok {
		return slices.Clone(b)
	}
	if rv := reflect.ValueOf(val); val != nil && rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
		cp := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		reflect.Copy(cp, rv)
		return cp.Interface()
	}
	return val
}

// syncSnapshotDirty compares a stored entity's current column values
// against its hydrated/saved snapshot and marks any modified column dirty
// (recording its snapshot value as the original). Fields explicitly marked
// clean via SetDirty(col, false) or Clean() are absent from the snapshot
// and are left untouched.
func syncSnapshotDirty(e any, fields []field) {
	if handBuilt(e) {
		return
	}
	st, hasSnap := e.(snapshotTracker)
	d, hasDirty := e.(DirtyTracker)
	if !hasSnap || !hasDirty {
		return
	}
	rv := reflect.ValueOf(e)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return
	}
	v := rv.Elem()
	keeper, hasOriginal := e.(originalKeeper)
	for _, f := range fields {
		if d.IsDirty(f.column) {
			continue
		}
		snap, ok := st.snapshotOf(f.column)
		if !ok {
			continue
		}
		cur := valueOf(v.FieldByIndex(f.index))
		if sameValue(snap, cur) {
			continue
		}
		if hasOriginal {
			keeper.keepOriginal(f.column, snap)
		}
		d.SetDirty(f.column, true)
	}
}

// unloadedColumns returns the columns of the struct type t that no field
// of fields fills, or nil when every column is filled.
func unloadedColumns(t reflect.Type, fields []field) map[string]bool {
	var out map[string]bool
	for _, c := range infoOf(t).columns {
		if slices.ContainsFunc(fields, func(f field) bool { return slices.Equal(f.index, c.index) }) {
			continue
		}
		if out == nil {
			out = map[string]bool{}
		}
		out[c.column] = true
	}
	return out
}

// columnDirty reports whether Save writes the column of the entity e
// points to, whose field value is v: Entity::extract($columns, true).
// Every column of an entity that is no DirtyTracker is dirty; otherwise a
// column marked dirty is, and so is a non-zero field of a new or
// hand-built entity, since Go cannot see the assignment that set it.
func columnDirty(e any, v reflect.Value, column string, isNew bool) bool {
	d, ok := e.(DirtyTracker)
	if !ok || d.IsDirty(column) {
		return true
	}
	return (isNew || handBuilt(e)) && !v.IsZero()
}

// errConvert is wrapped when a database value does not fit a field.
var errConvert = errors.New("cannot convert")

// assign converts a value from database/sql (nil, int64, float64, bool,
// []byte, string, time.Time) to the type of dst and stores it, as
// CakePHP's database types convert to PHP values. NULL is nil for a
// pointer field and otherwise the zero value. A field whose type has a
// Scan method (sql.Scanner) is read with it, NULL included, as
// database/sql would read it.
func assign(dst reflect.Value, src any) error {
	if dst.Kind() != reflect.Pointer && dst.CanAddr() && dst.Addr().Type().Implements(scannerType) {
		if b, ok := src.([]byte); ok {
			src = append([]byte(nil), b...)
		} else if src != nil {
			src = normalize(src)
		}
		if err := dst.Addr().Interface().(sql.Scanner).Scan(src); err != nil {
			return fmt.Errorf("%w %T to %s: %w", errConvert, src, dst.Type(), err)
		}
		return nil
	}
	if src == nil {
		dst.SetZero()
		return nil
	}
	if dst.Kind() == reflect.Pointer {
		p := reflect.New(dst.Type().Elem())
		if err := assign(p.Elem(), src); err != nil {
			return err
		}
		dst.Set(p)
		return nil
	}
	if rv := reflect.ValueOf(src); (rv.Type() == dst.Type() && dst.Kind() != reflect.Slice) || (holdsJSON(dst.Type()) && rv.Type().AssignableTo(dst.Type())) {
		// Exact-type values (such as EnumType cases) and decoded JSON values
		// assign directly without losing their named type.
		dst.Set(rv)
		return nil
	}
	if b, ok := src.([]byte); ok && dst.Kind() != reflect.Slice {
		src = string(b)
	}
	src = normalize(src)
	fail := func() error { return fmt.Errorf("%w %T to %s", errConvert, src, dst.Type()) }
	if dst.Type() == timeType {
		// Text is read by the column's DateTimeType before it gets here
		// (columnTypes.toGo, marshalValue).
		s, ok := src.(time.Time)
		if !ok {
			return fail()
		}
		dst.Set(reflect.ValueOf(s))
		return nil
	}
	switch dst.Kind() {
	case reflect.String:
		switch s := src.(type) {
		case string:
			dst.SetString(s)
		case int64:
			dst.SetString(strconv.FormatInt(s, 10))
		case float64:
			dst.SetString(strconv.FormatFloat(s, 'f', -1, 64))
		default:
			return fail()
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, ok := toInt64(src)
		if !ok || dst.OverflowInt(n) {
			return fail()
		}
		dst.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, ok := toInt64(src)
		if !ok || n < 0 || dst.OverflowUint(uint64(n)) {
			return fail()
		}
		dst.SetUint(uint64(n))
	case reflect.Float32, reflect.Float64:
		var f float64
		switch s := src.(type) {
		case float64:
			f = s
		case int64:
			f = float64(s)
		case string:
			var err error
			if f, err = strconv.ParseFloat(strings.TrimSpace(s), 64); err != nil {
				return fail()
			}
		default:
			return fail()
		}
		dst.SetFloat(f)
	case reflect.Bool:
		switch s := src.(type) {
		case bool:
			dst.SetBool(s)
		case int64:
			dst.SetBool(s != 0)
		case string:
			b, err := strconv.ParseBool(s)
			if err != nil {
				return fail()
			}
			dst.SetBool(b)
		default:
			return fail()
		}
	case reflect.Slice:
		if dst.Type().Elem().Kind() != reflect.Uint8 {
			return fail()
		}
		switch s := src.(type) {
		case []byte:
			dst.SetBytes(append([]byte(nil), s...))
		case string:
			dst.SetBytes([]byte(s))
		default:
			if rv := reflect.ValueOf(src); rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
				dst.SetBytes(append([]byte(nil), rv.Bytes()...))
				return nil
			}
			return fail()
		}
	default:
		return fail()
	}
	return nil
}

// toInt64 converts an integer value from the database.
func toInt64(src any) (int64, bool) {
	switch s := src.(type) {
	case int64:
		return s, true
	case bool:
		if s {
			return 1, true
		}
		return 0, true
	case float64:
		if s != math.Trunc(s) || s < math.MinInt64 || s >= math.MaxInt64 {
			return 0, false
		}
		return int64(s), true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		return n, err == nil
	}
	return 0, false
}

// normalize widens the sized numbers some drivers return (the MySQL driver
// scans FLOAT as float32 and INT as int32 or uint64) to int64 and float64.
func normalize(src any) any {
	v := reflect.ValueOf(src)
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if u := v.Uint(); u <= math.MaxInt64 {
			return int64(u)
		}
		return float64(v.Uint())
	case reflect.Float32:
		// Through the decimal text, so that 1.1 stays 1.1 and not
		// 1.100000023841858.
		f, _ := strconv.ParseFloat(strconv.FormatFloat(v.Float(), 'g', -1, 32), 64)
		return f
	}
	return src
}
