package command

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
)

// inspectResourceSchemaVersion is the version of the InspectResource JSON
// contract.
const inspectResourceSchemaVersion = 1

// Warnings of an InspectResource.
const (
	warnWritesDisabled            = "writes_disabled"
	warnPublicWrites              = "public_writes"
	warnMissingAssociationOptions = "missing_association_options"
	warnDynamicFields             = "dynamic_fields"
	warnCustomActionOverride      = "custom_action_override"
)

// InspectResource is the report of one controller that `cake inspect
// --resource` prints: the entity and effective scaffold configuration of a
// scaffolded controller, its routes and its own actions. It is read from
// the controller and the routes alone; no database is touched.
type InspectResource struct {
	SchemaVersion int    `json:"schemaVersion"`
	GoCakeVersion string `json:"gocakeVersion"`
	// Name is the registered controller name ("Billing.Admin/Subscriptions"),
	// Type its Go type.
	Name string `json:"name"`
	Type string `json:"type"`
	// Entity and Scaffold are null for a controller without a scaffold.
	Entity *InspectResourceEntity `json:"entity"`
	Routes []InspectResourceRoute `json:"routes"`
	// CustomActions are the actions the controller declares itself.
	CustomActions []string                     `json:"customActions"`
	Scaffold      *InspectResourceScaffold     `json:"scaffold"`
	Associations  []InspectResourceAssociation `json:"associations"`
	// Warnings are static findings: "writes_disabled", "public_writes",
	// "missing_association_options", "dynamic_fields" and
	// "custom_action_override".
	Warnings []string `json:"warnings"`
}

// InspectResourceEntity describes the entity a scaffolded controller serves.
type InspectResourceEntity struct {
	Name       string                 `json:"name"`
	Table      string                 `json:"table"`
	Alias      string                 `json:"alias"`
	PrimaryKey string                 `json:"primaryKey"`
	Fields     []InspectResourceField `json:"fields"`
}

// InspectResourceField is one serialized column of the entity, in
// declaration order. Writable names the write actions ("add", "edit") whose
// requests may set it.
type InspectResourceField struct {
	Column   string   `json:"column"`
	JSON     string   `json:"json"`
	GoType   string   `json:"goType"`
	Writable []string `json:"writable"`
}

// InspectResourceRoute is one method of a route that leads to the
// controller. Method is "*" for a route that names no method. Dynamic
// reports that the controller or action is taken from the URL, in which
// case Action is the placeholder ("{action}") rather than a concrete name.
type InspectResourceRoute struct {
	Method  string `json:"method"`
	URI     string `json:"uri"`
	Action  string `json:"action"`
	Dynamic bool   `json:"dynamic,omitempty"`
}

// InspectResourceHooks reports which scaffold callbacks are installed.
type InspectResourceHooks struct {
	ScopeQuery         bool `json:"scopeQuery"`
	ScopeMember        bool `json:"scopeMember"`
	Authorize          bool `json:"authorize"`
	BeforeMarshal      bool `json:"beforeMarshal"`
	AfterSave          bool `json:"afterSave"`
	AssociationOptions bool `json:"associationOptions"`
}

// InspectResourceScaffold is the effective scaffold configuration: the
// write actions actually served (Writes) and the fields their requests may
// set, which are empty for an action that is not served. AllowPublicWrites
// is the configured flag; it serves writes to anyone only without an
// Authorize hook, which the "public_writes" warning reports.
type InspectResourceScaffold struct {
	JSON              bool                                `json:"json"`
	AddFields         []string                            `json:"addFields"`
	EditFields        []string                            `json:"editFields"`
	ExcludeFields     []string                            `json:"excludeFields"`
	Filters           []controller.ScaffoldFilterMetadata `json:"filters"`
	Hooks             InspectResourceHooks                `json:"hooks"`
	Writes            []string                            `json:"writes"`
	AllowPublicWrites bool                                `json:"allowPublicWrites"`
	ReadAssociations  []string                            `json:"readAssociations"`
	DeleteNoContent   bool                                `json:"deleteNoContent"`
	StrictJSON        bool                                `json:"strictJSON"`
	// HasScopeMember reports that member lookups (view, edit, delete) run
	// through the scaffold's ScopeMember rather than its ScopeQuery.
	HasScopeMember bool `json:"hasScopeMember"`
}

// InspectResourceAssociation describes one association of the scaffolded
// table.
type InspectResourceAssociation struct {
	Alias      string `json:"alias"`
	Type       string `json:"type"`
	Property   string `json:"property"`
	ForeignKey string `json:"foreignKey,omitempty"`
	Target     string `json:"target,omitempty"`
	Readable   bool   `json:"readable"`
	Writable   bool   `json:"writable"`
}

// resourceSelection is the controller --resource resolved to, with the
// routes that lead to it.
type resourceSelection struct {
	info   controller.Info
	routes []routing.RouteParser
}

// selectResource resolves query to one registered controller: the exact
// registered name, else the full or final controller name compared without
// regard to case, else a unique alias of a registered name (its singular or
// plural, in any of snake, kebab, camel or lower case). The resolution
// reads the registered names alone: the selected controller is constructed
// once, to be inspected, and no other controller ever is. An unknown or
// ambiguous query constructs none and returns a diagnostic that lists the
// sorted candidates.
func (c *InspectCommand) selectResource(ctx context.Context, query string) (*resourceSelection, string) {
	factory := c.discoverControllerFactory(ctx)
	names := factory.Names()
	if len(names) == 0 {
		return nil, fmt.Sprintf("Unknown resource %q: the application registers no controllers.", query)
	}
	name, diagnostic := resolveResourceName(factory, names, query)
	if diagnostic != "" {
		return nil, diagnostic
	}
	info, ok := factory.InspectOne(name)
	if !ok {
		return nil, unknownResource(query, names)
	}
	sel := &resourceSelection{info: info}
	if rc := c.routeCollection(); rc != nil {
		for _, r := range rc.Routes() {
			if _, ok := resourceRouteTarget(info, r); ok {
				sel.routes = append(sel.routes, r)
			}
		}
	}
	return sel, ""
}

func unknownResource(query string, names []string) string {
	return fmt.Sprintf("Unknown resource %q. Candidates: %s", query, strings.Join(names, ", "))
}

// resolveResourceName applies the resolution order of --resource to the
// sorted registered names and any static registration-time aliases. It
// constructs no controller.
func resolveResourceName(factory *controller.Factory, names []string, query string) (name, diagnostic string) {
	if query == "" {
		return "", unknownResource(query, names)
	}
	if slices.Contains(names, query) {
		return query, ""
	}
	pick := func(matches []string) (string, string, bool) {
		switch len(matches) {
		case 0:
			return "", "", false
		case 1:
			return matches[0], "", true
		}
		return "", fmt.Sprintf("Ambiguous resource %q. Candidates: %s", query, strings.Join(matches, ", ")), true
	}

	var matches []string
	for _, n := range names {
		if strings.EqualFold(n, query) || strings.EqualFold(finalControllerName(n), query) {
			matches = append(matches, n)
		}
	}
	if name, diagnostic, ok := pick(matches); ok {
		return name, diagnostic
	}

	want := aliasKey(query)
	for _, n := range names {
		aliases := nameAliases(n)
		for _, extra := range factory.Aliases(n) {
			aliases = append(aliases, nameAliases(extra)...)
		}
		if slices.ContainsFunc(aliases, func(a string) bool { return aliasKey(a) == want }) {
			matches = append(matches, n)
		}
	}
	if name, diagnostic, ok := pick(matches); ok {
		return name, diagnostic
	}
	return "", unknownResource(query, names)
}

// nameAliases are the aliases a registered controller name answers to: the
// name and its final part, each as it is, singular and plural
// ("Admin/Suppliers": "Admin/Supplier", "Suppliers", "Supplier").
func nameAliases(name string) []string {
	final := finalControllerName(name)
	scope := name[:len(name)-len(final)]
	var out []string
	for _, form := range []string{final, utility.Singularize(final), utility.Pluralize(final)} {
		out = append(out, form)
		if scope != "" {
			out = append(out, scope+form)
		}
	}
	return out
}

// finalControllerName is the controller name without plugin and prefix.
func finalControllerName(name string) string {
	return name[strings.LastIndexAny(name, "./")+1:]
}

// aliasKey folds an alias for comparison: "line_items", "line-items",
// "LineItems" and "lineItems" are one key.
func aliasKey(s string) string {
	return strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(s))
}

// resourceRouteTarget reports whether r leads to the controller of info,
// and if so whether the controller or the action comes from the URL.
func resourceRouteTarget(info controller.Info, r routing.RouteParser) (dynamic, ok bool) {
	d := r.Defaults()
	template := r.Template()
	dynamicAction := strings.Contains(template, "{action}")
	if d["controller"] == "" {
		// A fallback route such as "/{controller}/{action}/*" reaches the
		// controller when its plugin and prefix are the route's.
		fixedScope := !strings.Contains(template, "{plugin}") && !strings.Contains(template, "{prefix}")
		return true, strings.Contains(template, "{controller}") && fixedScope &&
			d["plugin"] == info.Plugin && d["prefix"] == info.Prefix
	}
	name, valid := controller.ControllerName(&routing.Params{
		Plugin: d["plugin"], Prefix: d["prefix"], Controller: d["controller"],
	})
	return dynamicAction, valid && name == info.Name
}

// methodRank orders HTTP methods the way a resource is read: reads, then
// writes, then the rest.
func methodRank(method string) int {
	if i := slices.Index([]string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}, method); i >= 0 {
		return i
	}
	if method == "*" {
		return 100
	}
	return 50
}

// resourceRoutes expands the selected routes into one record per method,
// sorted by URI, then method, then action.
func (s *resourceSelection) resourceRoutes() []InspectResourceRoute {
	out := []InspectResourceRoute{}
	for _, r := range s.routes {
		dynamic, _ := resourceRouteTarget(s.info, r)
		action := r.Defaults()["action"]
		if strings.Contains(r.Template(), "{action}") {
			action = "{action}"
		}
		methods := r.Methods()
		if len(methods) == 0 {
			methods = []string{"*"}
		}
		for _, m := range methods {
			out = append(out, InspectResourceRoute{
				Method: strings.ToUpper(m), URI: r.Template(), Action: action, Dynamic: dynamic,
			})
		}
	}
	slices.SortStableFunc(out, func(a, b InspectResourceRoute) int {
		if c := strings.Compare(a.URI, b.URI); c != 0 {
			return c
		}
		if c := methodRank(a.Method) - methodRank(b.Method); c != 0 {
			return c
		}
		if c := strings.Compare(a.Method, b.Method); c != 0 {
			return c
		}
		return strings.Compare(a.Action, b.Action)
	})
	return slices.Compact(out)
}

// contractReport is the report the OpenAPI and TypeScript exports read,
// narrowed to the selected controller and its routes.
func (s *resourceSelection) contractReport() InspectReport {
	report := InspectReport{
		App:         InspectApp{GoCakeVersion: version(), HasControllers: true, HasRoutes: len(s.routes) > 0},
		Routes:      []InspectRoute{},
		Controllers: []controller.Info{s.info},
	}
	for _, r := range s.routes {
		report.Routes = append(report.Routes, toInspectRoute(r))
	}
	return report
}

// nonNil returns s, or an empty slice for nil, so that JSON has [].
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// resource builds the report of the selected controller.
func (s *resourceSelection) resource() InspectResource {
	res := InspectResource{
		SchemaVersion: inspectResourceSchemaVersion,
		GoCakeVersion: version(),
		Name:          s.info.Name,
		Type:          s.info.Type,
		Routes:        s.resourceRoutes(),
		CustomActions: nonNil(slices.Clone(s.info.Actions)),
		Associations:  []InspectResourceAssociation{},
		Warnings:      []string{},
	}
	meta := s.info.Scaffold
	if meta == nil {
		return res
	}

	entity := &InspectResourceEntity{
		Name:       meta.EntityName,
		Table:      meta.TableName,
		Alias:      meta.TableAlias,
		PrimaryKey: meta.PrimaryKey,
		Fields:     []InspectResourceField{},
	}
	for _, f := range meta.Fields {
		// Only what the entity's JSON shows: a hidden field is not named.
		if f.Kind != "column" || f.Column == "" || f.JSON == "" {
			continue
		}
		writable := []string{}
		if slices.Contains(meta.EffectiveAddFields, f.Column) {
			writable = append(writable, "add")
		}
		if slices.Contains(meta.EffectiveEditFields, f.Column) {
			writable = append(writable, "edit")
		}
		entity.Fields = append(entity.Fields, InspectResourceField{
			Column: f.Column, JSON: f.JSON, GoType: f.GoType, Writable: writable,
		})
	}
	res.Entity = entity

	res.Scaffold = &InspectResourceScaffold{
		JSON:          meta.JSON,
		AddFields:     nonNil(slices.Clone(meta.EffectiveAddFields)),
		EditFields:    nonNil(slices.Clone(meta.EffectiveEditFields)),
		ExcludeFields: nonNil(slices.Clone(meta.ExcludeFields)),
		Filters:       nonNil(slices.Clone(meta.Filters)),
		Hooks: InspectResourceHooks{
			ScopeQuery:         meta.HasScopeQuery,
			ScopeMember:        meta.HasScopeMember,
			Authorize:          meta.HasAuthorize,
			BeforeMarshal:      meta.HasBeforeMarshal,
			AfterSave:          meta.HasAfterSave,
			AssociationOptions: meta.HasAssociationOptions,
		},
		Writes:            nonNil(slices.Clone(meta.WritableActions)),
		AllowPublicWrites: meta.AllowPublicWrites,
		ReadAssociations:  nonNil(slices.Clone(meta.ReadAssociations)),
		DeleteNoContent:   meta.DeleteNoContent,
		StrictJSON:        meta.StrictJSON,
		HasScopeMember:    meta.HasScopeMember,
	}

	for _, a := range meta.Associations {
		res.Associations = append(res.Associations, InspectResourceAssociation{
			Alias: a.Alias, Type: a.Type, Property: a.Property, ForeignKey: a.ForeignKey,
			Target: a.Target, Readable: a.Readable, Writable: a.Writable,
		})
	}

	if len(meta.WritableActions) == 0 {
		res.Warnings = append(res.Warnings, warnWritesDisabled)
	}
	// With an Authorize hook AllowPublicWrites bypasses nothing.
	if publicWrites(meta) {
		res.Warnings = append(res.Warnings, warnPublicWrites)
	}
	if len(meta.MissingAssociationOptions) > 0 {
		res.Warnings = append(res.Warnings, warnMissingAssociationOptions)
	}
	if meta.HasDynamicFields {
		res.Warnings = append(res.Warnings, warnDynamicFields)
	}
	if len(meta.OverriddenActions) > 0 {
		res.Warnings = append(res.Warnings, warnCustomActionOverride)
	}
	return res
}

// publicWrites reports that the scaffold serves a write to anyone:
// AllowPublicWrites without an Authorize hook, and a write it serves.
func publicWrites(meta *controller.ScaffoldMetadata) bool {
	return meta.AllowPublicWrites && !meta.HasAuthorize && len(meta.WritableActions) > 0
}

// renderInspectResource prints the resource report: indented JSON, or the
// compact text form.
func renderInspectResource(res InspectResource, asJSON bool, io *console.ConsoleIo) (int, error) {
	io.SetOutputAs(console.Raw)
	if asJSON {
		data, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return console.CodeError, err
		}
		io.Out(string(data))
		return console.CodeSuccess, nil
	}
	io.Out(formatInspectResource(res))
	return console.CodeSuccess, nil
}

// formatInspectResource is the compact text form of a resource report: a
// heading, the routes, then one line per non-empty aspect.
func formatInspectResource(res InspectResource) string {
	var lines []string
	head := []string{res.Name}
	if e := res.Entity; e != nil {
		head = append(head, e.Name, e.Table, "PK "+e.PrimaryKey)
		if res.Scaffold.JSON {
			head = append(head, "JSON")
		} else {
			head = append(head, "HTML+JSON")
		}
	} else {
		head = append(head, res.Type, "no scaffold")
	}
	lines = append(lines, strings.Join(head, " · "))

	methodWidth, uriWidth := 0, 0
	for _, r := range res.Routes {
		methodWidth, uriWidth = max(methodWidth, len(r.Method)), max(uriWidth, len(r.URI))
	}
	for _, r := range res.Routes {
		lines = append(lines, strings.TrimRight(fmt.Sprintf("%-*s  %-*s  %s", methodWidth, r.Method, uriWidth, r.URI, r.Action), " "))
	}
	if len(res.Routes) == 0 {
		lines = append(lines, "Routes: none")
	}

	list := func(label string, items []string) {
		if len(items) > 0 {
			lines = append(lines, label+": "+strings.Join(items, " "))
		}
	}
	list("Actions", res.CustomActions)
	if s := res.Scaffold; s != nil {
		list("Add", s.AddFields)
		list("Edit", s.EditFields)
		list("Exclude", s.ExcludeFields)
		filters := make([]string, 0, len(s.Filters))
		for _, f := range s.Filters {
			filters = append(filters, fmt.Sprintf("%s(%s=%s)", f.Field, f.Param, f.Mode))
		}
		list("Filters", filters)
		var hooks []string
		for _, h := range []struct {
			name string
			set  bool
		}{
			{"ScopeQuery", s.Hooks.ScopeQuery},
			{"ScopeMember", s.Hooks.ScopeMember},
			{"Authorize", s.Hooks.Authorize},
			{"BeforeMarshal", s.Hooks.BeforeMarshal},
			{"AfterSave", s.Hooks.AfterSave},
			{"AssociationOptions", s.Hooks.AssociationOptions},
		} {
			if h.set {
				hooks = append(hooks, h.name)
			}
		}
		list("Hooks", hooks)
		writes := "none"
		if len(s.Writes) > 0 {
			writes = strings.Join(s.Writes, " ")
		}
		if slices.Contains(res.Warnings, warnPublicWrites) {
			writes += " (public)"
		}
		lines = append(lines, "Writes: "+writes)
		list("ReadAssociations", s.ReadAssociations)
		deleteStatus := 200
		if s.DeleteNoContent {
			deleteStatus = 204
		}
		lines = append(lines, fmt.Sprintf("JSON: strict=%t delete=%d validation=422", s.StrictJSON, deleteStatus))
	}
	assocs := make([]string, 0, len(res.Associations))
	for _, a := range res.Associations {
		entry := a.Type + ":" + a.Alias
		var flags []string
		if a.Readable {
			flags = append(flags, "read")
		}
		if a.Writable {
			flags = append(flags, "write")
		}
		if len(flags) > 0 {
			entry += "(" + strings.Join(flags, ",") + ")"
		}
		assocs = append(assocs, entry)
	}
	list("Associations", assocs)
	list("Warnings", res.Warnings)
	return strings.Join(lines, "\n")
}
