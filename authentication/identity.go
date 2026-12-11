package authentication

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"

	"github.com/gocake-dev/gocake/orm"
)

// Identity is the authenticated user as the application sees it,
// CakePHP's IdentityInterface.
type Identity interface {
	// Identifier returns the identity's id.
	Identifier() any
	// Get returns a field of the identity, or nil.
	Get(field string) any
	// OriginalData returns the data the identity wraps: an entity, or a
	// map read from the session.
	OriginalData() any
}

// IdentityConfig configures a DataIdentity.
type IdentityConfig struct {
	// FieldMap maps the field names Get is asked for to the names in the
	// data; "id" maps to "id" unless set.
	FieldMap map[string]string
}

// DataIdentity is the default Identity, CakePHP's Identity class: it
// reads fields from the wrapped data by column name, from an ORM entity
// (a struct, see orm.ColumnValue) or a map. It has no setters: the
// identity cannot be changed through it.
type DataIdentity struct {
	data     any
	fieldMap map[string]string
}

// NewIdentity wraps data.
func NewIdentity(data any, config IdentityConfig) *DataIdentity {
	fieldMap := map[string]string{"id": "id"}
	for k, v := range config.FieldMap {
		fieldMap[k] = v
	}
	return &DataIdentity{data: data, fieldMap: fieldMap}
}

// Identifier returns the field "id" (through the field map).
func (i *DataIdentity) Identifier() any { return i.Get("id") }

// Get returns field, mapped through the field map, or nil when the data
// has no such field.
func (i *DataIdentity) Get(field string) any {
	if mapped, ok := i.fieldMap[field]; ok {
		field = mapped
	}
	return fieldValue(i.data, field)
}

// OriginalData returns the wrapped data.
func (i *DataIdentity) OriginalData() any { return i.data }

// MarshalJSON encodes the wrapped data, so that an identity written to the
// session (SetIdentity, PersistIdentity) is stored as the user it wraps, as
// PHP serializes the Identity object with its data. It reads back on the
// next request as a map, which the service wraps in an identity again. The
// field map is not stored: the service's IdentityBuilder applies it.
func (i *DataIdentity) MarshalJSON() ([]byte, error) { return json.Marshal(i.data) }

// IdentifierInt returns the identity's id as an int. An id read back from
// the session is a JSON number (float64), one from an entity an integer
// type, one from a form a string; all of them convert when they hold an
// integer that fits. A nil identity or any other id is an error.
func IdentifierInt(identity Identity) (int, error) {
	if identity == nil {
		return 0, errors.New("authentication: no identity")
	}
	id := identity.Identifier()
	if n, ok := intValue(id); ok {
		return n, nil
	}
	return 0, fmt.Errorf("authentication: the identity's id %v (%T) is not an integer", id, id)
}

// intValue converts an integer held by any integer type, an integral float,
// a json.Number or a decimal string to an int.
func intValue(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case float64:
		return floatInt(n)
	case float32:
		return floatInt(float64(n))
	case json.Number:
		return stringInt(n.String())
	case string:
		return stringInt(n)
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		i := rv.Int()
		return int(i), int64(int(i)) == i
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		u := rv.Uint()
		if u > math.MaxInt {
			return 0, false
		}
		return int(u), true
	}
	return 0, false
}

func floatInt(f float64) (int, bool) {
	if f != math.Trunc(f) || f < math.MinInt || f >= math.MaxInt {
		return 0, false
	}
	return int(f), true
}

func stringInt(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// credential formats a field of a stored identity as a credential for an
// identifier. Numbers are written in full: fmt.Sprint writes the float64
// 1000000 that JSON gives back as "1e+06".
func credential(v any) string {
	switch n := v.(type) {
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(n), 'f', -1, 32)
	}
	return fmt.Sprint(v)
}

// fieldValue reads field from identity data: a map with string keys or
// an entity struct (by column name). It returns nil when there is none.
func fieldValue(data any, field string) any {
	switch d := data.(type) {
	case nil:
		return nil
	case map[string]any:
		return d[field]
	case map[string]string:
		if v, ok := d[field]; ok {
			return v
		}
		return nil
	case Identity:
		return d.Get(field)
	}
	v := reflect.ValueOf(data)
	if v.Kind() == reflect.Map && v.Type().Key().Kind() == reflect.String {
		if e := v.MapIndex(reflect.ValueOf(field).Convert(v.Type().Key())); e.IsValid() {
			return e.Interface()
		}
		return nil
	}
	value, _ := orm.ColumnValue(data, field)
	return value
}
