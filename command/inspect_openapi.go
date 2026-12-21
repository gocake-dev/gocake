package command

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/controller"
)

// openAPIDocument is an OpenAPI 3.1 description. Its paths, operations and
// schemas are maps, which encoding/json writes in key order.
type openAPIDocument struct {
	OpenAPI    string                                  `json:"openapi"`
	Info       openAPIInfo                             `json:"info"`
	Paths      map[string]map[string]*openAPIOperation `json:"paths"`
	Components openAPIComponents                       `json:"components"`
}

type openAPIInfo struct {
	Title   string `json:"title"`
	Version string `json:"version"`
}

type openAPIComponents struct {
	Schemas map[string]openAPISchema `json:"schemas"`
}

// openAPISchema is a JSON Schema object.
type openAPISchema = map[string]any

type openAPIOperation struct {
	OperationID string                     `json:"operationId"`
	Parameters  []openAPIParameter         `json:"parameters,omitempty"`
	RequestBody *openAPIRequestBody        `json:"requestBody,omitempty"`
	Responses   map[string]openAPIResponse `json:"responses"`
	Untyped     bool                       `json:"x-gocake-untyped,omitempty"`
}

type openAPIParameter struct {
	Name        string        `json:"name"`
	In          string        `json:"in"`
	Description string        `json:"description,omitempty"`
	Required    bool          `json:"required,omitempty"`
	Schema      openAPISchema `json:"schema"`
}

type openAPIRequestBody struct {
	Required bool                        `json:"required"`
	Content  map[string]openAPIMediaType `json:"content"`
}

type openAPIResponse struct {
	Description string                      `json:"description"`
	Content     map[string]openAPIMediaType `json:"content,omitempty"`
}

type openAPIMediaType struct {
	Schema openAPISchema `json:"schema"`
}

func schemaRef(name string) openAPISchema {
	return openAPISchema{"$ref": "#/components/schemas/" + name}
}

func jsonContent(schema openAPISchema) map[string]openAPIMediaType {
	return map[string]openAPIMediaType{"application/json": {Schema: schema}}
}

// renderOpenAPI writes the OpenAPI 3.1 description of the report's
// scaffolded resources and routes as indented JSON ending in a newline. It
// returns the warnings of the routes it skipped; errs are the reasons the
// routes cannot be described at all.
func renderOpenAPI(report InspectReport) (out string, warnings, errs []string) {
	m := newContractModel(report.Controllers)
	ops, warnings, errs := contractOperations(m, report.Routes)
	if len(errs) > 0 {
		return "", warnings, errs
	}
	doc := openAPIDocument{
		OpenAPI: "3.1.0",
		Info:    openAPIInfo{Title: "GoCake API", Version: report.App.GoCakeVersion},
		Paths:   map[string]map[string]*openAPIOperation{},
	}
	doc.Components.Schemas = m.openAPISchemas()

	ids := map[string]int{}
	for _, op := range ops {
		id := strings.Join([]string{schemaIdentPath(op.controller), op.route.Action, strings.ToLower(op.method)}, "_")
		ids[id]++
		if n := ids[id]; n > 1 {
			id = fmt.Sprintf("%s_%d", id, n)
		}
		if doc.Paths[op.path] == nil {
			doc.Paths[op.path] = map[string]*openAPIOperation{}
		}
		doc.Paths[op.path][strings.ToLower(op.method)] = m.openAPIOperation(op, id)
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return "", warnings, []string{err.Error()}
	}
	return buf.String(), warnings, nil
}

// schemaIdentPath turns a registered controller name ("Blog.Admin/Posts")
// into the first part of an operation ID ("Blog_Admin_Posts").
func schemaIdentPath(name string) string {
	return strings.Trim(nonIdent.ReplaceAllString(name, "_"), "_")
}

// openAPIOperation describes op: the scaffold's contract for a typed
// operation, otherwise no more than its path parameters.
func (m *contractModel) openAPIOperation(op contractOperation, id string) *openAPIOperation {
	out := &openAPIOperation{OperationID: id}
	for _, name := range op.params {
		schema := openAPISchema{"type": "string"}
		if op.resource != nil && name == "id" {
			if pk, ok := op.resource.field(op.resource.meta.PrimaryKey); ok && pk.Shape.Type == "integer" {
				schema = openAPISchema{"type": "integer"}
			}
		}
		out.Parameters = append(out.Parameters, openAPIParameter{Name: name, In: "path", Required: true, Schema: schema})
	}
	res := op.resource
	if res == nil {
		out.Untyped = true
		out.Responses = map[string]openAPIResponse{"default": {Description: "Undocumented response"}}
		return out
	}

	item := jsonContent(schemaRef(res.responseSchema()))
	invalid := openAPIResponse{Description: "Validation failed", Content: jsonContent(schemaRef(schemaValidationErrors))}
	// The scaffold answers a missing member and a refused delete itself,
	// with {"error": ...}.
	notFound := openAPIResponse{Description: "Not found", Content: jsonContent(schemaRef(schemaErrorBody))}
	body := func(schema string, defined bool) *openAPIRequestBody {
		if !defined {
			return nil
		}
		return &openAPIRequestBody{Required: true, Content: jsonContent(schemaRef(schema))}
	}
	switch op.action {
	case "index":
		out.Parameters = append(out.Parameters,
			openAPIParameter{Name: "page", In: "query", Schema: openAPISchema{"type": "integer", "minimum": 1}},
			openAPIParameter{Name: "limit", In: "query", Schema: openAPISchema{"type": "integer", "minimum": 1}},
			openAPIParameter{Name: "sort", In: "query", Schema: openAPISchema{"type": "string"}},
			openAPIParameter{Name: "direction", In: "query", Schema: openAPISchema{"type": "string", "enum": []string{"asc", "desc"}}},
		)
		filters := slices.Clone(res.meta.Filters)
		slices.SortFunc(filters, func(a, b controller.ScaffoldFilterMetadata) int { return strings.Compare(a.Param, b.Param) })
		for _, f := range filters {
			out.Parameters = append(out.Parameters, openAPIParameter{
				Name: f.Param, In: "query", Schema: openAPISchema{"type": "string"},
				Description: fmt.Sprintf("Filters by %s (%s).", f.Field, f.Mode),
			})
		}
		out.Responses = map[string]openAPIResponse{
			"200": {Description: "OK", Content: jsonContent(schemaRef(res.listResponseSchema()))},
			"400": {Description: "Bad request"},
			// The application's error handler writes this one.
			"404": {Description: "Page out of range"},
		}
	case "view":
		out.Responses = map[string]openAPIResponse{
			"200": {Description: "OK", Content: item},
			"404": notFound,
		}
	case "add":
		out.RequestBody = body(res.createSchema(), res.hasCreate())
		out.Responses = map[string]openAPIResponse{
			"201": {Description: "Created", Content: item},
			"400": {Description: "Bad request"},
			"422": invalid,
		}
	case "edit":
		out.RequestBody = body(res.updateSchema(), res.hasUpdate())
		out.Responses = map[string]openAPIResponse{
			"200": {Description: "OK", Content: item},
			"400": {Description: "Bad request"},
			"404": notFound,
			"422": invalid,
		}
	case "delete":
		out.Responses = map[string]openAPIResponse{
			"404": notFound,
			"409": {Description: "Conflict", Content: jsonContent(schemaRef(schemaErrorBody))},
		}
		if res.meta.DeleteNoContent {
			out.Responses["204"] = openAPIResponse{Description: "Deleted"}
		} else {
			out.Responses["200"] = openAPIResponse{Description: "Deleted", Content: jsonContent(openAPISchema{
				"type":       "object",
				"properties": map[string]any{"deleted": openAPISchema{"type": "boolean"}},
				"required":   []string{"deleted"},
			})}
		}
	}
	if res.meta.StrictJSON && (op.action == "add" || op.action == "edit") {
		out.Responses["413"] = openAPIResponse{Description: "Request body too large"}
		out.Responses["415"] = openAPIResponse{Description: "Unsupported media type"}
	}
	if res.meta.HasAuthorize {
		out.Responses["401"] = openAPIResponse{Description: "Unauthorized"}
		out.Responses["403"] = openAPIResponse{Description: "Forbidden"}
	}
	return out
}

// openAPISchemas are the component schemas: per resource the entity, its
// create and update requests and its two envelopes, then the nested
// entities and the schemas every resource shares.
func (m *contractModel) openAPISchemas() map[string]openAPISchema {
	schemas := map[string]openAPISchema{
		schemaPaging: {
			"type": "object",
			"properties": map[string]any{
				"page":        openAPISchema{"type": "integer"},
				"per_page":    openAPISchema{"type": "integer"},
				"count":       openAPISchema{"type": "integer"},
				"total_count": openAPISchema{"type": "integer"},
				"page_count":  openAPISchema{"type": "integer"},
				"has_prev":    openAPISchema{"type": "boolean"},
				"has_next":    openAPISchema{"type": "boolean"},
			},
			"required": []string{"count", "has_next", "has_prev", "page", "page_count", "per_page", "total_count"},
		},
		// What the scaffold answers a missing member (404) and a refused
		// delete (409) with; a delete the entity's rules refuse also holds
		// their errors.
		schemaErrorBody: {
			"type": "object",
			"properties": map[string]any{
				"error": openAPISchema{"type": "string"},
				"errors": openAPISchema{
					"type":                 "object",
					"additionalProperties": openAPISchema{"type": []string{"string", "array", "object"}},
				},
			},
			"required": []string{"error"},
		},
		schemaValidationErrors: {
			"type": "object",
			"properties": map[string]any{
				"errors": openAPISchema{
					"type":                 "object",
					"additionalProperties": openAPISchema{"type": []string{"string", "array", "object"}},
				},
			},
			"required": []string{"errors"},
		},
	}
	for _, res := range m.resources {
		if res.ownsEntity {
			schemas[res.entity] = m.openAPIEntity(res.meta.Fields, res.meta.EntityCustomJSON)
		}
		if res.hasCreate() {
			schemas[res.createSchema()] = m.openAPIInput(res, res.meta.EffectiveAddFields)
		}
		if res.hasUpdate() {
			schemas[res.updateSchema()] = m.openAPIInput(res, res.meta.EffectiveEditFields)
		}
		schemas[res.responseSchema()] = openAPISchema{
			"type":       "object",
			"properties": map[string]any{res.itemKey: schemaRef(res.entity)},
			"required":   []string{res.itemKey},
		}
		required := []string{res.listKey, "paging"}
		slices.Sort(required)
		schemas[res.listResponseSchema()] = openAPISchema{
			"type": "object",
			"properties": map[string]any{
				res.listKey: openAPISchema{"type": "array", "items": schemaRef(res.entity)},
				"paging":    schemaRef(schemaPaging),
			},
			"required": required,
		}
	}
	for _, e := range m.entities {
		schemas[e.name] = m.openAPIEntity(e.meta.Fields, e.meta.CustomJSON)
	}
	return schemas
}

// openAPIEntity is the schema of an entity's JSON: its serialized fields,
// required unless an omitempty or omitzero option may leave them out. An
// entity that marshals itself is unconstrained.
func (m *contractModel) openAPIEntity(fields []controller.ScaffoldFieldMetadata, customJSON bool) openAPISchema {
	if customJSON {
		return openAPISchema{}
	}
	props := map[string]any{}
	required := []string{}
	for _, f := range fields {
		if f.JSON == "" {
			continue
		}
		props[f.JSON] = m.openAPIShape(f.Shape)
		if !f.OmitEmpty {
			required = append(required, f.JSON)
		}
	}
	slices.Sort(required)
	schema := openAPISchema{"type": "object", "properties": props}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

// openAPIInput is the schema of an add or edit request: the accepted
// request keys, none required, closed when the scaffold is strict. It is
// the request's shape, not the response's: a pointer field takes null, and
// a belongsToMany its IDs, or null for none, nested or flat.
func (m *contractModel) openAPIInput(res *contractResource, keys []string) openAPISchema {
	props := map[string]any{}
	ids := func() openAPISchema {
		return openAPISchema{"type": []string{"array", "null"}, "items": openAPISchema{"type": []string{"integer", "string"}}}
	}
	for _, key := range res.inputKeys(keys) {
		switch {
		case key.nestedIDs:
			props[key.name] = openAPISchema{
				"type":                 "object",
				"properties":           map[string]any{"_ids": ids()},
				"required":             []string{"_ids"},
				"additionalProperties": false,
			}
		case key.flatIDs:
			props[key.name] = ids()
		case key.ok:
			props[key.name] = m.openAPIShape(inputShape(key.field))
		default:
			props[key.name] = openAPISchema{}
		}
	}
	schema := openAPISchema{"type": "object", "properties": props}
	if res.meta.StrictJSON {
		schema["additionalProperties"] = false
	}
	return schema
}

// openAPIShape is the schema of a value's JSON shape. A nested entity is a
// reference, so a recursive entity is not expanded.
func (m *contractModel) openAPIShape(s controller.ScaffoldTypeMetadata) openAPISchema {
	nullable := func(schema openAPISchema) openAPISchema {
		if !s.Nullable {
			return schema
		}
		if t, ok := schema["type"].(string); ok {
			schema["type"] = []string{t, "null"}
			return schema
		}
		return openAPISchema{"anyOf": []any{schema, openAPISchema{"type": "null"}}}
	}
	switch s.Type {
	case "string":
		schema := openAPISchema{"type": "string"}
		switch s.Format {
		case "byte":
			schema["contentEncoding"] = "base64"
		case "":
		default:
			schema["format"] = s.Format
		}
		return nullable(schema)
	case "boolean", "integer", "number":
		return nullable(openAPISchema{"type": s.Type})
	case "array":
		items := openAPISchema{}
		if s.Items != nil {
			items = m.openAPIShape(*s.Items)
		}
		return nullable(openAPISchema{"type": "array", "items": items})
	case "entity":
		if name, ok := m.schemas[s.Entity]; ok {
			return nullable(schemaRef(name))
		}
	}
	return openAPISchema{}
}
