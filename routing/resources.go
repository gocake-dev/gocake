package routing

import (
	"maps"
	"slices"

	"github.com/gocake-dev/gocake/utility"
)

// IDPattern matches integer ids, RouteBuilder::ID.
const IDPattern = `[0-9]+`

// UUIDPattern matches UUIDs, RouteBuilder::UUID.
const UUIDPattern = `[A-Fa-f0-9]{8}-[A-Fa-f0-9]{4}-[A-Fa-f0-9]{4}-[A-Fa-f0-9]{4}-[A-Fa-f0-9]{12}`

// ResourceRoute maps one resource method to a controller action, an entry
// of CakePHP's resource map.
type ResourceRoute struct {
	// Name identifies the mapping in ResourceOptions.Only and Actions:
	// "index", "create", "view", "update", "delete", or a Map entry's name.
	Name string
	// Action is the controller action.
	Action string
	// Methods are the HTTP methods the route answers. A Map entry without
	// any answers GET.
	Methods []string
	// Path is appended to the resource's path ("{id}"); "" is the
	// resource's path itself. A Map entry's Path is used as given:
	// CakePHP defaults a missing path to the entry's key, which a Go
	// string cannot tell from an empty one, so write Path: "delete_all".
	Path string
}

// DefaultResourceMap returns the five routes of a resource, in the order
// they are connected: index (GET), create (POST), view (GET {id}), update
// (PUT and PATCH {id}) and delete (DELETE {id}).
func DefaultResourceMap() []ResourceRoute {
	return []ResourceRoute{
		{Name: "index", Action: "index", Methods: []string{"GET"}, Path: ""},
		{Name: "create", Action: "add", Methods: []string{"POST"}, Path: ""},
		{Name: "view", Action: "view", Methods: []string{"GET"}, Path: "{id}"},
		{Name: "update", Action: "edit", Methods: []string{"PUT", "PATCH"}, Path: "{id}"},
		{Name: "delete", Action: "delete", Methods: []string{"DELETE"}, Path: "{id}"},
	}
}

// ResourceOptions configures RouteBuilder.Resources. The zero value
// connects the five default routes at the dasherized resource name.
type ResourceOptions struct {
	// ID is the pattern of the {id} placeholder; IDPattern|UUIDPattern
	// when empty.
	ID string
	// Inflect turns the resource name into its path when Path is empty;
	// utility.Dasherize when nil (utility.Underscore gives
	// "/payment_types").
	Inflect func(string) string
	// Only lists the mappings to connect by name; empty connects all.
	Only []string
	// Actions renames the action of a mapping: {"index": "showList"}.
	Actions map[string]string
	// Map adds routes after the default ones; an entry named like a
	// default one replaces it in place. Each entry's Path is used as
	// given ("" connects the resource's own path).
	Map []ResourceRoute
	// Prefix routes to the controller under this prefix, appended to the
	// scope's prefix.
	Prefix string
	// ConnectOptions are the options of every route; their Patterns,
	// Pass and Extensions win over the resource's. Their Methods are
	// ignored: each route answers its mapping's methods (in CakePHP the
	// method is a route default, which connect options cannot replace).
	ConnectOptions RouteOptions
	// Path is the resource's path instead of the inflected name.
	Path string
	// Extensions are the routes' file extensions (CakePHP's `_ext`
	// option); the builder's when empty.
	Extensions []string
}

// Resources connects REST routes for the controller name,
// RouteBuilder::resources: GET /articles (index), POST /articles (add),
// GET /articles/{id} (view), PUT and PATCH /articles/{id} (edit) and
// DELETE /articles/{id} (delete), with the id passed to the action. When
// fn is not nil it is called with a scope nested under
// /articles/{article_id}, so resources connected there are nested ones.
func (b *RouteBuilder) Resources(name string, opts ResourceOptions, fn func(*RouteBuilder)) *RouteBuilder {
	if opts.ID == "" {
		opts.ID = IDPattern + "|" + UUIDPattern
	}
	if opts.Path == "" {
		inflect := opts.Inflect
		if inflect == nil {
			inflect = utility.Dasherize
		}
		opts.Path = inflect(name)
	}
	resourceMap := DefaultResourceMap()
	for _, m := range opts.Map {
		if len(m.Methods) == 0 {
			m.Methods = []string{"GET"}
		}
		if i := slices.IndexFunc(resourceMap, func(r ResourceRoute) bool { return r.Name == m.Name }); i >= 0 {
			resourceMap[i] = m
		} else {
			resourceMap = append(resourceMap, m)
		}
	}

	prefix := opts.Prefix
	if parent, ok := b.params["prefix"]; ok && prefix != "" {
		prefix = parent + "/" + prefix
	}

	for _, m := range resourceMap {
		if len(opts.Only) > 0 && !slices.Contains(opts.Only, m.Name) {
			continue
		}
		action := m.Action
		if a, ok := opts.Actions[m.Name]; ok {
			action = a
		}
		url := "/" + opts.Path
		if m.Path != "" {
			url += "/" + m.Path
		}
		defaults := map[string]string{"controller": name, "action": action}
		if prefix != "" {
			defaults["prefix"] = prefix
		}
		ro := opts.ConnectOptions
		ro.Patterns = maps.Clone(ro.Patterns)
		if ro.Patterns == nil {
			ro.Patterns = map[string]string{}
		}
		if _, ok := ro.Patterns["id"]; !ok {
			ro.Patterns["id"] = opts.ID
		}
		if ro.Pass == nil {
			ro.Pass = []string{"id"}
		}
		ro.Methods = slices.Clone(m.Methods)
		if len(ro.Extensions) == 0 {
			ro.Extensions = slices.Clone(opts.Extensions)
		}
		b.Connect(url, defaults, ro)
	}

	if fn != nil {
		idName := utility.Singularize(utility.Underscore(name)) + "_id"
		b.Scope("/"+opts.Path+"/{"+idName+"}", nil, fn)
	}
	return b
}

// Prefix opens a scope for the routing prefix name, RouteBuilder::prefix:
// its path is the dasherized name ("/admin") unless params has "path",
// and its routes get the parameter prefix, the camelized name appended
// to the scope's prefix ("Admin/Api"). The other params are added to the
// scope's parameters.
func (b *RouteBuilder) Prefix(name string, params map[string]string, fn func(*RouteBuilder)) *RouteBuilder {
	path := "/" + utility.Dasherize(name)
	name = utility.Camelize(name, "_")
	params = maps.Clone(params)
	if params == nil {
		params = map[string]string{}
	}
	if p, ok := params["path"]; ok {
		path = p
		delete(params, "path")
	}
	if parent, ok := b.params["prefix"]; ok {
		name = parent + "/" + name
	}
	params["prefix"] = name
	return b.Scope(path, params, fn)
}
