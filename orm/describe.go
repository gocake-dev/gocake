package orm

import (
	"errors"
	"reflect"
	"slices"
	"strings"
)

// FieldKind says how the ORM maps an entity field.
type FieldKind string

// The kinds of entity field DescribeFields reports.
const (
	// FieldColumn is a field stored in the table.
	FieldColumn FieldKind = "column"
	// FieldVirtual is a field request data may set that is never stored
	// (`orm:"name,virtual"`).
	FieldVirtual FieldKind = "virtual"
	// FieldAssociation is a property holding associated entities.
	FieldAssociation FieldKind = "association"
	// FieldUnmapped is an exported field the ORM ignores (`orm:"-"`), which
	// encoding/json may still serialize.
	FieldUnmapped FieldKind = "unmapped"
)

// FieldDescription is the static description of one entity field: how the
// ORM names it and how encoding/json serializes it.
type FieldDescription struct {
	// Name is the Go field name.
	Name string
	// Column is the name the ORM knows the field by, the key request data
	// sets it with: the column, the virtual field or the association
	// property. It is "" for an unmapped field.
	Column string
	Kind   FieldKind
	// Type is the field's Go type.
	Type reflect.Type
	// JSONName is the field's key in the entity's JSON, "" when the field
	// is left out of it (`json:"-"`).
	JSONName string
	// OmitEmpty reports the omitempty or omitzero JSON option.
	OmitEmpty bool
	// JSONString reports the string JSON option.
	JSONString bool
}

// DescribeFields describes the fields of the entity type E in declaration
// order, from the mapping the ORM itself uses. It reads the type only: it
// never touches a table, a schema, a connection or an entity's state, and
// the embedded Entity is not among the fields.
//
// A field of an untagged embedded struct is described as the ORM and
// encoding/json both promote it. The `_matchingData` field is left out.
func DescribeFields[E any]() ([]FieldDescription, error) {
	return DescribeFieldsOf(reflect.TypeFor[E]())
}

// DescribeFieldsOf is DescribeFields for an entity type known at run time
// (a struct or a pointer to one).
func DescribeFieldsOf(t reflect.Type) ([]FieldDescription, error) {
	if t == nil {
		return nil, errors.New("orm: DescribeFieldsOf with a nil type")
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	info := infoOf(t)
	if info.err != nil {
		return nil, info.err
	}
	type entry struct {
		f    field
		kind FieldKind
	}
	var entries []entry
	for kind, fields := range map[FieldKind][]field{
		FieldColumn:      info.columns,
		FieldVirtual:     info.virtual,
		FieldAssociation: info.properties,
		FieldUnmapped:    info.unmapped,
	} {
		for _, f := range fields {
			entries = append(entries, entry{f, kind})
		}
	}
	slices.SortFunc(entries, func(a, b entry) int { return slices.Compare(a.f.index, b.f.index) })
	out := make([]FieldDescription, 0, len(entries))
	for _, e := range entries {
		sf := t.FieldByIndex(e.f.index)
		d := FieldDescription{Name: sf.Name, Kind: e.kind, Type: sf.Type}
		if e.kind != FieldUnmapped {
			d.Column = e.f.column
		}
		d.JSONName, d.OmitEmpty, d.JSONString = jsonTagOf(sf)
		out = append(out, d)
	}
	return out, nil
}

// jsonTagOf reads a field's json tag as encoding/json does: the key ("" for
// a field tagged "-"), and the omitempty/omitzero and string options.
func jsonTagOf(sf reflect.StructField) (name string, omit, asString bool) {
	tag := sf.Tag.Get("json")
	if tag == "-" {
		return "", false, false
	}
	name, options, _ := strings.Cut(tag, ",")
	if name == "" {
		name = sf.Name
	}
	for option := range strings.SplitSeq(options, ",") {
		switch option {
		case "omitempty", "omitzero":
			omit = true
		case "string":
			asString = true
		}
	}
	return name, omit, asString
}
