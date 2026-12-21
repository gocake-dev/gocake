package scaffold

import (
	"encoding"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
)

// ScaffoldMetadata returns static inspection metadata describing s without
// querying the database: the configuration, and the contract it gives the
// entity's JSON and the write requests, read from the entity type and the
// table's associations. No schema is read and no hook is called. It returns
// false when s is nil.
func (s *Scaffold[E]) ScaffoldMetadata() (controller.ScaffoldMetadata, bool) {
	if s == nil {
		return controller.ScaffoldMetadata{}, false
	}
	meta := controller.ScaffoldMetadata{
		PrimaryKey:            s.primaryKey,
		JSON:                  s.JSON,
		Actions:               []string{"add", "delete", "edit", "index", "view"},
		IndexFields:           slices.Clone(s.IndexFields),
		ViewFields:            slices.Clone(s.ViewFields),
		FormFields:            slices.Clone(s.FormFields),
		AddFields:             slices.Clone(s.AddFields),
		EditFields:            slices.Clone(s.EditFields),
		ExcludeFields:         slices.Clone(s.ExcludeFields),
		HasScopeQuery:         s.ScopeQuery != nil,
		HasScopeMember:        s.ScopeMember != nil,
		HasAuthorize:          s.Authorize != nil,
		HasBeforeMarshal:      s.BeforeMarshal != nil,
		HasAfterSave:          s.AfterSave != nil,
		HasAssociationOptions: s.AssociationOptions != nil,
		AllowPublicWrites:     s.AllowPublicWrites,
		ReadAssociations:      slices.Clone(s.ReadAssociations),
		DeleteNoContent:       s.DeleteNoContent,
		StrictJSON:            s.StrictJSON,
		HasDynamicFields:      s.CustomFieldsFunc != nil || len(s.CustomFields) > 0,
	}
	if s.table != nil {
		meta.TableAlias = s.table.Alias()
		meta.TableName = s.table.TableName()
		s.describeContract(&meta)
	}
	if len(s.Prefixes) > 0 {
		meta.Prefixes = maps.Clone(s.Prefixes)
	}
	if len(s.Filters) > 0 {
		meta.Filters = make([]controller.ScaffoldFilterMetadata, 0, len(s.Filters))
		for _, f := range s.Filters {
			param := f.Param
			if param == "" {
				param = f.Field
			}
			mode := f.Mode
			if mode == "" {
				mode = FilterExact
			}
			meta.Filters = append(meta.Filters, controller.ScaffoldFilterMetadata{
				Field: f.Field,
				Param: param,
				Mode:  mode,
			})
		}
		slices.SortFunc(meta.Filters, func(a, b controller.ScaffoldFilterMetadata) int {
			return strings.Compare(a.Field, b.Field)
		})
	}
	return meta, true
}

// associationTypeNames are the names metadata gives the association kinds.
var associationTypeNames = map[orm.AssociationType]string{
	orm.ManyToOne:  "belongsTo",
	orm.OneToOne:   "hasOne",
	orm.OneToMany:  "hasMany",
	orm.ManyToMany: "belongsToMany",
}

// typeKey identifies a Go type across packages: its package path and
// name, type arguments included ("example.com/app/model.Item"), where
// reflect.Type.String gives the package's name only ("model.Item") and so
// one string to the types of two packages. A type without a name is its
// string.
func typeKey(t reflect.Type) string {
	if t.Name() == "" || t.PkgPath() == "" {
		return t.String()
	}
	return t.PkgPath() + "." + t.Name()
}

// writePermission is what the scaffold's configuration lets one write
// action do.
type writePermission struct {
	// enabled reports that the scaffold serves the action.
	enabled bool
	// fields are the request keys the action accepts; nil when it is not
	// enabled, and for delete.
	fields []string
	// missingOptions are the aliases of the associations that keep an
	// otherwise enabled add or edit from being served: its allowlist writes
	// them and the scaffold has no AssociationOptions.
	missingOptions []string
}

// writePermission is the one place the effective write permission of
// action ("add", "edit" or "delete") is computed, for every report of it.
// The action is enabled when the write policy passes (Writes names it,
// Authorize or AllowPublicWrites is set, add and edit have an allowlist)
// and, for add and edit, when a request can set at least one field and no
// association the allowlist writes lacks its AssociationOptions, which the
// scaffold answers with 403.
func (s *Scaffold[E]) writePermission(action string, fields []orm.FieldDescription, assocs []orm.Association) writePermission {
	policy := s.canWrite(action)
	if action == "delete" {
		return writePermission{enabled: policy}
	}
	allowlist := s.writeAllowlist(action)
	var p writePermission
	if policy && s.AssociationOptions == nil {
		for _, a := range assocs {
			switch a.Type() {
			case orm.ManyToOne:
				if fk := a.ForeignKey(); len(fk) == 1 && slices.Contains(allowlist, fk[0]) {
					p.missingOptions = append(p.missingOptions, a.Name())
				}
			case orm.ManyToMany:
				if slices.Contains(allowlist, a.Property()) {
					p.missingOptions = append(p.missingOptions, a.Name())
				}
			}
		}
	}
	if !policy || len(p.missingOptions) > 0 {
		return p
	}
	customColumn := s.staticCustomFieldsColumn()
	for _, name := range allowlist {
		if name == s.primaryKey || slices.Contains(formExcluded, name) {
			continue
		}
		isColumn := slices.ContainsFunc(fields, func(f orm.FieldDescription) bool {
			return f.Kind == orm.FieldColumn && f.Column == name
		})
		isProperty := slices.ContainsFunc(assocs, func(a orm.Association) bool {
			return a.Type() == orm.ManyToMany && a.Property() == name
		})
		// The scaffold opens a belongsToMany property and the custom-fields
		// column itself; any other column is the entity's Accessible to open.
		if isProperty || isColumn && (name == customColumn || s.entityAccessible(name)) {
			p.fields = append(p.fields, name)
		}
	}
	p.enabled = len(p.fields) > 0
	return p
}

// staticCustomFieldsColumn is the custom-fields column as far as the
// configuration names it without a request: "" when no custom fields are
// configured.
func (s *Scaffold[E]) staticCustomFieldsColumn() string {
	beh := s.findCustomFieldsBehavior()
	if s.CustomFieldsFunc == nil && len(s.CustomFields) == 0 && beh == nil {
		return ""
	}
	switch {
	case s.CustomFieldsColumn != "":
		return s.CustomFieldsColumn
	case beh != nil && beh.ColumnName() != "":
		return beh.ColumnName()
	}
	return orm.DefaultCustomFieldsColumn
}

// describeContract adds what the entity type, the associations and the
// write policy say about the scaffold's JSON contract.
func (s *Scaffold[E]) describeContract(meta *controller.ScaffoldMetadata) {
	root := reflect.TypeFor[E]()
	meta.EntityName = utility.Singularize(s.table.Alias())
	meta.EntityType = root.String()
	meta.EntityKey = typeKey(root)
	meta.EntityCustomJSON = marshalsItself(root)
	if s.findCustomFieldsBehavior() != nil {
		meta.HasDynamicFields = true
	}

	fields, fieldsErr := orm.DescribeFields[E]()
	var assocs []orm.Association
	for _, a := range s.table.Associations().All() {
		assocs = append(assocs, a)
	}
	writableKeys := map[string]bool{}
	for _, action := range []string{"add", "edit", "delete"} {
		if bit, _ := writeAction(action); s.Writes&bit != 0 {
			meta.Writes = append(meta.Writes, action)
		}
		p := s.writePermission(action, fields, assocs)
		if p.enabled {
			meta.WritableActions = append(meta.WritableActions, action)
		}
		for _, alias := range p.missingOptions {
			if !slices.Contains(meta.MissingAssociationOptions, alias) {
				meta.MissingAssociationOptions = append(meta.MissingAssociationOptions, alias)
			}
		}
		switch action {
		case "add":
			meta.EffectiveAddFields = p.fields
		case "edit":
			meta.EffectiveEditFields = p.fields
		}
		for _, name := range p.fields {
			writableKeys[name] = true
		}
	}
	slices.Sort(meta.MissingAssociationOptions)
	if fieldsErr != nil {
		return
	}

	related := map[reflect.Type]bool{}
	meta.Fields = describeEntityFields(fields, writableKeys, related)
	delete(related, root)
	// Follow the nested entities' own nested entities until none is new.
	described := map[reflect.Type]bool{root: true}
	for len(related) > 0 {
		next := map[reflect.Type]bool{}
		for t := range related {
			if described[t] {
				continue
			}
			described[t] = true
			e := controller.ScaffoldEntityMetadata{Name: entityTypeName(t), GoType: t.String(), Key: typeKey(t), CustomJSON: marshalsItself(t)}
			if nested, err := orm.DescribeFieldsOf(t); err == nil {
				e.Fields = describeEntityFields(nested, nil, next)
			}
			meta.Entities = append(meta.Entities, e)
		}
		related = next
	}
	slices.SortFunc(meta.Entities, func(a, b controller.ScaffoldEntityMetadata) int {
		return strings.Compare(a.Key, b.Key)
	})

	for _, a := range assocs {
		am := controller.ScaffoldAssociationMetadata{
			Alias:      a.Name(),
			Type:       associationTypeNames[a.Type()],
			Property:   a.Property(),
			ForeignKey: strings.Join(a.ForeignKey(), ","),
			Readable:   s.readable(a.Name()),
		}
		if target := a.TargetTable(); target != nil {
			am.Target = target.Alias()
		}
		for _, f := range fields {
			if f.Kind == orm.FieldAssociation && f.Column == a.Property() {
				if t, ok := entityElem(f.Type); ok {
					am.Entity, am.EntityKey = t.String(), typeKey(t)
				}
			}
		}
		switch a.Type() {
		case orm.ManyToOne:
			am.Writable = len(a.ForeignKey()) == 1 && writableKeys[a.ForeignKey()[0]]
		case orm.ManyToMany:
			am.Writable = writableKeys[a.Property()]
			// The flat list is taken unless a column bears its name (see
			// formData).
			flat := utility.Singularize(a.Property()) + "_ids"
			if am.Writable && flat != a.Property() && !slices.ContainsFunc(fields, func(f orm.FieldDescription) bool { return f.Column == flat }) {
				am.FlatIDsKey = flat
			}
		}
		meta.Associations = append(meta.Associations, am)
	}
	slices.SortFunc(meta.Associations, func(a, b controller.ScaffoldAssociationMetadata) int {
		return strings.Compare(a.Alias, b.Alias)
	})
}

// describeEntityFields converts the ORM's field descriptions, marking the
// fields whose request key is in writable and collecting into related the
// entity types the fields' JSON nests. A field the JSON leaves out nests
// nothing: the entity of a hidden association is not described.
func describeEntityFields(fields []orm.FieldDescription, writable map[string]bool, related map[reflect.Type]bool) []controller.ScaffoldFieldMetadata {
	out := make([]controller.ScaffoldFieldMetadata, 0, len(fields))
	for _, f := range fields {
		nests := f.Kind == orm.FieldAssociation || f.Kind == orm.FieldEmbedded
		shape := jsonShape(f.Type, nests, f.JSONString)
		// A request may send null wherever the type takes it; a response
		// never holds the null an omitempty leaves out.
		inputNullable := shape.Nullable
		if f.OmitEmpty {
			shape.Nullable = false
		}
		if nests && f.JSONName != "" {
			if t, ok := entityElem(f.Type); ok {
				related[t] = true
			}
		}
		out = append(out, controller.ScaffoldFieldMetadata{
			Name:          f.Name,
			Column:        f.Column,
			JSON:          f.JSONName,
			GoType:        f.Type.String(),
			Kind:          string(f.Kind),
			Nullable:      shape.Nullable,
			InputNullable: inputNullable,
			OmitEmpty:     f.OmitEmpty,
			Writable:      f.Column != "" && writable[f.Column],
			Shape:         shape,
		})
	}
	return out
}

// entityElem is the entity struct type a property of type t holds: t, what
// it points to, or the element of the slice it is.
func entityElem(t reflect.Type) (reflect.Type, bool) {
	if t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t, t.Kind() == reflect.Struct
}

// entityTypeName is the name metadata gives an entity type: its Go name
// with a capital first letter, without type arguments.
func entityTypeName(t reflect.Type) string {
	name, _, _ := strings.Cut(t.Name(), "[")
	if name == "" {
		return "Entity"
	}
	r, size := utf8.DecodeRuneInString(name)
	return string(unicode.ToUpper(r)) + name[size:]
}

var (
	jsonMarshalerType = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
	timeType          = reflect.TypeFor[time.Time]()
)

// marshalsItself reports whether encoding/json hands t's serialization to
// the type: t or *t is a json.Marshaler or an encoding.TextMarshaler.
func marshalsItself(t reflect.Type) bool {
	for _, m := range []reflect.Type{jsonMarshalerType, textMarshalerType} {
		if t.Implements(m) || reflect.PointerTo(t).Implements(m) {
			return true
		}
	}
	return false
}

// jsonShape is the JSON shape encoding/json gives a value of type t.
// entity says that t holds entities (an association property), asString
// that the field has the string option. A type whose JSON cannot be told
// from the type alone is "unknown".
func jsonShape(t reflect.Type, entity, asString bool) controller.ScaffoldTypeMetadata {
	type shape = controller.ScaffoldTypeMetadata
	if t.Kind() == reflect.Pointer {
		s := jsonShape(t.Elem(), entity, asString)
		if s.Type != "unknown" {
			s.Nullable = true
		}
		return s
	}
	if t == timeType {
		return shape{Type: "string", Format: "date-time"}
	}
	if !entity && marshalsItself(t) {
		return shape{Type: "unknown"}
	}
	switch t.Kind() {
	case reflect.String:
		return shape{Type: "string"}
	case reflect.Bool:
		if asString {
			return shape{Type: "string"}
		}
		return shape{Type: "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if asString {
			return shape{Type: "string"}
		}
		return shape{Type: "integer"}
	case reflect.Float32, reflect.Float64:
		if asString {
			return shape{Type: "string"}
		}
		return shape{Type: "number"}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 && !marshalsItself(t.Elem()) {
			return shape{Type: "string", Format: "byte", Nullable: true}
		}
		items := jsonShape(t.Elem(), entity, false)
		return shape{Type: "array", Nullable: true, Items: &items}
	case reflect.Array:
		items := jsonShape(t.Elem(), entity, false)
		return shape{Type: "array", Items: &items}
	case reflect.Struct:
		if entity {
			return shape{Type: "entity", Entity: typeKey(t)}
		}
	}
	return shape{Type: "unknown"}
}
