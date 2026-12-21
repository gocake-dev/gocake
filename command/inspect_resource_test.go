package command_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
)

// inspectResource runs `cake inspect --resource` and decodes its JSON.
func inspectResource(t *testing.T, cmd *command.InspectCommand, name string) (command.InspectResource, string) {
	t.Helper()
	code, out, errOut := runInspect(t, cmd, "--resource", name, "--json")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("inspect --resource %s --json = %d, stderr %q", name, code, errOut)
	}
	var res command.InspectResource
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	return res, out
}

func routeLines(routes []command.InspectResourceRoute) []string {
	out := make([]string, 0, len(routes))
	for _, r := range routes {
		line := r.Method + " " + r.URI + " " + r.Action
		if r.Dynamic {
			line += " dynamic"
		}
		out = append(out, line)
	}
	return out
}

func TestInspectResourceExactScaffold(t *testing.T) {
	cmd := command.NewInspectCommand(buildContractApp("contract_unused"), nil, nil)
	res, raw := inspectResource(t, cmd, "Items")

	if res.SchemaVersion != 1 || res.GoCakeVersion == "" || res.Name != "Items" || !strings.Contains(res.Type, "contractItemsController") {
		t.Fatalf("unexpected header: %+v", res)
	}
	e := res.Entity
	if e == nil || e.Name != "Item" || e.Table != "items" || e.Alias != "Items" || e.PrimaryKey != "id" {
		t.Fatalf("unexpected entity: %+v", e)
	}
	writable := map[string][]string{}
	for _, f := range e.Fields {
		writable[f.Column] = f.Writable
		if f.JSON == "" || f.GoType == "" {
			t.Errorf("field %+v lacks its JSON key or Go type", f)
		}
	}
	if !slices.Equal(writable["name"], []string{"add", "edit"}) || !slices.Equal(writable["done"], []string{"add", "edit"}) || len(writable["id"]) != 0 {
		t.Errorf("unexpected writable fields: %v", writable)
	}
	if e.Fields[0].Column != "id" {
		t.Errorf("fields must keep the declared order, got %+v", e.Fields)
	}

	want := []string{
		"GET /api/v1/items index",
		"POST /api/v1/items add",
		"GET /api/v1/items/{id} view",
		"PUT /api/v1/items/{id} edit",
		"PATCH /api/v1/items/{id} edit",
		"DELETE /api/v1/items/{id} delete",
	}
	var fixed []string
	for _, line := range routeLines(res.Routes) {
		if strings.HasSuffix(line, " dynamic") {
			// The fallback routes reach every controller: reported as the
			// templates they are, never as concrete registrations.
			if !strings.Contains(line, "{controller}") {
				t.Errorf("dynamic route without its placeholder: %s", line)
			}
			continue
		}
		fixed = append(fixed, line)
	}
	if !slices.Equal(fixed, want) {
		t.Errorf("routes = %q, want %q", fixed, want)
	}

	s := res.Scaffold
	if s == nil || !s.JSON || !s.StrictJSON || !s.DeleteNoContent || !s.AllowPublicWrites ||
		!slices.Equal(s.AddFields, []string{"name", "done"}) || !slices.Equal(s.EditFields, []string{"name", "done"}) ||
		!slices.Equal(s.Writes, []string{"add", "edit", "delete"}) || len(s.Filters) != 2 || s.Hooks.Authorize {
		t.Fatalf("unexpected scaffold: %+v", s)
	}
	if !slices.Equal(res.Warnings, []string{"public_writes"}) {
		t.Errorf("warnings = %v", res.Warnings)
	}
	for _, key := range []string{`"excludeFields": []`, `"readAssociations": []`, `"associations": []`, `"customActions": []`} {
		if !strings.Contains(raw, key) {
			t.Errorf("empty collection must be [] (%s):\n%s", key, raw)
		}
	}
	for _, leak := range []string{"contract_unused", "secret", "DATABASE_URL"} {
		if strings.Contains(raw, leak) {
			t.Errorf("report leaks %q", leak)
		}
	}
}

func TestInspectResourcePrefixedAssociationsAndWarnings(t *testing.T) {
	cmd := command.NewInspectCommand(buildContractApp("contract_unused"), nil, nil)

	admin, _ := inspectResource(t, cmd, "Admin/Items")
	if admin.Name != "Admin/Items" || !slices.Equal(admin.Scaffold.Writes, []string{"add", "edit"}) ||
		!slices.Equal(admin.Scaffold.AddFields, []string{"name"}) || !slices.Equal(admin.Scaffold.EditFields, []string{"done"}) ||
		!admin.Scaffold.Hooks.Authorize || len(admin.Warnings) != 0 {
		t.Fatalf("unexpected Admin/Items: %+v scaffold %+v", admin, admin.Scaffold)
	}
	for _, line := range routeLines(admin.Routes) {
		if !strings.Contains(line, "/admin/") {
			t.Errorf("Admin/Items lists a route of another prefix: %s", line)
		}
	}
	if len(admin.Routes) == 0 {
		t.Error("Admin/Items lists no routes")
	}

	categories, _ := inspectResource(t, cmd, "Categories")
	if !slices.Equal(categories.Warnings, []string{"writes_disabled"}) || len(categories.Scaffold.Writes) != 0 {
		t.Errorf("read-only scaffold: warnings %v writes %v", categories.Warnings, categories.Scaffold.Writes)
	}
	if len(categories.Associations) != 2 || categories.Associations[0].Alias != "Children" || categories.Associations[1].Type != "belongsTo" {
		t.Errorf("unexpected associations: %+v", categories.Associations)
	}

	notes, raw := inspectResource(t, cmd, "Notes")
	if !slices.Contains(notes.Warnings, "custom_action_override") || !slices.Equal(notes.CustomActions, []string{"delete", "stats"}) {
		t.Errorf("Notes declares its own actions: %+v warnings %v", notes.CustomActions, notes.Warnings)
	}
	if slices.Contains(notes.Warnings, "missing_association_options") || !notes.Scaffold.Hooks.AssociationOptions {
		t.Errorf("Notes has AssociationOptions: %v", notes.Warnings)
	}
	for _, f := range notes.Entity.Fields {
		if f.Column == "secret" {
			t.Errorf("hidden field serialized:\n%s", raw)
		}
	}
}

type resourceOrder struct {
	orm.Entity
	ID         int               `json:"id"`
	Number     string            `json:"number"`
	CustomerID int               `json:"customer_id"`
	Customer   *resourceCustomer `json:"customer,omitempty"`
}

type resourceCustomer struct {
	orm.Entity
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type resourceOrdersController struct {
	controller.BaseController
	*scaffold.Scaffold[resourceOrder]
}

// Index overrides the scaffold's index.
func (c *resourceOrdersController) Index(context.Context) error { return nil }

// BeforeScaffold makes the served fields dynamic.
func (c *resourceOrdersController) BeforeScaffold(context.Context, string) (bool, error) {
	return true, nil
}

// buildResourceApp registers a plugin controller under a prefix, an ordinary
// controller reached by a dynamic route, and a controller whose constructor
// panics.
func buildResourceApp(built map[string]int) *contractApp {
	orders := orm.NewTable[resourceOrder](orm.TableConfig{Alias: "Orders", Table: "orders", Connection: "resource_unused"})
	customers := orm.NewTable[resourceCustomer](orm.TableConfig{Alias: "Customers", Table: "customers", Connection: "resource_unused"})
	orm.AddBelongsTo(orders, "Customers", customers, orm.BelongsToConfig{ForeignKey: []string{"customer_id"}, Property: "customer"})

	routes := routing.NewRouteCollection()
	b := routing.NewRouteBuilder(routes, "/", nil)
	b.Connect("/store/{action}/*", map[string]string{"controller": "Store"}, routing.RouteOptions{})
	b.Connect("/store", map[string]string{"controller": "Store", "action": "index"}, routing.RouteOptions{Methods: []string{"GET"}})
	b.Plugin("Billing", nil, func(pb *routing.RouteBuilder) {
		pb.Prefix("Admin", nil, func(admin *routing.RouteBuilder) {
			admin.Resources("Orders", routing.ResourceOptions{ID: routing.IDPattern}, nil)
		})
	})

	factory := controller.NewFactory().
		Register("Store", func() controller.Controller {
			built["Store"]++
			return &inspectRegularController{}
		}).
		Register("Billing.Admin/Orders", func() controller.Controller {
			built["Orders"]++
			s := scaffold.NewAPI(orders)
			s.Writes, s.AllowPublicWrites = scaffold.AllowAllWrites, true
			s.FormFields = []string{"number", "customer_id"}
			return &resourceOrdersController{Scaffold: s}
		}).
		Register("Broken", func() controller.Controller {
			built["Broken"]++
			panic("constructor must not run")
		})
	return &contractApp{routes: routes, controllers: factory}
}

func TestInspectResourcePluginQualifiedAndOrdinary(t *testing.T) {
	built := map[string]int{}
	cmd := command.NewInspectCommand(buildResourceApp(built), nil, nil)

	orders, _ := inspectResource(t, cmd, "Billing.Admin/Orders")
	if orders.Name != "Billing.Admin/Orders" || orders.Entity == nil || orders.Entity.Name != "Order" || len(orders.Routes) != 6 {
		t.Fatalf("unexpected plugin resource: %+v routes %v", orders, routeLines(orders.Routes))
	}
	for _, line := range routeLines(orders.Routes) {
		if !strings.Contains(line, "/billing/admin/orders") {
			t.Errorf("unexpected plugin route: %s", line)
		}
	}
	wantWarnings := []string{"public_writes", "missing_association_options", "dynamic_fields", "custom_action_override"}
	if !slices.Equal(orders.Warnings, wantWarnings) {
		t.Errorf("warnings = %v, want %v", orders.Warnings, wantWarnings)
	}
	// The allowlist names a foreign key and the scaffold has no
	// AssociationOptions: add and edit answer 403, so neither they, their
	// fields nor the association are reported as writable.
	if len(orders.Associations) != 1 || orders.Associations[0].Writable || orders.Associations[0].Target != "Customers" {
		t.Errorf("unexpected associations: %+v", orders.Associations)
	}
	if !slices.Equal(orders.Scaffold.Writes, []string{"delete"}) || len(orders.Scaffold.AddFields) != 0 || len(orders.Scaffold.EditFields) != 0 {
		t.Errorf("writes = %v, add %v, edit %v; want delete alone", orders.Scaffold.Writes, orders.Scaffold.AddFields, orders.Scaffold.EditFields)
	}
	for _, f := range orders.Entity.Fields {
		if len(f.Writable) != 0 {
			t.Errorf("field %s is writable by %v", f.Column, f.Writable)
		}
	}

	// An exact lookup constructs the selected controller and no other.
	if built["Broken"] != 0 || built["Store"] != 0 {
		t.Fatalf("exact lookup constructed other controllers: %v", built)
	}

	store, raw := inspectResource(t, cmd, "Store")
	if store.Entity != nil || store.Scaffold != nil || !strings.Contains(raw, `"entity": null`) || !strings.Contains(raw, `"scaffold": null`) {
		t.Fatalf("an ordinary controller has no entity or scaffold:\n%s", raw)
	}
	if !slices.Equal(store.CustomActions, []string{"exportCsv", "index"}) {
		t.Errorf("customActions = %v", store.CustomActions)
	}
	if got, want := routeLines(store.Routes), []string{"GET /store index", "* /store/{action}/* {action} dynamic"}; !slices.Equal(got, want) {
		t.Errorf("routes = %q, want %q", got, want)
	}
	if built["Broken"] != 0 {
		t.Fatalf("exact lookup constructed the panicking controller")
	}

	// Case-insensitive names and unique aliases resolve; a panicking
	// candidate of an alias lookup is passed over.
	for query, want := range map[string]string{
		"store":                "Store",
		"billing.admin/orders": "Billing.Admin/Orders",
		"orders":               "Billing.Admin/Orders",
		"order":                "Billing.Admin/Orders",
		"Order":                "Billing.Admin/Orders",
	} {
		if res, _ := inspectResource(t, cmd, query); res.Name != want {
			t.Errorf("--resource %s resolved to %s, want %s", query, res.Name, want)
		}
	}
}

func TestInspectResourceUnknownAndAmbiguous(t *testing.T) {
	cmd := command.NewInspectCommand(buildContractApp("contract_unused"), nil, nil)
	for _, c := range []struct {
		query, want string
	}{
		{"Nope", `Unknown resource "Nope". Candidates: Admin/Items, Categories, Items, Notes`},
		{"items", `Ambiguous resource "items". Candidates: Admin/Items, Items`},
		{"item", `Ambiguous resource "item". Candidates: Admin/Items, Items`},
		{"", `Unknown resource "". Candidates: Admin/Items, Categories, Items, Notes`},
	} {
		for _, extra := range [][]string{nil, {"--json"}, {"--openapi"}, {"--ts-types"}} {
			code, out, errOut := runInspect(t, cmd, append([]string{"--resource", c.query}, extra...)...)
			if code != console.CodeError || out != "" || !strings.Contains(errOut, c.want) {
				t.Errorf("inspect -r %q %v = %d, stdout %q, stderr %q; want %q", c.query, extra, code, out, errOut, c.want)
			}
		}
	}
	// A unique alias resolves where the controller name is ambiguous.
	if res, _ := inspectResource(t, cmd, "note"); res.Name != "Notes" {
		t.Errorf("--resource note resolved to %s", res.Name)
	}

	code, out, errOut := runInspect(t, command.NewInspectCommand(nil, nil, nil), "-r", "Items")
	if code != console.CodeError || out != "" || !strings.Contains(errOut, "no controllers") {
		t.Errorf("inspect -r without controllers = %d, %q, %q", code, out, errOut)
	}
}

func TestInspectResourceFlagsAreExclusive(t *testing.T) {
	cmd := command.NewInspectCommand(buildContractApp("contract_unused"), nil, nil)
	for _, argv := range [][]string{
		{"--resource", "Items", "--summary"},
		{"-r", "Items", "--connection", "default"},
		{"-r", "Items", "-c", "other", "--json"},
		{"-r", "Items", "--openapi", "--json"},
		{"-r", "Items", "--openapi", "--ts-types"},
	} {
		code, out, errOut := runInspect(t, cmd, argv...)
		if code != console.CodeError || out != "" || !strings.Contains(errOut, "cannot be combined") {
			t.Errorf("inspect %v = %d, stdout %q, stderr %q; want a usage error", argv, code, out, errOut)
		}
	}
}

func TestInspectResourceTextIsCompact(t *testing.T) {
	cmd := command.NewInspectCommand(buildContractApp("contract_unused"), nil, nil)
	code, out, errOut := runInspect(t, cmd, "-r", "Items")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("inspect -r Items = %d, stderr %q", code, errOut)
	}
	for _, want := range []string{
		"Items · Item · items · PK id · JSON\n",
		"GET     /api/v1/items",
		"DELETE  /api/v1/items/{id}",
		"\nAdd: name done\n",
		"\nEdit: name done\n",
		"\nWrites: add edit delete (public)\n",
		"\nJSON: strict=true delete=204 validation=422\n",
		"\nWarnings: public_writes",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("text misses %q:\n%s", want, out)
		}
	}
	for _, name := range []string{"Items", "Admin/Items", "Categories", "Notes"} {
		_, out, _ := runInspect(t, cmd, "-r", name)
		// About 800 tokens.
		if len(out) == 0 || len(out) > 3200 {
			t.Errorf("inspect -r %s is %d bytes, want 1..3200:\n%s", name, len(out), out)
		}
	}
}

func TestInspectResourceNarrowsContracts(t *testing.T) {
	cmd := command.NewInspectCommand(buildContractApp("contract_unused"), nil, nil)

	code, out, _ := runInspect(t, cmd, "--resource", "Notes", "--openapi")
	if code != console.CodeSuccess {
		t.Fatalf("inspect -r Notes --openapi = %d", code)
	}
	var doc struct {
		Paths map[string]any `json:"paths"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("invalid OpenAPI JSON: %v", err)
	}
	if len(doc.Paths) == 0 {
		t.Fatal("no paths for Notes")
	}
	for path := range doc.Paths {
		if !strings.HasPrefix(path, "/api/v1/notes") {
			t.Errorf("--resource Notes --openapi describes %s", path)
		}
	}

	code, ts, _ := runInspect(t, cmd, "-r", "Categories", "--ts-types")
	if code != console.CodeSuccess || !strings.Contains(ts, "CategoryResponse") || strings.Contains(ts, "ItemResponse") {
		t.Errorf("inspect -r Categories --ts-types = %d:\n%s", code, ts)
	}
}

// A targeted inspection reads no database: it succeeds when the connection
// cannot be opened and creates no database file.
func TestInspectResourceTouchesNoDatabase(t *testing.T) {
	t.Cleanup(func() { datasource.Drop("default") })
	datasource.Drop("default")
	dir := t.TempDir()
	sqlitePath := filepath.Join(dir, "missing", "app.sqlite")
	cfg, err := datasource.ParseDSN("sqlite:///" + sqlitePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig("default", cfg); err != nil {
		t.Fatal(err)
	}

	built := map[string]int{}
	src := migrations.NewSource().Add(20260101000000, &inspectMigOne{})
	cmd := command.NewInspectCommand(buildResourceApp(built), nil, src)
	for _, argv := range [][]string{
		{"-r", "Billing.Admin/Orders", "--json"},
		{"-r", "Billing.Admin/Orders"},
		{"-r", "Billing.Admin/Orders", "--openapi"},
		{"-r", "Billing.Admin/Orders", "--ts-types"},
	} {
		code, out, errOut := runInspect(t, cmd, argv...)
		if code != console.CodeSuccess || out == "" {
			t.Fatalf("inspect %v = %d, stderr %q", argv, code, errOut)
		}
		if strings.Contains(out, "migrations") || strings.Contains(out, "sqlite") {
			t.Errorf("inspect %v reports the database:\n%s", argv, out)
		}
	}
	if built["Broken"] != 0 {
		t.Errorf("the panicking controller was constructed")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("targeted inspection wrote files: %v (err %v)", entries, err)
	}
}
