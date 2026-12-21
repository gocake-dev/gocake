package command

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/controller"
)

// renderTSTypes writes the TypeScript declarations of the report's
// scaffolded resources: per resource, in controller order, the entity, its
// create and update requests and its two envelopes; then the nested
// entities by name and the types every resource shares. Types only: no
// client, no runtime code.
func renderTSTypes(report InspectReport) string {
	m := newContractModel(report.Controllers)
	var decls []string
	for _, res := range m.resources {
		if res.ownsEntity {
			decls = append(decls, m.tsEntity(res.entity, res.meta.Fields, res.meta.EntityCustomJSON))
		}
		if res.hasCreate() {
			decls = append(decls, m.tsInput(res.createSchema(), res, res.meta.EffectiveAddFields))
		}
		if res.hasUpdate() {
			decls = append(decls, m.tsInput(res.updateSchema(), res, res.meta.EffectiveEditFields))
		}
		decls = append(decls,
			tsInterface(res.responseSchema(), tsMember(res.itemKey, false, res.entity)),
			tsInterface(res.listResponseSchema(), tsMember(res.listKey, false, res.entity+"[]"), tsMember("paging", false, schemaPaging)),
		)
	}
	for _, e := range m.entities {
		decls = append(decls, m.tsEntity(e.name, e.meta.Fields, e.meta.CustomJSON))
	}
	decls = append(decls,
		tsInterface(schemaPaging,
			tsMember("page", false, "number"),
			tsMember("per_page", false, "number"),
			tsMember("count", false, "number"),
			tsMember("total_count", false, "number"),
			tsMember("page_count", false, "number"),
			tsMember("has_prev", false, "boolean"),
			tsMember("has_next", false, "boolean"),
		),
		"export type "+schemaValidationNode+" =\n  | string\n  | "+schemaValidationNode+"[]\n  | { [key: string]: "+schemaValidationNode+" };\n",
		// An index signature, not Record<string, ...>: an entity named
		// Record declares an interface that would shadow the utility type.
		tsInterface(schemaValidationErrors, tsMember("errors", false, "{ [key: string]: "+schemaValidationNode+" }")),
	)
	return strings.Join(decls, "\n")
}

var tsIdentifier = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// tsMember is one property line of an interface; a name that is not an
// identifier is quoted.
func tsMember(name string, optional bool, typ string) string {
	if !tsIdentifier.MatchString(name) {
		name = strconv.Quote(name)
	}
	if optional {
		name += "?"
	}
	return "  " + name + ": " + typ + ";\n"
}

func tsInterface(name string, members ...string) string {
	return "export interface " + name + " {\n" + strings.Join(members, "") + "}\n"
}

// tsEntity declares an entity's JSON; an entity that marshals itself is
// unknown.
func (m *contractModel) tsEntity(name string, fields []controller.ScaffoldFieldMetadata, customJSON bool) string {
	if customJSON {
		return "export type " + name + " = unknown;\n"
	}
	var members []string
	for _, f := range fields {
		if f.JSON != "" {
			members = append(members, tsMember(f.JSON, f.OmitEmpty, m.tsShape(f.Shape)))
		}
	}
	return tsInterface(name, members...)
}

// tsInput declares an add or edit request: every accepted key, optional.
// It is the request's shape, not the response's: a pointer field takes
// null, and a belongsToMany its IDs, or null for none, nested or flat.
func (m *contractModel) tsInput(name string, res *contractResource, keys []string) string {
	var members []string
	for _, key := range res.inputKeys(keys) {
		typ := "unknown"
		switch {
		case key.nestedIDs:
			typ = "{ _ids: (number | string)[] | null }"
		case key.flatIDs:
			typ = "(number | string)[] | null"
		case key.ok:
			typ = m.tsShape(inputShape(key.field))
		}
		members = append(members, tsMember(key.name, true, typ))
	}
	return tsInterface(name, members...)
}

// tsShape is the TypeScript type of a value's JSON shape.
func (m *contractModel) tsShape(s controller.ScaffoldTypeMetadata) string {
	typ := "unknown"
	switch s.Type {
	case "string", "boolean":
		typ = s.Type
	case "integer", "number":
		typ = "number"
	case "array":
		items := "unknown"
		if s.Items != nil {
			items = m.tsShape(*s.Items)
		}
		if strings.Contains(items, " ") {
			items = "(" + items + ")"
		}
		typ = items + "[]"
	case "entity":
		if name, ok := m.schemas[s.Entity]; ok {
			typ = name
		}
	}
	if s.Nullable && typ != "unknown" {
		typ += " | null"
	}
	return typ
}
