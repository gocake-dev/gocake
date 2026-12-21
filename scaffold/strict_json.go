package scaffold

import (
	"database/sql"
	"encoding/json"
	"mime"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/validation"
)

// The rules of the errors a strict JSON write reports, and their messages.
// A message never holds a submitted value.
const (
	ruleUnknownField       = "unknownField"
	ruleNotWritable        = "notWritable"
	ruleInvalidAssociation = "invalidAssociation"
	ruleInvalidType        = "invalidType"

	msgUnknownField       = "This field is not recognized."
	msgNotWritable        = "This field cannot be set."
	msgInvalidAssociation = "The association data is not valid."
	msgInvalidType        = "The value has the wrong type for this field."
)

// strictJSON decodes and checks the body of a JSON add or edit when
// StrictJSON is set, before formData selects the writable fields and
// BeforeMarshal adds the server's own. It writes no response. A request
// that is not JSON (415), whose body is too large (413) or is not one JSON
// object (400) is the returned error: these say nothing about the resource.
// The refused properties are the returned errors, by property; they name
// the resource's fields, so the caller answers with them only once the
// request is authorized. The decoded object, without the refused
// properties, becomes the request's body.
func (s *Scaffold[E]) strictJSON(r *request, entity *E) (validation.Errors, error) {
	if !s.StrictJSON || !r.json {
		return nil, nil
	}
	req := r.c.Request()
	if !isJSONMediaType(req.HeaderLine("Content-Type")) {
		return nil, cakehttp.NewHTTPError(http.StatusUnsupportedMediaType, "The request body must be JSON (Content-Type: application/json).")
	}
	raw, err := cakehttp.BindJSON[json.RawMessage](req)
	if err != nil {
		return nil, err
	}
	if trimmed := strings.TrimSpace(string(raw)); !strings.HasPrefix(trimmed, "{") {
		return nil, cakehttp.NewBadRequestError("The JSON request body must be an object.")
	}
	body, err := cakehttp.DecodeJSON(raw, cakehttp.FormLimits{})
	if err != nil {
		return nil, cakehttp.NewBadRequestError("The JSON request body is not valid.")
	}
	errs := s.strictErrors(r, entity, body)
	for property := range errs {
		delete(body, property)
	}
	r.body = body
	if len(errs) == 0 {
		return nil, nil
	}
	return errs, nil
}

// isJSONMediaType reports whether a Content-Type names JSON:
// application/json or a "type/subtype+json" structured syntax, whatever its
// parameters. A value without a type and a subtype ("foo+json") is none.
func isJSONMediaType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	if mediaType == "application/json" {
		return true
	}
	typ, subtype, ok := strings.Cut(mediaType, "/")
	if !ok || typ == "" || strings.Contains(subtype, "/") {
		return false
	}
	name, structured := strings.CutSuffix(subtype, "+json")
	return structured && name != ""
}

// strictErrors are the errors of the properties of body a strict write
// refuses, by property. When entity is non-nil (edit), instance-specific
// Accessible rules on that loaded entity are evaluated.
func (s *Scaffold[E]) strictErrors(r *request, entity *E, body map[string]any) validation.Errors {
	// writable holds what formData would take: the form's controls, a
	// belongsToMany's flat "<singular>_ids" list and the custom fields.
	// The value says whether the property is association data and of what
	// shape.
	const (
		plain = iota
		foreignKey
		nestedIDs
		flatIDs
	)
	writable := map[string]int{}
	for _, in := range s.inputs(r, nil) {
		property, ids := strings.CutSuffix(in.Field, "._ids")
		if !ids {
			// A field the entity's Accessible closes is never marshalled:
			// it is not writable, whatever the allowlist names.
			if s.entityAccessibleFor(entity, property) {
				writable[property] = plain
			}
			continue
		}
		writable[property] = nestedIDs
		if alt := utility.Singularize(property) + "_ids"; alt != property && !hasColumnNamed(r.columns, alt) {
			writable[alt] = flatIDs
		}
	}
	if r.customWritable() {
		writable[r.customCol] = plain
	}
	known := map[string]bool{}
	columnTypes := map[string]string{}
	for _, col := range r.columns {
		known[col.Name] = true
		columnTypes[col.Name] = col.Type
	}
	goTypes := map[string]reflect.Type{}
	if fields, err := orm.DescribeFields[E](); err == nil {
		for _, f := range fields {
			if f.Column != "" {
				known[f.Column] = true
			}
			if f.Kind == orm.FieldColumn || f.Kind == orm.FieldVirtual {
				goTypes[f.Column] = f.Type
			}
		}
	}
	for _, a := range r.assocs {
		known[a.Property()] = true
		switch a.Type() {
		case orm.ManyToOne:
			if _, ok := writable[a.info.ForeignKey]; ok {
				writable[a.info.ForeignKey] = foreignKey
			}
		case orm.ManyToMany:
			known[utility.Singularize(a.Property())+"_ids"] = true
		}
	}

	// The custom-fields column holds an object by design.
	customField := func(property string) bool {
		return r.customWritable() && property == r.customCol
	}
	errs := validation.Errors{}
	refuse := func(property, rule, message string) {
		errs[property] = validation.FieldErrors{{Rule: rule, Message: message}}
	}
	for property, value := range body {
		shape, ok := writable[property]
		switch {
		case !ok && known[property]:
			refuse(property, ruleNotWritable, msgNotWritable)
		case !ok:
			refuse(property, ruleUnknownField, msgUnknownField)
		case shape == foreignKey && isContainer(value),
			shape == nestedIDs && !isIDsObject(value),
			shape == flatIDs && !isIDList(value):
			refuse(property, ruleInvalidAssociation, msgInvalidAssociation)
		case shape == plain && !customField(property) &&
			!scalarAccepts(goTypes[property], columnTypes[property], value):
			refuse(property, ruleInvalidType, msgInvalidType)
		}
	}
	return errs
}

// entityAccessible reports whether a zero entity's static access rules
// (Accessible) let request data set the column or virtual field named name.
func (s *Scaffold[E]) entityAccessible(name string) bool {
	return s.entityAccessibleFor(nil, name)
}

// entityAccessibleFor reports whether entity's access rules (or a zero entity
// when entity is nil) let request data set the column or virtual field named name.
func (s *Scaffold[E]) entityAccessibleFor(entity *E, name string) bool {
	if entity == nil {
		entity = new(E)
	}
	return orm.IsAccessible(entity, name)
}

// temporalColumnTypes are the column types the ORM also marshals from an
// object of date parts ({"year": ..., "month": ..., "day": ...}).
var temporalColumnTypes = []string{
	schema.TypeDate, schema.TypeDatetime, schema.TypeDatetimeFractional, schema.TypeTime,
	schema.TypeTimestamp, schema.TypeTimestampFractional, schema.TypeTimestampTimezone,
}

var (
	sqlScannerType = reflect.TypeFor[sql.Scanner]()
	dbDateType     = reflect.TypeFor[database.Date]()
)

// unwrapSQLNull unwraps database/sql.Null* scalar wrapper types (sql.NullInt64,
// sql.NullString, sql.NullTime, sql.Null[T], etc.) to their inner value type.
func unwrapSQLNull(t reflect.Type) (reflect.Type, bool) {
	if t.Kind() != reflect.Struct || t.PkgPath() != "database/sql" || !strings.HasPrefix(t.Name(), "Null") {
		return nil, false
	}
	for i := range t.NumField() {
		f := t.Field(i)
		if f.IsExported() && f.Name != "Valid" {
			return f.Type, true
		}
	}
	return nil, false
}

// scalarAccepts reports whether a field of Go type t, stored in a column of
// columnType, can take the decoded JSON value v as far as its shape goes.
// A scalar field (a boolean, a number, a string, a time, a database/sql.Null*
// wrapper around one, or a pointer to one) takes no array, and no object unless
// it is a valid structured temporal parts object accepted by the database type
// marshaller: otherwise the ORM would marshal such a value to the field's zero
// value. Any other field (a JSON column, a map, a slice, a custom type that
// scans itself) is the type's own to judge.
func scalarAccepts(t reflect.Type, columnType string, v any) bool {
	if t == nil || !isContainer(v) || columnType == schema.TypeJSON {
		return true
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if inner, ok := unwrapSQLNull(t); ok {
		t = inner
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
	} else if t != timeType && t != dbDateType && reflect.PointerTo(t).Implements(sqlScannerType) {
		return true
	}
	temporal := t == timeType || t == dbDateType || slices.Contains(temporalColumnTypes, columnType)
	scalar := false
	switch t.Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		scalar = true
	}
	if !scalar && !temporal {
		return true
	}
	m, isObject := v.(map[string]any)
	if !isObject || !temporal {
		return false
	}
	return validTemporalPartsObject(t, columnType, m)
}

var allowedTemporalPartKeys = map[string]bool{
	"year": true, "month": true, "day": true,
	"hour": true, "minute": true, "second": true, "microsecond": true,
	"meridian": true, "timezone": true,
}

// validTemporalPartsObject verifies that m is a non-empty structured temporal
// object containing only recognized date/time part keys that the corresponding
// database type marshaller accepts without falling back to nil/zero.
func validTemporalPartsObject(t reflect.Type, columnType string, m map[string]any) bool {
	if len(m) == 0 {
		return false
	}
	for k, val := range m {
		if !allowedTemporalPartKeys[k] || isContainer(val) {
			return false
		}
	}
	switch {
	case t == dbDateType || columnType == schema.TypeDate:
		_, ok := database.NewDateType(schema.TypeDate).Marshal(m).(database.Date)
		return ok
	case columnType == schema.TypeTime:
		return database.NewTimeType(schema.TypeTime).Marshal(m) != nil
	default:
		_, ok := database.NewDateTimeType(schema.TypeDatetime).Marshal(m).(time.Time)
		return ok
	}
}

// isContainer reports whether a decoded JSON value is an object or an array.
func isContainer(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}

// isIDList reports whether a decoded JSON value is a list of IDs: an array
// (or null, for none) holding no object or array. Whether the IDs are
// among the association's options is validateAssociations' to say.
func isIDList(v any) bool {
	if v == nil {
		return true
	}
	list, ok := v.([]any)
	return ok && !slices.ContainsFunc(list, isContainer)
}

// isIDsObject reports whether a decoded JSON value is the one shape a
// belongsToMany property takes: {"_ids": [...]} and nothing else.
func isIDsObject(v any) bool {
	object, ok := v.(map[string]any)
	if !ok || len(object) != 1 {
		return false
	}
	ids, ok := object["_ids"]
	return ok && isIDList(ids)
}
