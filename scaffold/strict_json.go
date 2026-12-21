package scaffold

import (
	"encoding/json"
	"mime"
	"net/http"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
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

	msgUnknownField       = "This field is not recognized."
	msgNotWritable        = "This field cannot be set."
	msgInvalidAssociation = "The association data is not valid."
)

// strictJSON checks the body of a JSON add or edit when StrictJSON is set,
// before formData selects the writable fields and BeforeMarshal adds the
// server's own. It reports true when it answered the request with the 422
// of the refused properties; a request that is not JSON (415) or whose
// body is not one JSON object (400) is the returned error. On success the
// decoded object becomes the request's body.
func (s *Scaffold[E]) strictJSON(r *request) (refused bool, err error) {
	if !s.StrictJSON || !r.json {
		return false, nil
	}
	req := r.c.Request()
	if !isJSONMediaType(req.HeaderLine("Content-Type")) {
		return false, cakehttp.NewHTTPError(http.StatusUnsupportedMediaType, "The request body must be JSON (Content-Type: application/json).")
	}
	raw, err := cakehttp.BindJSON[json.RawMessage](req)
	if err != nil {
		return false, err
	}
	if trimmed := strings.TrimSpace(string(raw)); !strings.HasPrefix(trimmed, "{") {
		return false, cakehttp.NewBadRequestError("The JSON request body must be an object.")
	}
	body, err := cakehttp.DecodeJSON(raw, cakehttp.FormLimits{})
	if err != nil {
		return false, cakehttp.NewBadRequestError("The JSON request body is not valid.")
	}
	if errs := s.strictErrors(r, body); len(errs) > 0 {
		return true, s.renderValidationErrors(r, errs)
	}
	r.body = body
	return false, nil
}

// isJSONMediaType reports whether a Content-Type names JSON:
// application/json or a "+json" structured syntax, whatever its parameters.
func isJSONMediaType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	return mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
}

// strictErrors are the errors of the properties of body a strict write
// refuses, by property.
func (s *Scaffold[E]) strictErrors(r *request, body map[string]any) validation.Errors {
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
			writable[property] = plain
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
	for _, col := range r.columns {
		known[col.Name] = true
	}
	if fields, err := orm.DescribeFields[E](); err == nil {
		for _, f := range fields {
			if f.Column != "" {
				known[f.Column] = true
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
		}
	}
	return errs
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
