package command_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/view"
)

type contractItem struct {
	orm.Entity
	ID       int       `json:"id"`
	Name     string    `json:"name"`
	Done     bool      `json:"done"`
	Created  time.Time `json:"created"`
	Modified time.Time `json:"modified"`
}

type contractCategory struct {
	orm.Entity
	ID       int                `json:"id"`
	ParentID *int               `json:"parent_id"`
	Name     string             `json:"name"`
	Slug     string             `json:"url-slug"`
	Parent   *contractCategory  `json:"parent,omitempty"`
	Children []contractCategory `json:"children,omitempty"`
}

type contractTag struct {
	orm.Entity
	ID    int    `json:"id"`
	Label string `json:"label"`
}

type contractNote struct {
	orm.Entity
	ID     int           `json:"id"`
	ItemID int           `json:"item_id"`
	Body   string        `json:"body"`
	Pinned *bool         `json:"pinned"`
	Rating *int          `json:"rating,omitempty"`
	Secret string        `json:"-"`
	Item   *contractItem `json:"item,omitempty"`
	Tags   []contractTag `json:"tags"`
}

type contractItemsController struct {
	controller.BaseController
	*scaffold.Scaffold[contractItem]
}

type contractAdminItemsController struct {
	controller.BaseController
	*scaffold.Scaffold[contractItem]
}

type contractCategoriesController struct {
	controller.BaseController
	*scaffold.Scaffold[contractCategory]
}

// contractNotesController overrides the scaffold's delete and adds an
// action of its own.
type contractNotesController struct {
	controller.BaseController
	*scaffold.Scaffold[contractNote]
}

func (c *contractNotesController) Delete(context.Context, string) error { return nil }
func (c *contractNotesController) Stats(context.Context) error          { return nil }

type contractApp struct {
	routes      *routing.RouteCollection
	controllers *controller.Factory
}

func (a *contractApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return q.Add(
		routing.NewRoutingMiddleware(a.routes),
		cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
	)
}

func (a *contractApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.controllers.Handle(req)
}
func (a *contractApp) ControllerFactory() *controller.Factory    { return a.controllers }
func (a *contractApp) RouteCollection() *routing.RouteCollection { return a.routes }

// buildContractApp is an application with a strict headless Items API, a
// prefixed controller of the same entity, a recursive entity and a
// controller that overrides a scaffold action. Its tables use connection,
// which only the HTTP test defines: the exports never open it.
func buildContractApp(connection string) *contractApp {
	items := orm.NewTable[contractItem](orm.TableConfig{Alias: "Items", Table: "items", Connection: connection})
	categories := orm.NewTable[contractCategory](orm.TableConfig{Alias: "Categories", Table: "categories", Connection: connection})
	tags := orm.NewTable[contractTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: connection})
	notes := orm.NewTable[contractNote](orm.TableConfig{Alias: "Notes", Table: "notes", Connection: connection})
	orm.AddBelongsTo(categories, "Parents", categories, orm.BelongsToConfig{ForeignKey: []string{"parent_id"}, Property: "parent"})
	orm.AddHasMany(categories, "Children", categories, orm.HasManyConfig{ForeignKey: []string{"parent_id"}, Property: "children"})
	orm.AddBelongsTo(notes, "Items", items, orm.BelongsToConfig{ForeignKey: []string{"item_id"}, Property: "item"})
	orm.AddBelongsToMany(notes, "Tags", tags, orm.BelongsToManyConfig{JoinTable: "notes_tags", ForeignKey: "note_id", TargetForeignKey: "tag_id", Property: "tags"})

	routes := routing.NewRouteCollection()
	b := routing.NewRouteBuilder(routes, "/", nil)
	b.Scope("/api/v1", nil, func(v1 *routing.RouteBuilder) {
		v1.Resources("Items", routing.ResourceOptions{ID: routing.IDPattern}, nil)
		v1.Resources("Categories", routing.ResourceOptions{ID: routing.IDPattern}, nil)
		v1.Connect("/notes/stats", map[string]string{"controller": "Notes", "action": "stats"}, routing.RouteOptions{Methods: []string{"GET"}})
		v1.Resources("Notes", routing.ResourceOptions{ID: routing.IDPattern}, nil)
	})
	b.Prefix("Admin", nil, func(admin *routing.RouteBuilder) {
		admin.Resources("Items", routing.ResourceOptions{ID: routing.IDPattern}, nil)
	})
	b.Fallbacks(nil)

	factory := controller.NewFactory().
		Register("Items", func() controller.Controller {
			s := scaffold.NewAPI(items)
			s.Writes, s.AllowPublicWrites = scaffold.AllowAllWrites, true
			s.FormFields = []string{"name", "done"}
			s.Filters = []scaffold.Filter{{Field: "name", Mode: scaffold.FilterSearch, Param: "q"}, {Field: "done"}}
			s.DeleteNoContent = true
			s.StrictJSON = true
			return &contractItemsController{Scaffold: s}
		}).
		Register("Admin/Items", func() controller.Controller {
			s := scaffold.NewAPI(items)
			s.Writes = scaffold.AllowAdd | scaffold.AllowEdit
			s.Authorize = func(context.Context, controller.Controller, string, *contractItem) error { return nil }
			s.AddFields = []string{"name"}
			s.EditFields = []string{"done"}
			return &contractAdminItemsController{Scaffold: s}
		}).
		Register("Categories", func() controller.Controller {
			return &contractCategoriesController{Scaffold: scaffold.NewAPI(categories)}
		}).
		Register("Notes", func() controller.Controller {
			s := scaffold.NewAPI(notes)
			s.Writes, s.AllowPublicWrites = scaffold.AllowAllWrites, true
			s.FormFields = []string{"body", "pinned", "rating", "item_id", "tags", "secret"}
			s.ReadAssociations = []string{"Items", "Tags"}
			s.AssociationOptions = func(context.Context, controller.Controller, string) ([]view.Option, error) { return nil, nil }
			return &contractNotesController{Scaffold: s}
		})
	return &contractApp{routes: routes, controllers: factory}
}

// runContract runs `cake inspect` with argv and returns the exit code,
// stdout and stderr.
func runContract(t *testing.T, app cakehttp.Application, argv ...string) (int, string, string) {
	t.Helper()
	code, out, errOut := runInspect(t, command.NewInspectCommand(app, nil, nil), argv...)
	if out != "" {
		// The stub output joins the written lines; a stream ends the last
		// one as well (see TestInspectContractEndsWithOneNewline).
		out += "\n"
	}
	return code, out, errOut
}

// On a real stream the exports end with exactly one newline.
func TestInspectContractEndsWithOneNewline(t *testing.T) {
	for _, flag := range []string{"--openapi", "--ts-types"} {
		var stdout, stderr bytes.Buffer
		io := console.NewConsoleIo(console.NewConsoleOutput(&stdout), console.NewConsoleOutput(&stderr), nil)
		cmd := command.NewInspectCommand(buildContractApp("contract_unused"), nil, nil)
		cmd.SetName("cake inspect")
		if code, err := console.RunCommand(context.Background(), cmd, []string{flag}, io); err != nil || code != console.CodeSuccess {
			t.Fatalf("inspect %s = %d, %v", flag, code, err)
		}
		if out := stdout.String(); !strings.HasSuffix(out, "}\n") || strings.HasSuffix(out, "\n\n") || strings.Contains(out, "\x1b") {
			t.Errorf("inspect %s ends with %q", flag, out[max(0, len(out)-12):])
		}
	}
}

// golden compares got with the golden file name, with the framework's
// version replaced so that a release does not change the file. Run the
// tests with GOCAKE_UPDATE_GOLDEN=1 to rewrite the files.
func golden(t *testing.T, name, got string) {
	t.Helper()
	got = strings.ReplaceAll(got, `"version": "`+core.Version()+`"`, `"version": "VERSION"`)
	path := filepath.Join("testdata", "contract", name)
	if os.Getenv("GOCAKE_UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs from the golden file (GOCAKE_UPDATE_GOLDEN=1 rewrites it):\n%s", name, got)
	}
}

// assertNoLocalPaths fails when an export names the working directory or
// the home directory of the machine that made it.
func assertNoLocalPaths(t *testing.T, out string) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dirs := []string{wd, filepath.Dir(wd)}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, home)
	}
	for _, dir := range dirs {
		if strings.Contains(out, dir) {
			t.Errorf("the export holds the local path %s", dir)
		}
	}
}

func TestInspectOpenAPIGolden(t *testing.T) {
	code, out, errOut := runContract(t, buildContractApp("contract_unused"), "--openapi")
	if code != console.CodeSuccess {
		t.Fatalf("inspect --openapi = %d, stderr %s", code, errOut)
	}
	golden(t, "openapi.golden.json", out)

	// The wildcard fallback routes are reported, on stderr only.
	if !strings.Contains(errOut, "skipped route") || !strings.Contains(errOut, "/{controller}") || strings.Contains(out, "skipped") {
		t.Errorf("stderr = %q, want the skipped wildcard routes", errOut)
	}
}

func TestInspectTSTypesGolden(t *testing.T) {
	code, out, errOut := runContract(t, buildContractApp("contract_unused"), "--ts-types")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("inspect --ts-types = %d, stderr %s", code, errOut)
	}
	golden(t, "types.golden.ts", out)
}

// The exports hold what the contract says, whatever the golden files do.
func TestInspectOpenAPIContract(t *testing.T) {
	_, out, _ := runContract(t, buildContractApp("contract_unused"), "--openapi")
	var doc struct {
		OpenAPI string `json:"openapi"`
		Info    struct{ Title, Version string }
		Paths   map[string]map[string]struct {
			OperationID string `json:"operationId"`
			Parameters  []struct {
				Name, In string
				Required bool
				Schema   map[string]any
			}
			RequestBody *struct {
				Content map[string]struct{ Schema map[string]any }
			} `json:"requestBody"`
			Responses map[string]struct {
				Description string
				Content     map[string]struct{ Schema map[string]any }
			}
			Untyped bool `json:"x-gocake-untyped"`
		}
		Components struct {
			Schemas map[string]map[string]any
		}
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}
	if doc.OpenAPI != "3.1.0" || doc.Info.Title != "GoCake API" || doc.Info.Version != core.Version() {
		t.Errorf("openapi = %q, info = %+v", doc.OpenAPI, doc.Info)
	}
	if !strings.HasSuffix(out, "}\n") || strings.HasSuffix(out, "\n\n") {
		t.Errorf("output must end with one newline: %q", out[max(0, len(out)-10):])
	}

	var schemas []string
	for name := range doc.Components.Schemas {
		schemas = append(schemas, name)
	}
	slices.Sort(schemas)
	want := []string{
		"AdminItemCreate", "AdminItemListResponse", "AdminItemResponse", "AdminItemUpdate",
		"Category", "CategoryListResponse", "CategoryResponse",
		"ContractTag", "ErrorBody",
		"Item", "ItemCreate", "ItemListResponse", "ItemResponse", "ItemUpdate",
		"Note", "NoteCreate", "NoteListResponse", "NoteResponse", "NoteUpdate",
		"Paging", "ValidationErrors",
	}
	if !slices.Equal(schemas, want) {
		t.Errorf("schemas = %v\nwant      %v", schemas, want)
	}

	// PUT and PATCH are separate operations; the member's id is a required
	// integer path parameter.
	member := doc.Paths["/api/v1/items/{id}"]
	for method, id := range map[string]string{"get": "Items_view_get", "put": "Items_edit_put", "patch": "Items_edit_patch", "delete": "Items_delete_delete"} {
		op, ok := member[method]
		if !ok || op.OperationID != id || op.Untyped {
			t.Errorf("%s /api/v1/items/{id} = %+v, want %s", method, op, id)
			continue
		}
		if len(op.Parameters) != 1 || op.Parameters[0].Name != "id" || op.Parameters[0].In != "path" || !op.Parameters[0].Required || op.Parameters[0].Schema["type"] != "integer" {
			t.Errorf("%s parameters = %+v", method, op.Parameters)
		}
	}
	// DeleteNoContent: a 204 without content.
	del := member["delete"]
	if r, ok := del.Responses["204"]; !ok || r.Content != nil || del.Responses["200"].Description != "" {
		t.Errorf("delete responses = %+v, want a 204 without content", del.Responses)
	}
	for _, status := range []string{"404", "409"} {
		if _, ok := del.Responses[status]; !ok {
			t.Errorf("delete has no %s response", status)
		}
	}
	// StrictJSON: additionalProperties false on the request schemas only.
	if doc.Components.Schemas["ItemCreate"]["additionalProperties"] != false || doc.Components.Schemas["ItemUpdate"]["additionalProperties"] != false {
		t.Errorf("strict request schemas = %v / %v", doc.Components.Schemas["ItemCreate"], doc.Components.Schemas["ItemUpdate"])
	}
	if _, ok := doc.Components.Schemas["NoteCreate"]["additionalProperties"]; ok {
		t.Errorf("a permissive scaffold's request schema is closed: %v", doc.Components.Schemas["NoteCreate"])
	}
	// The index takes the paging parameters and the configured filters.
	var query []string
	for _, p := range doc.Paths["/api/v1/items"]["get"].Parameters {
		query = append(query, p.In+":"+p.Name)
	}
	if wantQuery := []string{"query:page", "query:limit", "query:sort", "query:direction", "query:done", "query:q"}; !slices.Equal(query, wantQuery) {
		t.Errorf("index parameters = %v, want %v", query, wantQuery)
	}
	create := doc.Paths["/api/v1/items"]["post"]
	if create.RequestBody == nil || create.RequestBody.Content["application/json"].Schema["$ref"] != "#/components/schemas/ItemCreate" ||
		create.Responses["201"].Content["application/json"].Schema["$ref"] != "#/components/schemas/ItemResponse" ||
		create.Responses["422"].Content["application/json"].Schema["$ref"] != "#/components/schemas/ValidationErrors" {
		t.Errorf("create = %+v", create)
	}
	// The envelopes use the scaffold's own keys.
	if props := doc.Components.Schemas["ItemListResponse"]["properties"].(map[string]any); props["items"] == nil || props["paging"] == nil {
		t.Errorf("ItemListResponse = %v", doc.Components.Schemas["ItemListResponse"])
	}
	if props := doc.Components.Schemas["CategoryResponse"]["properties"].(map[string]any); props["category"] == nil {
		t.Errorf("CategoryResponse = %v", doc.Components.Schemas["CategoryResponse"])
	}
	if props := doc.Components.Schemas["Paging"]["properties"].(map[string]any); len(props) != 7 {
		t.Errorf("Paging has %d properties, want 7: %v", len(props), props)
	}

	// Disabled writes are left out: the admin scaffold has no delete, the
	// read-only categories no write at all.
	if _, ok := doc.Paths["/admin/items/{id}"]["delete"]; ok {
		t.Error("a disabled delete is in the contract")
	}
	if _, ok := doc.Paths["/admin/items"]["post"]; !ok {
		t.Error("the admin scaffold's enabled add is missing")
	}
	if len(doc.Paths["/api/v1/categories"]) != 1 || len(doc.Paths["/api/v1/categories/{id}"]) != 1 {
		t.Errorf("read-only categories operations = %v / %v", doc.Paths["/api/v1/categories"], doc.Paths["/api/v1/categories/{id}"])
	}
	// An Authorize hook documents 401 and 403, never a security scheme.
	if _, ok := doc.Paths["/admin/items"]["get"].Responses["403"]; !ok || strings.Contains(out, "securitySchemes") || strings.Contains(out, `"security"`) {
		t.Error("the authorized scaffold must document 403 and no security scheme")
	}

	// A declared method that overrides a scaffold action, and a custom
	// action, are untyped.
	for path, method := range map[string]string{"/api/v1/notes/{id}": "delete", "/api/v1/notes/stats": "get"} {
		op := doc.Paths[path][method]
		if !op.Untyped || op.RequestBody != nil || len(op.Responses) != 1 || op.Responses["default"].Description == "" {
			t.Errorf("%s %s = %+v, want an untyped operation with a default response", method, path, op)
		}
	}
	if doc.Paths["/api/v1/notes/{id}"]["get"].Untyped {
		t.Error("the scaffold's own view of the overriding controller is untyped")
	}
	// The hidden field is neither readable nor writable.
	if strings.Contains(out, "secret") || strings.Contains(out, "Secret") {
		t.Error("a hidden field is in the contract")
	}
	// Request schemas are the request's shapes: an omitempty pointer is
	// never null in a response and may be sent as null; a belongsToMany
	// takes its IDs, or null, nested or under the flat key.
	property := func(schema, name string) map[string]any {
		t.Helper()
		props, _ := doc.Components.Schemas[schema]["properties"].(map[string]any)
		p, ok := props[name].(map[string]any)
		if !ok {
			t.Fatalf("%s has no property %s: %v", schema, name, doc.Components.Schemas[schema])
		}
		return p
	}
	nullableArray, nullableInt := []any{"array", "null"}, []any{"integer", "null"}
	for _, schema := range []string{"NoteCreate", "NoteUpdate"} {
		if got := property(schema, "rating")["type"]; !slices.Equal(got.([]any), nullableInt) {
			t.Errorf("%s.rating = %v, want a nullable integer", schema, got)
		}
		if got := property(schema, "tag_ids")["type"]; !slices.Equal(got.([]any), nullableArray) {
			t.Errorf("%s.tag_ids = %v, want a nullable array", schema, got)
		}
		ids := property(schema, "tags")["properties"].(map[string]any)["_ids"].(map[string]any)
		if !slices.Equal(ids["type"].([]any), nullableArray) {
			t.Errorf("%s.tags._ids = %v, want a nullable array", schema, ids)
		}
	}
	if got := property("Note", "rating")["type"]; got != "integer" {
		t.Errorf("Note.rating = %v, want an integer that is left out, never null", got)
	}
	if _, ok := doc.Components.Schemas["Note"]["properties"].(map[string]any)["tag_ids"]; ok {
		t.Error("the flat request key is in the response schema")
	}

	// Error responses: the scaffold's own 404 and 409 have the {"error"}
	// body; an out-of-range page is a 404, a strict write may be a 413.
	errorRef := "#/components/schemas/ErrorBody"
	for _, c := range []struct{ path, method, status string }{
		{"/api/v1/items/{id}", "get", "404"},
		{"/api/v1/items/{id}", "put", "404"},
		{"/api/v1/items/{id}", "patch", "404"},
		{"/api/v1/items/{id}", "delete", "404"},
		{"/api/v1/items/{id}", "delete", "409"},
	} {
		if got := doc.Paths[c.path][c.method].Responses[c.status].Content["application/json"].Schema["$ref"]; got != errorRef {
			t.Errorf("%s %s %s body = %v, want %s", c.method, c.path, c.status, got, errorRef)
		}
	}
	if required := doc.Components.Schemas["ErrorBody"]["required"].([]any); len(required) != 1 || required[0] != "error" {
		t.Errorf("ErrorBody = %v", doc.Components.Schemas["ErrorBody"])
	}
	if _, ok := doc.Paths["/api/v1/items"]["get"].Responses["404"]; !ok {
		t.Error("the index documents no 404 for a page out of range")
	}
	for _, method := range []string{"put", "patch"} {
		if _, ok := doc.Paths["/api/v1/items/{id}"][method].Responses["413"]; !ok {
			t.Errorf("the strict %s documents no 413", method)
		}
	}
	if _, ok := doc.Paths["/api/v1/items"]["post"].Responses["413"]; !ok {
		t.Error("the strict add documents no 413")
	}
	if _, ok := doc.Paths["/api/v1/notes"]["post"].Responses["413"]; ok {
		t.Error("a permissive add documents the strict 413")
	}

	// Recursive entities refer to themselves by name.
	if !strings.Contains(out, `"$ref": "#/components/schemas/Category"`) {
		t.Error("the recursive entity does not refer to its own schema")
	}
	assertNoLocalPaths(t, out)
}

func TestInspectTSTypesContract(t *testing.T) {
	_, out, _ := runContract(t, buildContractApp("contract_unused"), "--ts-types")
	for _, want := range []string{
		"export interface Item {\n  id: number;\n  name: string;\n  done: boolean;\n  created: string;\n  modified: string;\n}\n",
		"export interface ItemCreate {\n  name?: string;\n  done?: boolean;\n}\n",
		"export interface ItemUpdate {\n  name?: string;\n  done?: boolean;\n}\n",
		"export interface ItemResponse {\n  item: Item;\n}\n",
		"export interface ItemListResponse {\n  items: Item[];\n  paging: Paging;\n}\n",
		"export interface AdminItemCreate {\n  name?: string;\n}\n",
		"export interface AdminItemResponse {\n  item: Item;\n}\n",
		// A property that is not an identifier is quoted; a nullable one is
		// a union; an omitted one optional; recursion is by name.
		"export interface Category {\n  id: number;\n  parent_id: number | null;\n  name: string;\n  \"url-slug\": string;\n  parent?: Category;\n  children?: Category[];\n}\n",
		"export interface Note {\n  id: number;\n  item_id: number;\n  body: string;\n  pinned: boolean | null;\n  rating?: number;\n  item?: Item;\n  tags: ContractTag[] | null;\n}\n",
		// A request is not the response: an omitempty pointer still takes
		// null, and a belongsToMany its IDs (or null), nested or flat.
		"export interface NoteCreate {\n  body?: string;\n  pinned?: boolean | null;\n  rating?: number | null;\n  item_id?: number;\n  tags?: { _ids: (number | string)[] | null };\n  tag_ids?: (number | string)[] | null;\n}\n",
		"export interface Paging {\n  page: number;\n  per_page: number;\n  count: number;\n  total_count: number;\n  page_count: number;\n  has_prev: boolean;\n  has_next: boolean;\n}\n",
		"export type ValidationNode =\n  | string\n  | ValidationNode[]\n  | { [key: string]: ValidationNode };\n",
		"export interface ValidationErrors {\n  errors: { [key: string]: ValidationNode };\n}\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the types lack:\n%s", want)
		}
	}
	for _, unwanted := range []string{"CategoryCreate", "CategoryUpdate", "secret", "fetch(", "import ", "Record<"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("the types hold %q", unwanted)
		}
	}
	assertNoLocalPaths(t, out)
	if regexp.MustCompile(`\d{4}-\d{2}-\d{2}`).MatchString(out) {
		t.Error("the types hold a date")
	}
	if !strings.HasSuffix(out, "}\n") || strings.HasSuffix(out, "\n\n") {
		t.Errorf("output must end with one newline: %q", out[max(0, len(out)-10):])
	}
}

// Every run gives the same bytes, from a new application each time.
func TestInspectContractDeterministic(t *testing.T) {
	for _, flag := range []string{"--openapi", "--ts-types"} {
		_, first, firstErr := runContract(t, buildContractApp("contract_unused"), flag)
		for range 5 {
			_, out, errOut := runContract(t, buildContractApp("contract_unused"), flag)
			if out != first || errOut != firstErr {
				t.Fatalf("%s output changed between runs", flag)
			}
		}
	}
}

func TestInspectContractFlagsAreExclusive(t *testing.T) {
	app := buildContractApp("contract_unused")
	for _, argv := range [][]string{
		{"--openapi", "--ts-types"},
		{"--openapi", "--json"},
		{"--openapi", "--summary"},
		{"--openapi", "--connection", "other"},
		{"--ts-types", "--json"},
		{"--ts-types", "--summary"},
		{"--ts-types", "-c", "other"},
	} {
		code, out, errOut := runContract(t, app, argv...)
		if code != console.CodeError || out != "" || !strings.Contains(errOut, "cannot be combined") {
			t.Errorf("inspect %v = %d, stdout %q, stderr %q; want a usage error", argv, code, out, errOut)
		}
	}
}

// Two routes answering one method and path cannot both be an operation.
func TestInspectOpenAPIRejectsDuplicateOperations(t *testing.T) {
	app := buildContractApp("contract_unused")
	routing.NewRouteBuilder(app.routes, "/", nil).
		Connect("/api/v1/items", map[string]string{"controller": "Items", "action": "export"}, routing.RouteOptions{Methods: []string{"GET"}, Name: "items:export"})
	code, out, errOut := runContract(t, app, "--openapi")
	if code != console.CodeError || out != "" || !strings.Contains(errOut, "duplicate operation GET /api/v1/items") || !strings.Contains(errOut, "items:export") {
		t.Fatalf("inspect --openapi = %d, stdout %q, stderr %q; want the duplicate operation", code, out, errOut)
	}
	// The types do not depend on the routes.
	if code, _, _ := runContract(t, app, "--ts-types"); code != console.CodeSuccess {
		t.Errorf("inspect --ts-types = %d with a duplicate route", code)
	}
}

// An application without scaffolds still has a valid, empty contract.
func TestInspectContractWithoutScaffolds(t *testing.T) {
	app := &contractApp{routes: routing.NewRouteCollection(), controllers: controller.NewFactory()}
	code, out, _ := runContract(t, app, "--openapi")
	if code != console.CodeSuccess || !strings.Contains(out, `"paths": {}`) || !strings.Contains(out, `"Paging"`) {
		t.Errorf("inspect --openapi = %d %s", code, out)
	}
	code, out, _ = runContract(t, app, "--ts-types")
	if code != console.CodeSuccess || !strings.HasPrefix(out, "export interface Paging {") {
		t.Errorf("inspect --ts-types = %d %s", code, out)
	}
}

// conforms reports how a decoded JSON value departs from an OpenAPI 3.1
// schema of the kind the export emits ("" when it does not).
func conforms(schemas map[string]any, schema map[string]any, v any, path string) string {
	if ref, ok := schema["$ref"].(string); ok {
		target, ok := schemas[strings.TrimPrefix(ref, "#/components/schemas/")].(map[string]any)
		if !ok {
			return path + ": dangling " + ref
		}
		return conforms(schemas, target, v, path)
	}
	if anyOf, ok := schema["anyOf"].([]any); ok {
		var problems []string
		for _, alt := range anyOf {
			problem := conforms(schemas, alt.(map[string]any), v, path)
			if problem == "" {
				return ""
			}
			problems = append(problems, problem)
		}
		return strings.Join(problems, " and ")
	}
	var types []string
	switch t := schema["type"].(type) {
	case string:
		types = []string{t}
	case []any:
		for _, name := range t {
			types = append(types, name.(string))
		}
	}
	if len(types) > 0 {
		var actual string
		switch x := v.(type) {
		case nil:
			actual = "null"
		case string:
			actual = "string"
		case bool:
			actual = "boolean"
		case float64:
			actual = "number"
			if x == float64(int64(x)) && slices.Contains(types, "integer") {
				actual = "integer"
			}
		case []any:
			actual = "array"
		case map[string]any:
			actual = "object"
		}
		if !slices.Contains(types, actual) {
			return fmt.Sprintf("%s: is %s, want %v", path, actual, types)
		}
	}
	switch x := v.(type) {
	case []any:
		if items, ok := schema["items"].(map[string]any); ok {
			for i, e := range x {
				if problem := conforms(schemas, items, e, fmt.Sprintf("%s[%d]", path, i)); problem != "" {
					return problem
				}
			}
		}
	case map[string]any:
		props, _ := schema["properties"].(map[string]any)
		if required, ok := schema["required"].([]any); ok {
			for _, name := range required {
				if _, has := x[name.(string)]; !has {
					return fmt.Sprintf("%s: lacks the required %s", path, name)
				}
			}
		}
		for key, value := range x {
			prop, ok := props[key].(map[string]any)
			if !ok {
				// A served payload must be described in full: where a schema
				// lists properties, one it does not list is a departure
				// unless the schema describes its additional properties.
				extra, isSchema := schema["additionalProperties"].(map[string]any)
				switch {
				case isSchema:
					if problem := conforms(schemas, extra, value, path+"."+key); problem != "" {
						return problem
					}
				case props != nil || schema["additionalProperties"] == false:
					return fmt.Sprintf("%s: has the undeclared property %s", path, key)
				}
				continue
			}
			if problem := conforms(schemas, prop, value, path+"."+key); problem != "" {
				return problem
			}
		}
	}
	return ""
}

// The payloads a strict headless API really serves are the envelopes the
// OpenAPI export describes.
func TestInspectOpenAPIMatchesServedPayloads(t *testing.T) {
	connName := "contract_http_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(connName)
	if err := datasource.SetConfig(connName, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(connName) })
	app := buildContractApp(connName)
	items := orm.NewTable[contractItem](orm.TableConfig{Alias: "Items", Table: "items", Connection: connName})
	db, err := items.Connection()
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`PRAGMA foreign_keys = ON`,
		`CREATE TABLE tags (id INTEGER PRIMARY KEY AUTOINCREMENT, label TEXT NOT NULL)`,
		`CREATE TABLE notes_tags (note_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (note_id, tag_id))`,
		`CREATE TABLE items (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, done BOOLEAN NOT NULL DEFAULT 0, created DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, modified DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE notes (id INTEGER PRIMARY KEY AUTOINCREMENT, item_id INTEGER NOT NULL REFERENCES items(id), body TEXT NOT NULL, pinned BOOLEAN NULL, rating INTEGER NULL, secret TEXT NOT NULL DEFAULT '')`,
		`INSERT INTO items (id, name, done) VALUES (1, 'First', 0), (2, 'Referenced', 1)`,
		`INSERT INTO notes (item_id, body) VALUES (2, 'keeps item 2')`,
	} {
		if _, err := db.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}

	_, out, _ := runContract(t, app, "--openapi")
	var doc struct {
		Paths map[string]map[string]struct {
			RequestBody *struct {
				Content map[string]struct{ Schema map[string]any }
			} `json:"requestBody"`
			Responses map[string]struct {
				Content map[string]struct{ Schema map[string]any }
			}
		}
		Components struct{ Schemas map[string]any }
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	srv := cakehttp.NewServer(app, cakehttp.ServerConfig{}, slog.New(slog.DiscardHandler))

	// check sends the request and compares the answer with the response
	// the contract documents for its status at the templated path.
	check := func(method, target, template, body string, wantStatus int) string {
		t.Helper()
		if body != "" {
			op := doc.Paths[template][strings.ToLower(method)]
			if op.RequestBody == nil {
				t.Fatalf("%s %s documents no request body", method, template)
			}
			var sent any
			if err := json.Unmarshal([]byte(body), &sent); err != nil {
				t.Fatal(err)
			}
			problem := conforms(doc.Components.Schemas, op.RequestBody.Content["application/json"].Schema, sent, "request")
			// A missing member says nothing about the request's shape.
			if accepted := wantStatus < 400; wantStatus != http.StatusNotFound && accepted != (problem == "") {
				t.Errorf("%s %s: request %s conforms=%v (%s) but the server answers %d", method, target, body, problem == "", problem, wantStatus)
			}
		}
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != wantStatus {
			t.Fatalf("%s %s = %d %s, want %d", method, target, rec.Code, rec.Body.String(), wantStatus)
		}
		documented, ok := doc.Paths[template][strings.ToLower(method)].Responses[fmt.Sprint(wantStatus)]
		if !ok {
			t.Fatalf("%s %s documents no %d response", method, template, wantStatus)
		}
		media, hasContent := documented.Content["application/json"]
		if !hasContent {
			if wantStatus == http.StatusNoContent && rec.Body.Len() != 0 {
				t.Errorf("%s %s: a 204 with the body %s", method, target, rec.Body.String())
			}
			return rec.Body.String()
		}
		var got any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s %s body %q: %v", method, target, rec.Body.String(), err)
		}
		if problem := conforms(doc.Components.Schemas, media.Schema, got, "response"); problem != "" {
			t.Errorf("%s %s = %s does not match the contract: %s", method, target, rec.Body.String(), problem)
		}
		return rec.Body.String()
	}
	// errorBody checks that an error answer is the documented {"error": ...}.
	errorBody := func(what, body string) {
		t.Helper()
		var payload struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(body), &payload); err != nil || payload.Error == "" {
			t.Errorf("%s = %s, want a JSON body with an error message (%v)", what, body, err)
		}
	}

	check(http.MethodGet, "/api/v1/items", "/api/v1/items", "", http.StatusOK)
	check(http.MethodGet, "/api/v1/items?q=Fir&page=1&limit=1&sort=name&direction=desc", "/api/v1/items", "", http.StatusOK)
	check(http.MethodGet, "/api/v1/items/1", "/api/v1/items/{id}", "", http.StatusOK)
	errorBody("view 404", check(http.MethodGet, "/api/v1/items/99", "/api/v1/items/{id}", "", http.StatusNotFound))
	errorBody("edit 404", check(http.MethodPatch, "/api/v1/items/99", "/api/v1/items/{id}", `{"done":true}`, http.StatusNotFound))
	// A page after the last is the documented 404 of the index.
	check(http.MethodGet, "/api/v1/items?page=99", "/api/v1/items", "", http.StatusNotFound)
	check(http.MethodPost, "/api/v1/items", "/api/v1/items", `{"name":"Made","done":false}`, http.StatusCreated)
	check(http.MethodPatch, "/api/v1/items/1", "/api/v1/items/{id}", `{"done":true}`, http.StatusOK)
	check(http.MethodPut, "/api/v1/items/1", "/api/v1/items/{id}", `{"name":"Renamed","done":false}`, http.StatusOK)
	// What the request schema refuses, the strict server refuses.
	check(http.MethodPost, "/api/v1/items", "/api/v1/items", `{"name":"X","color":"red"}`, http.StatusUnprocessableEntity)
	check(http.MethodPatch, "/api/v1/items/1", "/api/v1/items/{id}", `{"id":7}`, http.StatusUnprocessableEntity)
	errorBody("delete 409", check(http.MethodDelete, "/api/v1/items/2", "/api/v1/items/{id}", "", http.StatusConflict))
	check(http.MethodDelete, "/api/v1/items/1", "/api/v1/items/{id}", "", http.StatusNoContent)
	errorBody("delete 404", check(http.MethodDelete, "/api/v1/items/1", "/api/v1/items/{id}", "", http.StatusNotFound))
	// The request shapes the schema allows are the ones the server takes:
	// null for an omitempty pointer, and for a belongsToMany's IDs, nested
	// and flat.
	check(http.MethodPatch, "/api/v1/notes/1", "/api/v1/notes/{id}", `{"rating":4,"pinned":true}`, http.StatusOK)
	check(http.MethodPatch, "/api/v1/notes/1", "/api/v1/notes/{id}", `{"rating":null,"pinned":null,"tags":{"_ids":null}}`, http.StatusOK)
	check(http.MethodPatch, "/api/v1/notes/1", "/api/v1/notes/{id}", `{"tag_ids":null}`, http.StatusOK)
	check(http.MethodPatch, "/api/v1/notes/1", "/api/v1/notes/{id}", `{"tags":{"_ids":[]},"body":"cleared"}`, http.StatusOK)
	// The view of another resource nests the entity by reference.
	check(http.MethodGet, "/api/v1/notes/1", "/api/v1/notes/{id}", "", http.StatusOK)
}
