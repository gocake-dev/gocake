package command_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/core"
	_ "github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
)

type inspectWidget struct {
	orm.Entity
	ID   int
	Name string
}

type inspectRegularController struct {
	controller.BaseController
}

func (c *inspectRegularController) Index(context.Context) error        { return nil }
func (c *inspectRegularController) ExportCsv(context.Context) error    { return nil }
func (c *inspectRegularController) BeforeFilter(context.Context) error { return nil }
func (c *inspectRegularController) NotAnAction(string)                 {}

type inspectScaffoldController struct {
	controller.BaseController
	*scaffold.Scaffold[inspectWidget]
}

func (c *inspectScaffoldController) Stats(context.Context) error { return nil }

type inspectNilScaffoldController struct {
	controller.BaseController
	*scaffold.Scaffold[inspectWidget]
}

type inspectMigOne struct{ migrations.BaseMigration }

func (m *inspectMigOne) Change(ctx context.Context) error {
	return m.Table("widgets", nil).
		AddColumn("name", migrations.TypeString, migrations.Options{"limit": 100, "null": false}).
		Create(ctx)
}

type inspectMigTwo struct{ migrations.BaseMigration }

func (m *inspectMigTwo) Change(ctx context.Context) error {
	return m.Table("notes", nil).
		AddColumn("body", migrations.TypeText, nil).
		Create(ctx)
}

type inspectTestApp struct {
	plugins     *core.PluginCollection
	routes      *routing.RouteCollection
	controllers *controller.Factory
	container   *core.Container
}

func (a *inspectTestApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue { return q }
func (a *inspectTestApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	if a.controllers != nil {
		return a.controllers.Handle(req)
	}
	return cakehttp.NewResponse(), nil
}
func (a *inspectTestApp) Plugins() *core.PluginCollection           { return a.plugins }
func (a *inspectTestApp) Container() *core.Container                { return a.container }
func (a *inspectTestApp) ControllerFactory() *controller.Factory    { return a.controllers }
func (a *inspectTestApp) RouteCollection() *routing.RouteCollection { return a.routes }

func buildInspectFixtures(t *testing.T) (*inspectTestApp, *routing.RouteCollection, *migrations.Source) {
	t.Helper()
	plugins := core.NewPluginCollection(nil)
	_ = plugins.Add(core.NewBasePlugin(core.PluginOptions{
		Name:  "ZetaPlugin",
		Hooks: map[core.Hook]bool{core.HookRoutes: false},
	}))
	_ = plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: "AlphaPlugin", Path: "/plugins/alpha"}))

	routes := routing.NewRouteCollection()
	routes.RegisterMiddleware("csrf", cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{}))
	b := routing.NewRouteBuilder(routes, "/", nil)
	b.Connect("/", map[string]string{"controller": "Pages", "action": "home"}, routing.RouteOptions{Name: "home"})
	b.Connect("/widgets", map[string]string{"controller": "Widgets", "action": "index"}, routing.RouteOptions{Methods: []string{"POST", "GET"}})
	b.Connect("/widgets", map[string]string{"controller": "Widgets", "action": "create"}, routing.RouteOptions{Methods: []string{"POST"}})
	b.Prefix("Admin", nil, func(pb *routing.RouteBuilder) {
		pb.ApplyMiddleware("csrf")
		pb.Connect("/reports", map[string]string{"controller": "Reports", "action": "index"}, routing.RouteOptions{})
	})

	widgetsTable := orm.NewTable[inspectWidget](orm.TableConfig{Alias: "Widgets", Table: "widgets"})
	scaf := scaffold.NewAPI(widgetsTable)
	scaf.IndexFields = []string{"id", "name"}
	scaf.Filters = []scaffold.Filter{{Field: "name", Mode: scaffold.FilterSearch, Param: "q"}}
	scaf.Authorize = func(context.Context, controller.Controller, string, *inspectWidget) error { return nil }

	factory := controller.NewFactory().
		Register("Admin/Pages", func() controller.Controller { return &inspectRegularController{} }).
		Register("Widgets", func() controller.Controller {
			return &inspectScaffoldController{Scaffold: scaf}
		}).
		Register("BrokenScaffold", func() controller.Controller {
			return &inspectNilScaffoldController{}
		})

	src := migrations.NewSource().
		Add(20260201000000, &inspectMigTwo{}).
		Add(20260101000000, &inspectMigOne{})

	app := &inspectTestApp{
		plugins:     plugins,
		routes:      routes,
		controllers: factory,
		container:   core.NewContainer(nil),
	}
	return app, routes, src
}

func runInspect(t *testing.T, cmd *command.InspectCommand, argv ...string) (int, string, string) {
	t.Helper()
	out := consoletest.NewStubOutput()
	errOut := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)
	cmd.SetName("cake inspect")
	code, err := console.RunCommand(context.Background(), cmd, argv, io)
	if err != nil {
		t.Fatalf("inspect %v failed: %v", argv, err)
	}
	return code, out.Output(), errOut.Output()
}

func TestInspectCommandJSONAndSummary(t *testing.T) {
	t.Cleanup(func() { datasource.Drop("default") })
	datasource.Drop("default")

	app, routes, src := buildInspectFixtures(t)
	cmd := command.NewInspectCommand(app, routes, src)

	// No DB configured -> should cleanly report declared migrations without failing.
	code, out, errOut := runInspect(t, cmd, "--json")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("inspect --json code=%d errOut=%q\nout=%s", code, errOut, out)
	}

	var report command.InspectReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out)
	}

	// Plugins sorted alphabetically with sorted enabled hooks.
	if len(report.Plugins) != 2 || report.Plugins[0].Name != "AlphaPlugin" || report.Plugins[1].Name != "ZetaPlugin" {
		t.Fatalf("unexpected plugins: %+v", report.Plugins)
	}
	if slices.Contains(report.Plugins[1].EnabledHooks, "routes") {
		t.Errorf("ZetaPlugin routes hook should be disabled: %v", report.Plugins[1].EnabledHooks)
	}

	// Routes and collisions.
	if len(report.Routes) != 4 {
		t.Fatalf("expected 4 routes, got %d: %+v", len(report.Routes), report.Routes)
	}
	if len(report.Collisions) != 1 || report.Collisions[0].URI != "/widgets" || len(report.Collisions[0].Routes) != 2 {
		t.Fatalf("unexpected collisions: %+v", report.Collisions)
	}

	// Controllers sorted, actions sorted, scaffold metadata populated, nil scaffold safe.
	if len(report.Controllers) != 3 {
		t.Fatalf("expected 3 controllers, got %+v", report.Controllers)
	}
	if report.Controllers[0].Name != "Admin/Pages" || !slices.Equal(report.Controllers[0].Actions, []string{"exportCsv", "index"}) {
		t.Fatalf("unexpected Admin/Pages controller: %+v", report.Controllers[0])
	}
	if report.Controllers[1].Name != "BrokenScaffold" || report.Controllers[1].Scaffold != nil {
		t.Fatalf("expected BrokenScaffold with nil scaffold metadata, got %+v", report.Controllers[1])
	}
	widgets := report.Controllers[2]
	if widgets.Name != "Widgets" || widgets.Scaffold == nil {
		t.Fatalf("expected Widgets with scaffold metadata, got %+v", widgets)
	}
	if widgets.Scaffold.TableAlias != "Widgets" || !widgets.Scaffold.JSON || !widgets.Scaffold.HasAuthorize ||
		len(widgets.Scaffold.Filters) != 1 || widgets.Scaffold.Filters[0].Param != "q" {
		t.Fatalf("unexpected scaffold metadata: %+v", widgets.Scaffold)
	}
	if !slices.Equal(widgets.Actions, []string{"stats"}) {
		t.Fatalf("expected Widgets custom action [stats], got %v", widgets.Actions)
	}

	// Migrations without DB -> declared versions reported cleanly.
	if !report.Migrations.Configured || report.Migrations.DBReachable {
		t.Fatalf("expected configured=true dbReachable=false: %+v", report.Migrations)
	}
	if !slices.Equal(report.Migrations.Declared, []int64{20260101000000, 20260201000000}) {
		t.Fatalf("unexpected declared migrations: %+v", report.Migrations.Declared)
	}

	// Non-existent SQLite file should NOT be created on disk by inspect.
	sqlitePath := filepath.Join(t.TempDir(), "not-yet-created.sqlite")
	cfg, err := datasource.ParseDSN("sqlite:///" + sqlitePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig("default", cfg); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runInspect(t, cmd, "--json")
	if code != console.CodeSuccess {
		t.Fatalf("inspect with missing sqlite failed: %d", code)
	}
	var missingReport command.InspectReport
	if err := json.Unmarshal([]byte(out), &missingReport); err != nil || missingReport.Migrations.DBReachable {
		t.Fatalf("expected unreachable DB report for missing sqlite file, err=%v report=%+v", err, missingReport.Migrations)
	}
	if _, err := os.Stat(sqlitePath); !os.IsNotExist(err) {
		t.Fatalf("inspect must not create missing sqlite file %q", sqlitePath)
	}

	// Run one migration against a live SQLite DB and verify applied vs pending.
	migratedPath := filepath.Join(t.TempDir(), "app.sqlite")
	cfg, err = datasource.ParseDSN("sqlite:///" + migratedPath)
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop("default")
	if err := datasource.SetConfig("default", cfg); err != nil {
		t.Fatal(err)
	}
	if ok, err := migrations.NewMigrations(nil, src, nil).Migrate(context.Background(), migrations.Options{"count": 1}); err != nil || !ok {
		t.Fatalf("migrate failed: ok=%v err=%v", ok, err)
	}
	code, out, _ = runInspect(t, cmd, "--json")
	if code != console.CodeSuccess {
		t.Fatalf("inspect with live sqlite failed: %d", code)
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if !report.Migrations.DBReachable ||
		!slices.Equal(report.Migrations.Applied, []int64{20260101000000}) ||
		!slices.Equal(report.Migrations.Pending, []int64{20260201000000}) {
		t.Fatalf("unexpected live migration inspection: %+v", report.Migrations)
	}

	// Summary mode is compact (<1,500 tokens) and human-readable default output works.
	code, summaryOut, _ := runInspect(t, cmd, "--summary")
	if code != console.CodeSuccess {
		t.Fatalf("inspect --summary failed: %d", code)
	}
	if len(summaryOut) > 4500 || !strings.Contains(summaryOut, "Widgets") || !strings.Contains(summaryOut, "pending: 20260201000000") {
		t.Fatalf("unexpected summary (%d bytes):\n%s", len(summaryOut), summaryOut)
	}

	code, textOut, _ := runInspect(t, cmd)
	if code != console.CodeSuccess || !strings.Contains(textOut, "AlphaPlugin") || !strings.Contains(textOut, "20260101000000") {
		t.Fatalf("unexpected default inspect output:\n%s", textOut)
	}
}

func TestInspectCommandDiscoveryVariantsAndNilSafety(t *testing.T) {
	// Zero-panic with nil app, nil routes, nil migrationSource.
	code, out, errOut := runInspect(t, command.NewInspectCommand(nil, nil, nil), "--json")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("nil inspect failed: code=%d errOut=%q", code, errOut)
	}
	var emptyReport command.InspectReport
	if err := json.Unmarshal([]byte(out), &emptyReport); err != nil {
		t.Fatalf("invalid JSON for nil inspect: %v\n%s", err, out)
	}

	// Discover controller.Factory via cakehttp.BaseApplication.Handler() and core.Container.
	factory := controller.NewFactory().Register("Health", func() controller.Controller {
		return &inspectRegularController{}
	})
	baseApp := cakehttp.NewBaseApplication("", nil, factory)
	code, out, _ = runInspect(t, command.NewInspectCommand(baseApp, nil, nil), "--json")
	if code != console.CodeSuccess {
		t.Fatalf("BaseApplication inspect failed: %d", code)
	}
	var baseReport command.InspectReport
	if err := json.Unmarshal([]byte(out), &baseReport); err != nil {
		t.Fatal(err)
	}
	if len(baseReport.Controllers) != 1 || baseReport.Controllers[0].Name != "Health" {
		t.Fatalf("expected Health controller via BaseApplication.Handler(), got %+v", baseReport.Controllers)
	}

	containerApp := cakehttp.NewBaseApplication("", nil, nil).SetServicesHook(func(c *core.Container) {
		c.Add("controllers", factory)
	})
	code, out, _ = runInspect(t, command.NewInspectCommand(containerApp, nil, nil), "--json")
	if code != console.CodeSuccess {
		t.Fatalf("Container inspect failed: %d", code)
	}
	var containerReport command.InspectReport
	if err := json.Unmarshal([]byte(out), &containerReport); err != nil {
		t.Fatal(err)
	}
	if len(containerReport.Controllers) != 1 || containerReport.Controllers[0].Name != "Health" {
		t.Fatalf("expected Health controller via Container, got %+v", containerReport.Controllers)
	}

	// Summary truncation keeps huge route tables well under 1,500 tokens.
	bigRoutes := routing.NewRouteCollection()
	rb := routing.NewRouteBuilder(bigRoutes, "/", nil)
	for i := range 250 {
		rb.Connect(fmt.Sprintf("/items/%d", i), map[string]string{"controller": "Items", "action": "view"}, routing.RouteOptions{})
	}
	code, bigSummary, _ := runInspect(t, command.NewInspectCommand(nil, bigRoutes, nil), "--summary")
	if code != console.CodeSuccess || len(bigSummary) > 4500 || !strings.Contains(bigSummary, "more)") {
		t.Fatalf("expected bounded summary <= 4500 bytes with overflow marker, got %d bytes:\n%s", len(bigSummary), bigSummary)
	}
}
