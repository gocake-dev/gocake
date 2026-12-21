package command

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/utility"
)

// Names of the schemas every contract export shares.
const (
	schemaPaging           = "Paging"
	schemaErrorBody        = "ErrorBody"
	schemaValidationErrors = "ValidationErrors"
	schemaValidationNode   = "ValidationNode"
)

// contractResource is one scaffolded controller of a contract export.
type contractResource struct {
	info controller.Info
	meta *controller.ScaffoldMetadata
	// base names the resource's schemas ("Item": ItemCreate, ItemResponse,
	// ...); entity is the schema of its entity, which another resource of
	// the same entity type may have named.
	base, entity string
	// ownsEntity reports that the resource is the one that declares entity.
	ownsEntity bool
	// itemKey and listKey are the envelope keys of one entity and of the
	// index's list, as the scaffold names them.
	itemKey, listKey string
}

func (r *contractResource) createSchema() string       { return r.base + "Create" }
func (r *contractResource) updateSchema() string       { return r.base + "Update" }
func (r *contractResource) responseSchema() string     { return r.base + "Response" }
func (r *contractResource) listResponseSchema() string { return r.base + "ListResponse" }

// hasCreate and hasUpdate report that the scaffold serves the action and
// its request has fields: a disabled write has no request schema.
func (r *contractResource) hasCreate() bool {
	return slices.Contains(r.meta.WritableActions, "add") && len(r.meta.EffectiveAddFields) > 0
}

func (r *contractResource) hasUpdate() bool {
	return slices.Contains(r.meta.WritableActions, "edit") && len(r.meta.EffectiveEditFields) > 0
}

// entityKey identifies the resource's entity type: its fully qualified
// key, or the displayed Go type of metadata that has none.
func (r *contractResource) entityKey() string {
	return cmp.Or(r.meta.EntityKey, r.meta.EntityType)
}

// contractInputKey is one key of an add or edit request.
type contractInputKey struct {
	name string
	// field is the entity field the key sets; ok is false for a key that
	// is no described field.
	field controller.ScaffoldFieldMetadata
	ok    bool
	// ids says that the key takes a belongsToMany's IDs: nested as
	// {"_ids": [...]} under the property, or flat under the association's
	// FlatIDsKey.
	nestedIDs, flatIDs bool
}

// inputKeys are the request keys of an add or edit that accepts fields, in
// their order; the flat IDs key of a belongsToMany follows its property.
func (r *contractResource) inputKeys(fields []string) []contractInputKey {
	var out []contractInputKey
	for _, name := range fields {
		f, ok := r.field(name)
		key := contractInputKey{name: name, field: f, ok: ok, nestedIDs: ok && f.Kind == "association"}
		out = append(out, key)
		for _, a := range r.meta.Associations {
			if key.nestedIDs && a.Property == name && a.FlatIDsKey != "" {
				out = append(out, contractInputKey{name: a.FlatIDsKey, flatIDs: true})
			}
		}
	}
	return out
}

// inputShape is the JSON shape a request gives the field: the field's own,
// null wherever the type takes it, whatever omitempty does to responses.
func inputShape(f controller.ScaffoldFieldMetadata) controller.ScaffoldTypeMetadata {
	shape := f.Shape
	shape.Nullable = f.InputNullable
	return shape
}

// field returns the entity field whose request key is column.
func (r *contractResource) field(column string) (controller.ScaffoldFieldMetadata, bool) {
	for _, f := range r.meta.Fields {
		if f.Column == column && column != "" {
			return f, true
		}
	}
	return controller.ScaffoldFieldMetadata{}, false
}

// contractEntity is an entity type a resource's JSON nests, under the
// schema name the contract gives it.
type contractEntity struct {
	name string
	meta controller.ScaffoldEntityMetadata
}

// contractModel is what the OpenAPI and TypeScript exports share: the
// scaffolded resources in controller order, the nested entities in name
// order, and the schema name of every entity type, by the key that
// identifies the type: two packages' types of one displayed name
// ("model.Item") are two schemas.
type contractModel struct {
	resources []*contractResource
	entities  []contractEntity
	schemas   map[string]string
}

// newContractModel names the schemas of the scaffolded controllers. Two
// resources of one entity name are told apart by plugin and prefix (then
// by controller); a name still taken gets a number.
func newContractModel(controllers []controller.Info) *contractModel {
	m := &contractModel{schemas: map[string]string{}}
	used := map[string]bool{schemaPaging: true, schemaErrorBody: true, schemaValidationErrors: true, schemaValidationNode: true}
	// reserve returns names[0], or the first later candidate, that is free
	// together with every suffixed form; numbered when none is.
	reserve := func(suffixes []string, candidates ...string) string {
		free := func(name string) bool {
			return !slices.ContainsFunc(suffixes, func(suffix string) bool { return used[name+suffix] })
		}
		name := ""
		for _, c := range candidates {
			if free(c) {
				name = c
				break
			}
		}
		for n := 2; name == ""; n++ {
			if c := candidates[len(candidates)-1] + strconv.Itoa(n); free(c) {
				name = c
			}
		}
		for _, suffix := range suffixes {
			used[name+suffix] = true
		}
		return name
	}

	count := map[string]int{}
	for _, info := range controllers {
		if info.Scaffold != nil && info.Scaffold.EntityName != "" {
			count[info.Scaffold.EntityName]++
		}
	}
	resourceSuffixes := []string{"", "Create", "Update", "Response", "ListResponse"}
	for _, info := range controllers {
		meta := info.Scaffold
		if meta == nil || meta.EntityName == "" {
			continue
		}
		short := info.Name[strings.LastIndexAny(info.Name, "./")+1:]
		entityName := schemaIdent(meta.EntityName)
		qualifier := schemaIdent(info.Plugin) + schemaIdent(info.Prefix)
		candidates := []string{entityName, qualifier + entityName, qualifier + schemaIdent(short) + entityName}
		if count[meta.EntityName] > 1 && qualifier != "" {
			candidates = candidates[1:]
		}
		res := &contractResource{
			info:    info,
			meta:    meta,
			base:    reserve(resourceSuffixes, candidates...),
			itemKey: utility.Variable(utility.Singularize(meta.TableAlias)),
			listKey: utility.Variable(short),
		}
		m.resources = append(m.resources, res)
	}
	// An entity type has one schema, declared by the resource that bears
	// the entity's plain name, or else by the first.
	owners := map[string]*contractResource{}
	for _, res := range m.resources {
		owner, ok := owners[res.entityKey()]
		if !ok || owner.base != schemaIdent(owner.meta.EntityName) && res.base == schemaIdent(res.meta.EntityName) {
			owners[res.entityKey()] = res
		}
	}
	for _, res := range m.resources {
		owner := owners[res.entityKey()]
		res.entity, res.ownsEntity = owner.base, owner == res
		m.schemas[res.entityKey()] = owner.base
	}
	for _, res := range m.resources {
		for _, e := range res.meta.Entities {
			key := cmp.Or(e.Key, e.GoType)
			if _, ok := m.schemas[key]; ok {
				continue
			}
			name := reserve([]string{""}, schemaIdent(e.Name), res.base+schemaIdent(e.Name))
			m.schemas[key] = name
			m.entities = append(m.entities, contractEntity{name: name, meta: e})
		}
	}
	slices.SortFunc(m.entities, func(a, b contractEntity) int { return strings.Compare(a.name, b.name) })
	return m
}

// resource returns the scaffolded resource registered as name.
func (m *contractModel) resource(name string) *contractResource {
	for _, r := range m.resources {
		if r.info.Name == name {
			return r
		}
	}
	return nil
}

var nonIdent = regexp.MustCompile(`[^A-Za-z0-9]+`)

// schemaIdent turns a name ("Admin/Api", "line_items") into the upper
// camel case identifier schema names are made of.
func schemaIdent(name string) string {
	var b strings.Builder
	for _, part := range nonIdent.Split(name, -1) {
		if part == "" {
			continue
		}
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	out := b.String()
	if out != "" && out[0] >= '0' && out[0] <= '9' {
		out = "N" + out
	}
	return out
}

// contractOperation is one HTTP operation of a contract: a route and
// method, typed when a scaffold serves it with a known contract.
type contractOperation struct {
	path, method string
	route        InspectRoute
	controller   string
	// resource and action ("index", "view", "add", "edit", "delete") are
	// set for a typed scaffold operation.
	resource *contractResource
	action   string
	params   []string
}

var pathParam = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// openAPIMethods are the HTTP methods an OpenAPI path item can hold.
var openAPIMethods = []string{"GET", "PUT", "POST", "DELETE", "OPTIONS", "HEAD", "PATCH", "TRACE"}

// typedMethods are the methods a JSON scaffold serves each action with.
var typedMethods = map[string][]string{
	"index":  {"GET"},
	"view":   {"GET"},
	"add":    {"POST"},
	"edit":   {"PUT", "PATCH", "POST"},
	"delete": {"DELETE", "POST"},
}

// scaffoldAction is the scaffold action a routed action name is served by.
func scaffoldAction(action string) (string, bool) {
	switch action {
	case "index", "list":
		return "index", true
	case "view":
		return "view", true
	case "add", "create":
		return "add", true
	case "edit", "update":
		return "edit", true
	case "delete":
		return "delete", true
	}
	return "", false
}

// contractOperations turns the routes into operations, one per route and
// method, ordered by path and method. Routes that name no concrete
// operation (a wildcard path, a controller or action taken from the URL,
// no HTTP method) are skipped with a warning; a scaffold's disabled write
// is left out. Two routes answering one method and path are an error.
func contractOperations(m *contractModel, routes []InspectRoute) (ops []contractOperation, warnings, errs []string) {
	seen := map[string]InspectRoute{}
	for _, route := range routes {
		label := fmt.Sprintf("route %q (%s)", route.Name, route.URI)
		params := []string{}
		for _, match := range pathParam.FindAllStringSubmatch(route.URI, -1) {
			params = append(params, match[1])
		}
		dynamic := slices.ContainsFunc(params, func(p string) bool {
			return slices.Contains([]string{"controller", "action", "plugin", "prefix"}, p)
		})
		switch {
		case strings.Contains(route.URI, "*"):
			warnings = append(warnings, "skipped "+label+": wildcard path")
			continue
		case dynamic || route.Controller == "" || route.Action == "":
			warnings = append(warnings, "skipped "+label+": the controller or action is not fixed by the route")
			continue
		case len(route.Methods) == 0:
			warnings = append(warnings, "skipped "+label+": the route names no HTTP method")
			continue
		}
		name := route.Controller
		if route.Prefix != "" {
			name = route.Prefix + "/" + name
		}
		if route.Plugin != "" {
			name = route.Plugin + "." + name
		}
		res := m.resource(name)
		for _, method := range route.Methods {
			method = strings.ToUpper(method)
			if !slices.Contains(openAPIMethods, method) {
				warnings = append(warnings, fmt.Sprintf("skipped %s: OpenAPI has no %s operation", label, method))
				continue
			}
			op := contractOperation{path: route.URI, method: method, route: route, controller: name, params: params}
			if res != nil && !slices.Contains(res.meta.OverriddenActions, route.Action) {
				if action, ok := scaffoldAction(route.Action); ok {
					isWrite := action == "add" || action == "edit" || action == "delete"
					if isWrite && !slices.Contains(res.meta.WritableActions, action) {
						// The scaffold answers 403: not part of the contract.
						continue
					}
					if slices.Contains(typedMethods[action], method) {
						op.resource, op.action = res, action
					}
				}
			}
			key := method + " " + route.URI
			if prev, dup := seen[key]; dup {
				errs = append(errs, fmt.Sprintf("duplicate operation %s: routes %q (%s.%s) and %q (%s.%s) answer it; restrict their methods or remove one",
					key, prev.Name, prev.Controller, prev.Action, route.Name, route.Controller, route.Action))
				continue
			}
			seen[key] = route
			ops = append(ops, op)
		}
	}
	slices.SortStableFunc(ops, func(a, b contractOperation) int {
		if c := strings.Compare(a.path, b.path); c != 0 {
			return c
		}
		return strings.Compare(a.method, b.method)
	})
	return ops, warnings, errs
}
