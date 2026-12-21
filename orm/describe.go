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
	// FieldEmbedded is an embedded struct with a JSON name of its own
	// (`json:"audit"`): encoding/json serializes it as one nested object
	// under that name. Its fields are still the ORM's columns, described as
	// their own entries, which the entity's JSON does not hold.
	FieldEmbedded FieldKind = "embedded"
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
	// is left out of it: it is tagged `json:"-"`, or it is a field of an
	// embedded struct that is, or that has a JSON name of its own.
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
// The ORM flattens the columns of an embedded struct without an orm tag;
// what encoding/json does with them is the embedded field's json tag to
// say, and is described independently. Without a JSON name the fields are
// promoted, as the ORM promotes them. Tagged `json:"-"`, the fields are
// left out of the JSON. With a name (`json:"audit"`), the struct is one
// nested object: it is described as a FieldEmbedded entry, before its
// fields, which are left out of the entity's own JSON. The `_matchingData`
// field is left out.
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
	type jsonCandidate struct {
		outIdx   int
		depth    int
		explicit bool
	}
	out := make([]FieldDescription, 0, len(entries))
	candidates := make([]jsonCandidate, 0, len(entries))
	// nested are the index paths of the named embedded structs described.
	var nested [][]int
	for _, e := range entries {
		sf := t.FieldByIndex(e.f.index)
		d := FieldDescription{Name: sf.Name, Kind: e.kind, Type: sf.Type}
		if e.kind != FieldUnmapped {
			d.Column = e.f.column
		}
		// The embedded structs the field is promoted through decide whether
		// encoding/json promotes it too.
		promoted := true
		cur := t
		for depth := range len(e.f.index) - 1 {
			embedded := cur.Field(e.f.index[depth])
			cur = embedded.Type
			if !promoted {
				continue
			}
			name, omit, _, explicit := jsonTagOf(embedded)
			tag := embedded.Tag.Get("json")
			if tag == "-" {
				promoted = false
				continue
			}
			if tagName, _, _ := strings.Cut(tag, ","); tagName == "" {
				continue
			}
			promoted = false
			path := e.f.index[:depth+1]
			if !slices.ContainsFunc(nested, func(p []int) bool { return slices.Equal(p, path) }) {
				nested = append(nested, path)
				outIdx := len(out)
				out = append(out, FieldDescription{
					Name: embedded.Name, Kind: FieldEmbedded, Type: embedded.Type,
					JSONName: name, OmitEmpty: omit,
				})
				if name != "" {
					candidates = append(candidates, jsonCandidate{outIdx: outIdx, depth: len(path), explicit: explicit})
				}
			}
		}
		var explicit bool
		if promoted {
			d.JSONName, d.OmitEmpty, d.JSONString, explicit = jsonTagOf(sf)
		}
		outIdx := len(out)
		out = append(out, d)
		if d.JSONName != "" {
			candidates = append(candidates, jsonCandidate{outIdx: outIdx, depth: len(e.f.index), explicit: explicit})
		}
	}
	// Resolve competing JSON names according to encoding/json dominance rules:
	// shallowest field wins; ties break in favor of an explicitly tagged field;
	// remaining ties at the same depth and tag status cancel all conflicting fields.
	byJSON := make(map[string][]jsonCandidate, len(candidates))
	for _, c := range candidates {
		name := out[c.outIdx].JSONName
		byJSON[name] = append(byJSON[name], c)
	}
	for _, group := range byJSON {
		if len(group) <= 1 {
			continue
		}
		minDepth := group[0].depth
		for _, c := range group[1:] {
			if c.depth < minDepth {
				minDepth = c.depth
			}
		}
		var shallow []jsonCandidate
		hasExplicit := false
		for _, c := range group {
			if c.depth == minDepth {
				shallow = append(shallow, c)
				if c.explicit {
					hasExplicit = true
				}
			}
		}
		var winners []jsonCandidate
		for _, c := range shallow {
			if !hasExplicit || c.explicit {
				winners = append(winners, c)
			}
		}
		winnerIdx := -1
		if len(winners) == 1 {
			winnerIdx = winners[0].outIdx
		}
		for _, c := range group {
			if c.outIdx != winnerIdx {
				out[c.outIdx].JSONName = ""
				out[c.outIdx].OmitEmpty = false
				out[c.outIdx].JSONString = false
			}
		}
	}
	return out, nil
}

// jsonTagOf reads a field's json tag as encoding/json does: the key ("" for
// a field tagged "-"), the omitempty/omitzero and string options, and whether
// the key name was explicitly specified in the struct tag.
func jsonTagOf(sf reflect.StructField) (name string, omit, asString, explicit bool) {
	tag := sf.Tag.Get("json")
	if tag == "-" {
		return "", false, false, false
	}
	name, options, _ := strings.Cut(tag, ",")
	if name != "" {
		explicit = true
	} else {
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
	return name, omit, asString, explicit
}
