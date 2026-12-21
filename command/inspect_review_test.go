package command_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/controller"
	alphamodel "github.com/gocake-dev/gocake/internal/typeidtest/alpha/model"
	betamodel "github.com/gocake-dev/gocake/internal/typeidtest/beta/model"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
)

type permissionNotesController struct {
	controller.BaseController
	*scaffold.Scaffold[contractNote]
}

// buildPermissionApp registers scaffolds whose configuration and effective
// write permissions differ: a read-only starter with FormFields, a public
// scaffold that writes associations without AssociationOptions, and one
// with both AllowPublicWrites and Authorize (and a ScopeMember).
func buildPermissionApp() *contractApp {
	const connection = "permission_unused"
	items := orm.NewTable[contractItem](orm.TableConfig{Alias: "Items", Table: "items", Connection: connection})
	tags := orm.NewTable[contractTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connection})
	notes := orm.NewTable[contractNote](orm.TableConfig{Alias: "Notes", Table: "notes", Connection: connection})
	orm.AddBelongsTo(notes, "Items", items, orm.BelongsToConfig{ForeignKey: []string{"item_id"}, Property: "item"})
	orm.AddBelongsToMany(notes, "Tags", tags, orm.BelongsToManyConfig{JoinTable: "notes_tags", ForeignKey: "note_id", TargetForeignKey: "tag_id", Property: "tags"})

	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).Scope("/api/v1", nil, func(v1 *routing.RouteBuilder) {
		for _, name := range []string{"Starters", "Loose", "Guarded"} {
			v1.Resources(name, routing.ResourceOptions{ID: routing.IDPattern}, nil)
		}
	})
	factory := controller.NewFactory().
		Register("Starters", func() controller.Controller {
			// What `gocake new` generates: an allowlist, and no Writes.
			s := scaffold.NewAPI(items)
			s.FormFields = []string{"name", "done"}
			return &contractItemsController{Scaffold: s}
		}).
		Register("Loose", func() controller.Controller {
			s := scaffold.NewAPI(notes)
			s.Writes, s.AllowPublicWrites = scaffold.AllowAllWrites, true
			s.FormFields = []string{"body", "item_id", "tags"}
			return &permissionNotesController{Scaffold: s}
		}).
		Register("Guarded", func() controller.Controller {
			s := scaffold.NewAPI(items)
			s.Writes, s.AllowPublicWrites = scaffold.AllowAllWrites, true
			s.FormFields = []string{"name"}
			s.Authorize = func(context.Context, controller.Controller, string, *contractItem) error { return nil }
			s.ScopeMember = func(_ context.Context, _ controller.Controller, _ string, q *orm.Query[contractItem]) (*orm.Query[contractItem], error) {
				return q, nil
			}
			return &contractAdminItemsController{Scaffold: s}
		})
	return &contractApp{routes: routes, controllers: factory}
}

// contractPaths decodes the paths and schema names of an OpenAPI export.
func contractPaths(t *testing.T, out string) (paths map[string]map[string]json.RawMessage, schemas []string) {
	t.Helper()
	var doc struct {
		Paths      map[string]map[string]json.RawMessage `json:"paths"`
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("invalid OpenAPI JSON: %v\n%s", err, out)
	}
	for name := range doc.Components.Schemas {
		schemas = append(schemas, name)
	}
	slices.Sort(schemas)
	return doc.Paths, schemas
}

// The resource report and the contracts say what the scaffold really
// serves, not what its fields are configured to.
func TestInspectReportsEffectiveWritePermissions(t *testing.T) {
	app := buildPermissionApp()
	cmd := command.NewInspectCommand(app, nil, nil)

	// A read-only scaffold with FormFields: no writable field, no write.
	starter, _ := inspectResource(t, cmd, "Starters")
	if len(starter.Scaffold.Writes) != 0 || len(starter.Scaffold.AddFields) != 0 || len(starter.Scaffold.EditFields) != 0 ||
		!slices.Equal(starter.Warnings, []string{"writes_disabled"}) {
		t.Errorf("read-only starter: %+v warnings %v", starter.Scaffold, starter.Warnings)
	}
	for _, f := range starter.Entity.Fields {
		if len(f.Writable) != 0 {
			t.Errorf("read-only starter: field %s is writable by %v", f.Column, f.Writable)
		}
	}

	// Writable associations without AssociationOptions: add and edit
	// answer 403 and are not advertised; delete is served.
	loose, _ := inspectResource(t, cmd, "Loose")
	if !slices.Equal(loose.Scaffold.Writes, []string{"delete"}) || len(loose.Scaffold.AddFields) != 0 || len(loose.Scaffold.EditFields) != 0 {
		t.Errorf("missing association options: %+v", loose.Scaffold)
	}
	if !slices.Equal(loose.Warnings, []string{"public_writes", "missing_association_options"}) {
		t.Errorf("missing association options: warnings %v", loose.Warnings)
	}
	for _, a := range loose.Associations {
		if a.Writable {
			t.Errorf("missing association options: %s is writable", a.Alias)
		}
	}

	// Authorize is not bypassed by AllowPublicWrites: the writes are not
	// public, though the flag is reported as configured.
	guarded, raw := inspectResource(t, cmd, "Guarded")
	if slices.Contains(guarded.Warnings, "public_writes") || !guarded.Scaffold.AllowPublicWrites || !guarded.Scaffold.Hooks.Authorize ||
		!slices.Equal(guarded.Scaffold.Writes, []string{"add", "edit", "delete"}) {
		t.Errorf("AllowPublicWrites with Authorize: %+v warnings %v", guarded.Scaffold, guarded.Warnings)
	}
	// ScopeMember is reported, in JSON and in text.
	if !guarded.Scaffold.HasScopeMember || !guarded.Scaffold.Hooks.ScopeMember || guarded.Scaffold.Hooks.ScopeQuery ||
		!strings.Contains(raw, `"hasScopeMember": true`) || !strings.Contains(raw, `"scopeMember": true`) {
		t.Errorf("ScopeMember is not reported:\n%s", raw)
	}
	if starter.Scaffold.HasScopeMember || starter.Scaffold.Hooks.ScopeMember {
		t.Errorf("a scaffold without ScopeMember reports one")
	}
	_, text, _ := runInspect(t, cmd, "-r", "Guarded")
	for _, want := range []string{"\nHooks: ScopeMember Authorize\n", "\nWrites: add edit delete\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("text misses %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "(public)") || strings.Contains(text, "public_writes") {
		t.Errorf("text calls an authorized scaffold public:\n%s", text)
	}
	if _, text, _ := runInspect(t, cmd, "-r", "Loose"); !strings.Contains(text, "\nWrites: delete (public)\n") {
		t.Errorf("text of the public scaffold:\n%s", text)
	}

	// The contracts hold no request schema, type or operation of a
	// disabled action.
	code, out, errOut := runContract(t, app, "--openapi")
	if code != console.CodeSuccess {
		t.Fatalf("inspect --openapi = %d, stderr %s", code, errOut)
	}
	paths, schemas := contractPaths(t, out)
	// Guarded, the first controller of the Item entity, bears its plain
	// name and is the only resource with request schemas.
	want := []string{
		"ContractTag", "ErrorBody",
		"Item", "ItemCreate", "ItemListResponse", "ItemResponse", "ItemUpdate",
		"Note", "NoteListResponse", "NoteResponse",
		"Paging",
		"StartersItemListResponse", "StartersItemResponse",
		"ValidationErrors",
	}
	if !slices.Equal(schemas, want) {
		t.Errorf("schemas = %v\nwant      %v", schemas, want)
	}
	methods := func(path string) []string {
		return slices.Sorted(func(yield func(string) bool) {
			for m := range paths[path] {
				if !yield(m) {
					return
				}
			}
		})
	}
	for path, wantMethods := range map[string][]string{
		"/api/v1/starters":      {"get"},
		"/api/v1/starters/{id}": {"get"},
		"/api/v1/loose":         {"get"},
		"/api/v1/loose/{id}":    {"delete", "get"},
		"/api/v1/guarded":       {"get", "post"},
		"/api/v1/guarded/{id}":  {"delete", "get", "patch", "put"},
	} {
		if got := methods(path); !slices.Equal(got, wantMethods) {
			t.Errorf("%s operations = %v, want %v", path, got, wantMethods)
		}
	}
	_, ts, _ := runContract(t, app, "--ts-types")
	for _, unwanted := range []string{"interface StartersItemCreate", "interface StartersItemUpdate", "interface NoteCreate", "interface NoteUpdate"} {
		if strings.Contains(ts, unwanted) {
			t.Errorf("the types declare %q for a disabled action", unwanted)
		}
	}
	if !strings.Contains(ts, "export interface ItemCreate {\n  name?: string;\n}\n") || !strings.Contains(ts, "export interface StartersItemResponse {") {
		t.Errorf("the types lack the enabled request:\n%s", ts)
	}
}

type recordEntity struct {
	orm.Entity
	ID    int    `json:"id"`
	Title string `json:"title"`
}

type recordsController struct {
	controller.BaseController
	*scaffold.Scaffold[recordEntity]
}

// tscStrict compiles source with the TypeScript compiler in strict mode
// when one is installed; without one it reports that and checks nothing.
func tscStrict(t *testing.T, source string) {
	t.Helper()
	tsc, err := exec.LookPath("tsc")
	if err != nil {
		t.Log("tsc is not installed: the strict TypeScript compilation is not run")
		return
	}
	path := filepath.Join(t.TempDir(), "types.ts")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), tsc, "--noEmit", "--strict", path).CombinedOutput(); err != nil {
		t.Errorf("tsc --noEmit --strict: %v\n%s", err, out)
	}
}

// An entity named Record declares an interface Record, which shadows
// TypeScript's Record<K, V>: the shared types must not use the utility.
func TestInspectTSTypesWithRecordEntity(t *testing.T) {
	records := orm.NewTable[recordEntity](orm.TableConfig{Alias: "Records", Table: "records", Connection: "record_unused"})
	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).Resources("Records", routing.ResourceOptions{ID: routing.IDPattern}, nil)
	factory := controller.NewFactory().Register("Records", func() controller.Controller {
		s := scaffold.NewAPI(records)
		s.Writes, s.AllowPublicWrites = scaffold.AllowAllWrites, true
		s.FormFields = []string{"title"}
		return &recordsController{Scaffold: s}
	})
	code, out, errOut := runContract(t, &contractApp{routes: routes, controllers: factory}, "--ts-types")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("inspect --ts-types = %d, stderr %s", code, errOut)
	}
	for _, want := range []string{
		"export interface Record {\n  id: number;\n  title: string;\n}\n",
		"export interface RecordResponse {\n  record: Record;\n}\n",
		"export interface ValidationErrors {\n  errors: { [key: string]: ValidationNode };\n}\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the types lack:\n%s\nin:\n%s", want, out)
		}
	}
	// No generic use of a name the export declares itself.
	if strings.Contains(out, "Record<") {
		t.Errorf("the types use Record<...> beside an interface Record:\n%s", out)
	}
	tscStrict(t, out)

	// The golden types compile as well.
	golden, err := os.ReadFile(filepath.Join("testdata", "contract", "types.golden.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(golden), "Record<") {
		t.Error("the golden types use Record<...>")
	}
	tscStrict(t, string(golden))
}

type typeIDHolder struct {
	orm.Entity
	ID    int               `json:"id"`
	Alpha *alphamodel.Item  `json:"alpha"`
	Betas []betamodel.Item  `json:"betas"`
	Other *alphamodel.Item  `json:"other,omitempty"`
	More  []*betamodel.Item `json:"more,omitempty"`
}

type alphaItemsController struct {
	controller.BaseController
	*scaffold.Scaffold[alphamodel.Item]
}

type betaItemsController struct {
	controller.BaseController
	*scaffold.Scaffold[betamodel.Item]
}

type typeIDHoldersController struct {
	controller.BaseController
	*scaffold.Scaffold[typeIDHolder]
}

// Two packages' entities of one displayed name ("model.Item") are two
// schemas, named apart deterministically, and every reference reaches its
// own.
func TestInspectContractKeysEntitiesByPackage(t *testing.T) {
	build := func(withResources bool) *contractApp {
		const connection = "typeid_unused"
		alphas := orm.NewTable[alphamodel.Item](orm.TableConfig{Alias: "Items", Table: "items", Connection: connection})
		betas := orm.NewTable[betamodel.Item](orm.TableConfig{Alias: "Items", Table: "stock_items", Connection: connection})
		holders := orm.NewTable[typeIDHolder](orm.TableConfig{Alias: "Holders", Table: "holders", Connection: connection})
		routes := routing.NewRouteCollection()
		factory := controller.NewFactory().Register("Holders", func() controller.Controller {
			return &typeIDHoldersController{Scaffold: scaffold.NewAPI(holders)}
		})
		if withResources {
			factory.Register("Items", func() controller.Controller {
				return &alphaItemsController{Scaffold: scaffold.NewAPI(alphas)}
			}).Register("Stock/Items", func() controller.Controller {
				return &betaItemsController{Scaffold: scaffold.NewAPI(betas)}
			})
		}
		return &contractApp{routes: routes, controllers: factory}
	}

	// As resources: each controller declares its own entity.
	_, out, _ := runContract(t, build(true), "--ts-types")
	for _, want := range []string{
		"export interface Item {\n  id: number;\n  name: string;\n}\n",
		"export interface StockItem {\n  id: number;\n  code: number;\n}\n",
		"export interface ItemResponse {\n  item: Item;\n}\n",
		"export interface StockItemResponse {\n  item: StockItem;\n}\n",
		"export interface StockItemListResponse {\n  items: StockItem[];\n  paging: Paging;\n}\n",
		"export interface Holder {\n  id: number;\n  alpha: Item | null;\n  betas: StockItem[] | null;\n  other?: Item;\n  more?: (StockItem | null)[];\n}\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the types lack:\n%s\nin:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "export interface Item {"); n != 1 {
		t.Errorf("Item is declared %d times", n)
	}

	// As nested entities only: the second of the name is told apart.
	_, out, _ = runContract(t, build(false), "--ts-types")
	for _, want := range []string{
		"export interface Item {\n  id: number;\n  name: string;\n}\n",
		"export interface HolderItem {\n  id: number;\n  code: number;\n}\n",
		"export interface Holder {\n  id: number;\n  alpha: Item | null;\n  betas: HolderItem[] | null;\n  other?: Item;\n  more?: (HolderItem | null)[];\n}\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the types lack:\n%s\nin:\n%s", want, out)
		}
	}
	code, openapi, _ := runContract(t, build(false), "--openapi")
	_, schemas := contractPaths(t, openapi)
	if code != console.CodeSuccess || !slices.Contains(schemas, "Item") || !slices.Contains(schemas, "HolderItem") {
		t.Errorf("inspect --openapi = %d, schemas %v", code, schemas)
	}
	for range 3 {
		if _, again, _ := runContract(t, build(false), "--ts-types"); again != out {
			t.Fatal("the names of colliding entities changed between runs")
		}
	}
}

// An alias is resolved from the registered names alone: the selected
// controller is constructed once, and no other ever is, whether the name
// resolves, is unknown or is ambiguous.
func TestInspectResourceAliasConstructsOnlyTheMatch(t *testing.T) {
	for query, want := range map[string]map[string]int{
		"Billing.Admin/Orders": {"Orders": 1},
		"billing.admin/orders": {"Orders": 1},
		"orders":               {"Orders": 1},
		"order":                {"Orders": 1},
		"Order":                {"Orders": 1},
		"Billing.Admin/Order":  {"Orders": 1},
		"billing.admin/order":  {"Orders": 1},
		"stores":               {"Store": 1},
		"store":                {"Store": 1},
	} {
		for _, extra := range [][]string{{"--json"}, nil, {"--openapi"}, {"--ts-types"}} {
			built := map[string]int{}
			cmd := command.NewInspectCommand(buildResourceApp(built), nil, nil)
			code, out, errOut := runInspect(t, cmd, append([]string{"-r", query}, extra...)...)
			if code != console.CodeSuccess || out == "" {
				t.Errorf("inspect -r %s %v = %d, stderr %q", query, extra, code, errOut)
			}
			if len(built) != len(want) || built["Orders"] != want["Orders"] || built["Store"] != want["Store"] || built["Broken"] != 0 {
				t.Errorf("inspect -r %s %v constructed %v, want %v", query, extra, built, want)
			}
		}
	}

	// An unknown name constructs nothing, the panicking controller included.
	for _, query := range []string{"nope", "Nope", "customer", "customers", "ordering", ""} {
		built := map[string]int{}
		cmd := command.NewInspectCommand(buildResourceApp(built), nil, nil)
		code, out, errOut := runInspect(t, cmd, "-r", query, "--json")
		if code != console.CodeError || out != "" || !strings.Contains(errOut, "Unknown resource") ||
			!strings.Contains(errOut, "Candidates: Billing.Admin/Orders, Broken, Store") {
			t.Errorf("inspect -r %q = %d, stdout %q, stderr %q", query, code, out, errOut)
		}
		if len(built) != 0 {
			t.Errorf("inspect -r %q constructed %v, want nothing", query, built)
		}
	}

	// The panicking controller is constructed only when it is the one asked
	// for; its alias resolves to it like any other.
	built := map[string]int{}
	cmd := command.NewInspectCommand(buildResourceApp(built), nil, nil)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("inspect -r broken did not reach the selected controller's constructor")
			}
		}()
		runInspect(t, cmd, "-r", "broken", "--json")
	}()
	if built["Broken"] != 1 || len(built) != 1 {
		t.Errorf("inspect -r broken constructed %v", built)
	}
}

// Aliases of a prefixed controller, and an ambiguous alias, construct no
// controller they do not select.
func TestInspectResourceStaticAliases(t *testing.T) {
	counts := map[string]int{}
	app := buildContractApp("contract_unused")
	factory := controller.NewFactory()
	for _, name := range []string{"Items", "Admin/Items", "Categories", "Notes"} {
		factory.Register(name, func() controller.Controller {
			counts[name]++
			switch name {
			case "Categories":
				return &contractCategoriesController{}
			case "Notes":
				return &contractNotesController{}
			case "Admin/Items":
				return &contractAdminItemsController{}
			}
			return &contractItemsController{}
		})
	}
	factory.Register("LineItems", func() controller.Controller {
		counts["LineItems"]++
		return &contractItemsController{}
	})
	cmd := command.NewInspectCommand(&contractApp{routes: app.routes, controllers: factory}, nil, nil)
	for query, want := range map[string]string{
		"admin/item":  "Admin/Items",
		"Admin/Item":  "Admin/Items",
		"admin/items": "Admin/Items",
		"category":    "Categories",
		"note":        "Notes",
		"line_items":  "LineItems",
		"line-item":   "LineItems",
		"lineItem":    "LineItems",
		"lineitems":   "LineItems",
	} {
		clear(counts)
		res, _ := inspectResource(t, cmd, query)
		if res.Name != want {
			t.Errorf("--resource %s resolved to %s, want %s", query, res.Name, want)
		}
		if len(counts) != 1 || counts[want] != 1 {
			t.Errorf("--resource %s constructed %v, want %s once", query, counts, want)
		}
	}
	for _, query := range []string{"item", "items", "ITEM"} {
		clear(counts)
		code, _, errOut := runInspect(t, cmd, "-r", query)
		if code != console.CodeError || !strings.Contains(errOut, "Ambiguous resource") || !strings.Contains(errOut, "Candidates: Admin/Items, Items") {
			t.Errorf("inspect -r %s = %d, stderr %q", query, code, errOut)
		}
		if len(counts) != 0 {
			t.Errorf("an ambiguous --resource %s constructed %v", query, counts)
		}
	}

	// Registration-time aliases allow a controller whose name differs from its
	// entity/table (e.g. "Loose" wrapping Notes) to resolve "-r note" without
	// constructing any unrelated controller.
	factory.Register("Loose", func() controller.Controller {
		counts["Loose"]++
		return &contractNotesController{}
	}).RegisterAliases("Loose", "Notes")
	// Note: "Notes" is also registered above, so alias "note" becomes ambiguous
	// unless unique; test a distinct entity alias "Memo" -> "Loose".
	factory.RegisterAliases("Loose", "Memos")
	for _, query := range []string{"memo", "memos", "Memo"} {
		clear(counts)
		res, _ := inspectResource(t, cmd, query)
		if res.Name != "Loose" {
			t.Errorf("--resource %s resolved to %s, want Loose", query, res.Name)
		}
		if len(counts) != 1 || counts["Loose"] != 1 {
			t.Errorf("--resource %s constructed %v, want Loose once", query, counts)
		}
	}
}
