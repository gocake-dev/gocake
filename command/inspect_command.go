package command

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/routing"
)

const (
	maxInspectSummaryBytes = 4000
	maxSummaryRoutes       = 40
	maxSummaryControllers  = 30
)

// InspectApp summarizes top-level capabilities discovered on the application.
type InspectApp struct {
	GoCakeVersion  string `json:"gocakeVersion"`
	HasPlugins     bool   `json:"hasPlugins"`
	HasContainer   bool   `json:"hasContainer"`
	HasRoutes      bool   `json:"hasRoutes"`
	HasControllers bool   `json:"hasControllers"`
	HasMigrations  bool   `json:"hasMigrations"`
}

// InspectPlugin describes one loaded plugin and its enabled hooks.
type InspectPlugin struct {
	Name         string   `json:"name"`
	Path         string   `json:"path,omitempty"`
	EnabledHooks []string `json:"enabledHooks"`
}

// InspectRoute describes one connected route.
type InspectRoute struct {
	Name       string   `json:"name"`
	URI        string   `json:"uri"`
	Methods    []string `json:"methods"`
	Plugin     string   `json:"plugin,omitempty"`
	Prefix     string   `json:"prefix,omitempty"`
	Controller string   `json:"controller,omitempty"`
	Action     string   `json:"action,omitempty"`
	Middleware []string `json:"middleware,omitempty"`
}

// InspectCollision groups routes that collide on the same URI template.
type InspectCollision struct {
	URI    string         `json:"uri"`
	Routes []InspectRoute `json:"routes"`
}

// InspectMigration describes one migration entry and its status.
type InspectMigration struct {
	Version int64  `json:"version"`
	Name    string `json:"name"`
	Status  string `json:"status"`
}

// InspectMigrations summarizes declared, applied, pending, and missing migrations.
type InspectMigrations struct {
	Configured  bool               `json:"configured"`
	Connection  string             `json:"connection"`
	DBReachable bool               `json:"dbReachable"`
	DBError     string             `json:"dbError,omitempty"`
	Applied     []int64            `json:"applied"`
	Pending     []int64            `json:"pending"`
	Missing     []int64            `json:"missing,omitempty"`
	Declared    []int64            `json:"declared"`
	Entries     []InspectMigration `json:"entries"`
}

// InspectReport is the full structured topology report produced by `cake inspect`.
type InspectReport struct {
	App         InspectApp         `json:"app"`
	Plugins     []InspectPlugin    `json:"plugins"`
	Routes      []InspectRoute     `json:"routes"`
	Collisions  []InspectCollision `json:"collisions,omitempty"`
	Controllers []controller.Info  `json:"controllers"`
	Migrations  InspectMigrations  `json:"migrations"`
}

// InspectCommand inspects an application's loaded plugins, routes, collisions,
// controllers, scaffold metadata, and migration status (`cake inspect`).
type InspectCommand struct {
	console.BaseCommand
	app             cakehttp.Application
	routes          *routing.RouteCollection
	migrationSource *migrations.Source
	controllers     *controller.Factory
}

// NewInspectCommand returns an InspectCommand for the given optional app,
// route collection, and migration source. Any nil argument is handled safely.
func NewInspectCommand(
	app cakehttp.Application,
	routes *routing.RouteCollection,
	migrationSource *migrations.Source,
) *InspectCommand {
	return &InspectCommand{
		app:             app,
		routes:          routes,
		migrationSource: migrationSource,
	}
}

// SetControllerFactory sets an explicit controller factory to inspect when the
// application does not implement controller.FactoryProvider or expose it via
// BaseApplication/Container.
func (c *InspectCommand) SetControllerFactory(f *controller.Factory) *InspectCommand {
	c.controllers = f
	return c
}

// Description describes the command in the help listing.
func (c *InspectCommand) Description() string {
	return "Inspect application plugins, routes, controllers, scaffolds, and migrations."
}

// BuildOptionParser defines --json, --summary, --connection, --resource,
// --openapi and --ts-types.
func (c *InspectCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).AddOptions(
		console.OptionConfig{
			Name:    "json",
			Boolean: true,
			Help:    "Output machine-readable JSON.",
		},
		console.OptionConfig{
			Name:    "summary",
			Boolean: true,
			Help:    "Output a compact summary (<1,500 tokens).",
		},
		console.OptionConfig{
			Name:  "connection",
			Short: "c",
			Help:  "The datasource connection to inspect migrations against <comment>(default: default)</comment>.",
		},
		console.OptionConfig{
			Name:  "resource",
			Short: "r",
			Help:  "Inspect one controller by registered name, controller name or its singular/plural alias (no database is read).",
		},
		console.OptionConfig{
			Name:    "openapi",
			Boolean: true,
			Help:    "Output the OpenAPI 3.1 description of the routed scaffold APIs as JSON.",
		},
		console.OptionConfig{
			Name:    "ts-types",
			Boolean: true,
			Help:    "Output TypeScript types of the scaffold APIs' requests and responses.",
		},
	)
}

// Execute builds the inspection report and prints it in JSON, summary, or
// human-readable table format; with --openapi or --ts-types it prints the
// contract of the scaffold APIs instead, and with --resource it reports one
// controller only.
func (c *InspectCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	asJSON, _ := args.BooleanOption("json")
	summary, _ := args.BooleanOption("summary")
	connName, err := args.Option("connection")
	if err != nil {
		return console.CodeError, err
	}
	explicitConn := args.HasOption("connection")
	if connName == "" {
		connName = "default"
	}
	openAPI, _ := args.BooleanOption("openapi")
	tsTypes, _ := args.BooleanOption("ts-types")
	var only *resourceSelection
	if args.HasOption("resource") {
		query, err := args.Option("resource")
		if err != nil {
			return console.CodeError, err
		}
		var conflicts []string
		if summary {
			conflicts = append(conflicts, "--summary")
		}
		if explicitConn {
			conflicts = append(conflicts, "--connection")
		}
		if len(conflicts) > 0 {
			io.Error("--resource cannot be combined with " + strings.Join(conflicts, ", ") + ".")
			return console.CodeError, nil
		}
		sel, diagnostic := c.selectResource(ctx, query)
		if diagnostic != "" {
			io.Error(diagnostic)
			return console.CodeError, nil
		}
		only = sel
	}
	if openAPI || tsTypes {
		return c.executeContract(ctx, io, openAPI, tsTypes, asJSON, summary, explicitConn, only)
	}
	if only != nil {
		return renderInspectResource(only.resource(), asJSON, io)
	}

	report := c.Inspect(ctx, connName)

	if asJSON {
		io.SetOutputAs(console.Raw)
		var data []byte
		if summary {
			data, err = json.Marshal(report)
		} else {
			data, err = json.MarshalIndent(report, "", "  ")
		}
		if err != nil {
			return console.CodeError, err
		}
		io.Out(string(data))
		return console.CodeSuccess, nil
	}

	if summary {
		io.SetOutputAs(console.Raw)
		io.Out(formatInspectSummary(report))
		return console.CodeSuccess, nil
	}

	if err := renderInspectText(report, io); err != nil {
		return console.CodeError, err
	}
	return console.CodeSuccess, nil
}

// executeContract serves --openapi and --ts-types: the raw export on
// stdout, diagnostics on stderr. The two are exclusive with each other and
// with --json, --summary and --connection (no database is read). With only
// set, the export is of that one resource.
func (c *InspectCommand) executeContract(ctx context.Context, io *console.ConsoleIo, openAPI, tsTypes, asJSON, summary, explicitConn bool, only *resourceSelection) (int, error) {
	flag := "--openapi"
	if !openAPI {
		flag = "--ts-types"
	}
	var conflicts []string
	if openAPI && tsTypes {
		conflicts = append(conflicts, "--ts-types")
	}
	if asJSON {
		conflicts = append(conflicts, "--json")
	}
	if summary {
		conflicts = append(conflicts, "--summary")
	}
	if explicitConn {
		conflicts = append(conflicts, "--connection")
	}
	if len(conflicts) > 0 {
		io.Error(flag + " cannot be combined with " + strings.Join(conflicts, ", ") + ".")
		return console.CodeError, nil
	}

	var report InspectReport
	if only != nil {
		report = only.contractReport()
	} else {
		report = c.inspectContract(ctx)
	}
	io.SetOutputAs(console.Raw)
	if tsTypes {
		io.Out(strings.TrimSuffix(renderTSTypes(report), "\n"))
		return console.CodeSuccess, nil
	}
	out, warnings, errs := renderOpenAPI(report)
	for _, w := range warnings {
		io.Warning(w)
	}
	if len(errs) > 0 {
		for _, e := range errs {
			io.Error(e)
		}
		return console.CodeError, nil
	}
	io.Out(strings.TrimSuffix(out, "\n"))
	return console.CodeSuccess, nil
}

// inspectContract gathers what the contract exports read: the routes and
// the controllers. Plugins and migrations, and so the database, are left
// alone.
func (c *InspectCommand) inspectContract(ctx context.Context) InspectReport {
	report := InspectReport{
		App:         InspectApp{GoCakeVersion: version()},
		Routes:      []InspectRoute{},
		Controllers: []controller.Info{},
	}
	c.inspectRoutes(&report)
	c.inspectControllers(ctx, &report)
	return report
}

// Inspect gathers a deterministic topology report for the configured application.
func (c *InspectCommand) Inspect(ctx context.Context, connName string) InspectReport {
	if connName == "" {
		connName = "default"
	}
	report := InspectReport{
		App: InspectApp{
			GoCakeVersion: version(),
		},
		Plugins:     []InspectPlugin{},
		Routes:      []InspectRoute{},
		Controllers: []controller.Info{},
		Migrations: InspectMigrations{
			Connection: connName,
			Applied:    []int64{},
			Pending:    []int64{},
			Declared:   []int64{},
			Entries:    []InspectMigration{},
		},
	}

	c.inspectPlugins(&report)
	c.inspectRoutes(&report)
	c.inspectControllers(ctx, &report)
	c.inspectMigrations(ctx, connName, &report)

	return report
}

func (c *InspectCommand) inspectPlugins(report *InspectReport) {
	if c.app == nil {
		return
	}
	pa, ok := c.app.(core.PluginApplication)
	if !ok || pa == nil {
		return
	}
	pc := pa.Plugins()
	if pc == nil {
		return
	}
	report.App.HasPlugins = true
	hooks := core.Hooks()
	for p := range pc.All() {
		if p == nil {
			continue
		}
		enabled := make([]string, 0, len(hooks))
		for _, h := range hooks {
			if p.IsEnabled(h) {
				enabled = append(enabled, string(h))
			}
		}
		slices.Sort(enabled)
		report.Plugins = append(report.Plugins, InspectPlugin{
			Name:         p.Name(),
			Path:         p.Path(),
			EnabledHooks: enabled,
		})
	}
	slices.SortFunc(report.Plugins, func(a, b InspectPlugin) int {
		return strings.Compare(a.Name, b.Name)
	})
}

// routeCollection returns the routes to inspect: the collection given to
// the command, or else the application's. It returns nil when there is
// none.
func (c *InspectCommand) routeCollection() *routing.RouteCollection {
	rc := c.routes
	if rc == nil && c.app != nil {
		if provider, ok := c.app.(console.RouteCollectionProvider); ok && provider != nil {
			rc = provider.RouteCollection()
		}
		if rc == nil {
			if ra, ok := c.app.(routing.RoutingApplication); ok && ra != nil {
				rc = routing.LoadRoutes(nil, ra)
			}
		}
	}
	return rc
}

func (c *InspectCommand) inspectRoutes(report *InspectReport) {
	rc := c.routeCollection()
	if rc == nil {
		return
	}
	report.App.HasRoutes = true
	raw := rc.Routes()
	report.Routes = make([]InspectRoute, 0, len(raw))
	for _, r := range raw {
		report.Routes = append(report.Routes, toInspectRoute(r))
	}

	colliding := routeCollisions(raw)
	if len(colliding) == 0 {
		return
	}
	grouped := map[string][]InspectRoute{}
	for _, r := range colliding {
		grouped[r.Template()] = append(grouped[r.Template()], toInspectRoute(r))
	}
	uris := make([]string, 0, len(grouped))
	for uri := range grouped {
		uris = append(uris, uri)
	}
	slices.Sort(uris)
	report.Collisions = make([]InspectCollision, 0, len(uris))
	for _, uri := range uris {
		items := grouped[uri]
		slices.SortFunc(items, compareInspectRoute)
		report.Collisions = append(report.Collisions, InspectCollision{
			URI:    uri,
			Routes: items,
		})
	}
}

func toInspectRoute(r routing.RouteParser) InspectRoute {
	d := r.Defaults()
	methods := slices.Clone(r.Methods())
	if methods == nil {
		methods = []string{}
	} else {
		slices.Sort(methods)
	}
	mw := slices.Clone(r.Middleware())
	return InspectRoute{
		Name:       r.Name(),
		URI:        r.Template(),
		Methods:    methods,
		Plugin:     d["plugin"],
		Prefix:     d["prefix"],
		Controller: d["controller"],
		Action:     d["action"],
		Middleware: mw,
	}
}

func compareInspectRoute(a, b InspectRoute) int {
	if c := strings.Compare(a.Name, b.Name); c != 0 {
		return c
	}
	if c := strings.Compare(strings.Join(a.Methods, ","), strings.Join(b.Methods, ",")); c != 0 {
		return c
	}
	if c := strings.Compare(a.Controller, b.Controller); c != 0 {
		return c
	}
	return strings.Compare(a.Action, b.Action)
}

func (c *InspectCommand) inspectControllers(ctx context.Context, report *InspectReport) {
	if c.app != nil {
		if ca, ok := c.app.(core.ContainerApplication); ok && ca != nil && ca.Container() != nil {
			report.App.HasContainer = true
		}
	}
	factory := c.discoverControllerFactory(ctx)
	if factory == nil {
		return
	}
	report.App.HasControllers = true
	if infos := factory.Inspect(); len(infos) > 0 {
		report.Controllers = infos
	}
}

func (c *InspectCommand) discoverControllerFactory(ctx context.Context) *controller.Factory {
	if c.controllers != nil {
		return c.controllers
	}
	if c.app == nil {
		return nil
	}
	if fp, ok := c.app.(controller.FactoryProvider); ok && fp != nil {
		if f := fp.ControllerFactory(); f != nil {
			return f
		}
	}
	if hp, ok := c.app.(interface{ Handler() cakehttp.Handler }); ok && hp != nil {
		if f := factoryFromAny(hp.Handler()); f != nil {
			return f
		}
	}
	ca, ok := c.app.(core.ContainerApplication)
	if !ok || ca == nil {
		return nil
	}
	ctr := ca.Container()
	if ctr == nil {
		return nil
	}
	// Check already-registered concrete definitions first without invoking lazy factories.
	for _, id := range ctr.DefinitionIDs() {
		if def, exists := ctr.Definition(id); exists {
			if f := factoryFromAny(def.Concrete()); f != nil {
				return f
			}
		}
	}
	for _, id := range []string{
		"controller.Factory",
		"controllers",
		"ControllerFactory",
		"github.com/gocake-dev/gocake/controller.Factory",
	} {
		if !ctr.Has(id) {
			continue
		}
		if v, err := ctr.Get(ctx, id); err == nil {
			if f := factoryFromAny(v); f != nil {
				return f
			}
		}
	}
	return nil
}

func factoryFromAny(v any) *controller.Factory {
	switch x := v.(type) {
	case *controller.Factory:
		return x
	case controller.FactoryProvider:
		if x != nil {
			return x.ControllerFactory()
		}
	}
	return nil
}

func (c *InspectCommand) inspectMigrations(ctx context.Context, connName string, report *InspectReport) {
	if c.migrationSource == nil {
		return
	}
	report.App.HasMigrations = true
	report.Migrations.Configured = true

	declaredMigs := c.migrationSource.Migrations()
	declaredByVersion := make(map[int64]string, len(declaredMigs))
	for _, m := range declaredMigs {
		b := reflectMigrationInfo(m)
		report.Migrations.Declared = append(report.Migrations.Declared, b.version)
		declaredByVersion[b.version] = b.name
	}
	slices.Sort(report.Migrations.Declared)

	setDeclaredOnly := func(reason string) {
		report.Migrations.DBReachable = false
		report.Migrations.DBError = reason
		entries := make([]InspectMigration, 0, len(report.Migrations.Declared))
		for _, v := range report.Migrations.Declared {
			entries = append(entries, InspectMigration{
				Version: v,
				Name:    declaredByVersion[v],
				Status:  "declared",
			})
		}
		report.Migrations.Entries = entries
	}

	conn, err := datasource.Get(connName)
	if err != nil {
		setDeclaredOnly(err.Error())
		return
	}
	db, ok := conn.(*database.Connection)
	if !ok {
		setDeclaredOnly(fmt.Sprintf("connection %q is not a database connection", connName))
		return
	}
	if reason := sqliteMissingFileReason(db); reason != "" {
		setDeclaredOnly(reason)
		return
	}
	if err := db.Connect(ctx); err != nil {
		setDeclaredOnly(err.Error())
		return
	}
	adapter, err := migrations.NewAdapter(db, migrations.DefaultSchemaTable)
	if err != nil {
		setDeclaredOnly(err.Error())
		return
	}
	hasSchemaTable, err := adapter.HasTable(ctx, migrations.DefaultSchemaTable)
	if err != nil {
		setDeclaredOnly(err.Error())
		return
	}

	report.Migrations.DBReachable = true
	appliedMap := map[int64]migrations.VersionLogEntry{}
	if hasSchemaTable {
		logEntries, err := adapter.VersionLog(ctx)
		if err != nil {
			setDeclaredOnly(err.Error())
			return
		}
		for _, e := range logEntries {
			appliedMap[e.Version] = e
		}
	}

	entries := make([]InspectMigration, 0, len(report.Migrations.Declared)+len(appliedMap))
	for _, v := range report.Migrations.Declared {
		name := declaredByVersion[v]
		if _, applied := appliedMap[v]; applied {
			report.Migrations.Applied = append(report.Migrations.Applied, v)
			entries = append(entries, InspectMigration{Version: v, Name: name, Status: "up"})
			delete(appliedMap, v)
		} else {
			report.Migrations.Pending = append(report.Migrations.Pending, v)
			entries = append(entries, InspectMigration{Version: v, Name: name, Status: "down"})
		}
	}
	for v, e := range appliedMap {
		report.Migrations.Applied = append(report.Migrations.Applied, v)
		report.Migrations.Missing = append(report.Migrations.Missing, v)
		entries = append(entries, InspectMigration{Version: v, Name: e.MigrationName, Status: "missing"})
	}
	slices.Sort(report.Migrations.Applied)
	slices.Sort(report.Migrations.Pending)
	slices.Sort(report.Migrations.Missing)
	slices.SortFunc(entries, func(a, b InspectMigration) int {
		return cmp.Compare(a.Version, b.Version)
	})
	report.Migrations.Entries = entries
}

func sqliteMissingFileReason(db *database.Connection) string {
	cfg := db.Config()
	driver, _ := cfg["driver"].(string)
	if !strings.EqualFold(driver, "Sqlite") {
		return ""
	}
	dbPath, _ := cfg["database"].(string)
	if dbPath == "" || dbPath == ":memory:" || strings.HasPrefix(dbPath, "file::memory:") || strings.Contains(dbPath, "mode=memory") {
		return ""
	}
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return fmt.Sprintf("sqlite database file %q does not exist yet", dbPath)
	}
	return ""
}

type migrationMeta struct {
	version int64
	name    string
}

func reflectMigrationInfo(m migrations.Migration) migrationMeta {
	// Source.Add sets BaseMigration.version and BaseMigration.name via the
	// public Version() / Name() accessors on *BaseMigration.
	type versionNamer interface {
		Version() int64
		Name() string
	}
	if vn, ok := m.(versionNamer); ok {
		return migrationMeta{version: vn.Version(), name: vn.Name()}
	}
	return migrationMeta{}
}

func formatInspectSummary(report InspectReport) string {
	var b strings.Builder
	writeLine := func(s string) bool {
		if b.Len()+len(s)+1 > maxInspectSummaryBytes {
			return false
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(s)
		return true
	}

	writeLine(fmt.Sprintf("GoCake Inspect (gocake %s)", report.App.GoCakeVersion))

	if len(report.Plugins) == 0 {
		writeLine("Plugins (0): none")
	} else {
		parts := make([]string, 0, len(report.Plugins))
		for _, p := range report.Plugins {
			parts = append(parts, fmt.Sprintf("%s[%s]", p.Name, strings.Join(p.EnabledHooks, ",")))
		}
		writeLimitedList(&b, fmt.Sprintf("Plugins (%d)", len(report.Plugins)), parts)
	}

	writeLine(fmt.Sprintf("Routes (%d, %d collisions):", len(report.Routes), len(report.Collisions)))
	routesLimit := len(report.Routes)
	const routeBudget = 2000
	routesStart := b.Len()
	for i, r := range report.Routes {
		if i >= maxSummaryRoutes || (b.Len()-routesStart) >= routeBudget {
			routesLimit = i
			break
		}
		methods := "*"
		if len(r.Methods) > 0 {
			methods = strings.Join(r.Methods, ",")
		}
		target := formatRouteTarget(r)
		line := fmt.Sprintf("  %s %s -> %s", methods, r.URI, target)
		if len(r.Middleware) > 0 {
			line += " [" + strings.Join(r.Middleware, ",") + "]"
		}
		if b.Len()+len(line)+40 > maxInspectSummaryBytes {
			routesLimit = i
			break
		}
		writeLine(line)
	}
	if routesLimit < len(report.Routes) {
		writeOverflow(&b, len(report.Routes)-routesLimit)
	}
	if len(report.Collisions) > 0 {
		writeLine("Collisions:")
		for _, col := range report.Collisions {
			names := make([]string, 0, len(col.Routes))
			for _, r := range col.Routes {
				names = append(names, r.Name)
			}
			if !writeLine(fmt.Sprintf("  %s: %s", col.URI, strings.Join(names, ", "))) {
				break
			}
		}
	}

	writeLine(fmt.Sprintf("Controllers (%d):", len(report.Controllers)))
	ctrlsLimit := len(report.Controllers)
	for i, ctrl := range report.Controllers {
		if i >= maxSummaryControllers {
			ctrlsLimit = i
			break
		}
		line := "  " + ctrl.Name
		if len(ctrl.Actions) > 0 {
			line += " actions=[" + strings.Join(ctrl.Actions, ",") + "]"
		}
		if ctrl.Scaffold != nil {
			line += " " + formatScaffoldCompact(ctrl.Scaffold)
		}
		if b.Len()+len(line)+40 > maxInspectSummaryBytes {
			ctrlsLimit = i
			break
		}
		writeLine(line)
	}
	if ctrlsLimit < len(report.Controllers) {
		writeOverflow(&b, len(report.Controllers)-ctrlsLimit)
	}

	m := report.Migrations
	switch {
	case !m.Configured:
		writeLine("Migrations: not configured")
	case !m.DBReachable:
		versions := formatInt64s(m.Declared)
		writeLine(fmt.Sprintf("Migrations (offline, %d declared): %s", len(m.Declared), versions))
	default:
		writeLine(fmt.Sprintf("Migrations (db ok, conn=%s): applied=%d pending=%d declared=%d",
			m.Connection, len(m.Applied), len(m.Pending), len(m.Declared)))
		if len(m.Pending) > 0 {
			writeLine("  pending: " + formatInt64s(m.Pending))
		}
		if len(m.Missing) > 0 {
			writeLine("  missing: " + formatInt64s(m.Missing))
		}
	}

	return b.String()
}

func writeLimitedList(b *strings.Builder, label string, items []string) {
	line := label + ": " + strings.Join(items, ", ")
	if b.Len()+len(line)+1 <= maxInspectSummaryBytes {
		b.WriteByte('\n')
		b.WriteString(line)
		return
	}
	b.WriteByte('\n')
	b.WriteString(label + ":")
	for i, item := range items {
		next := "  " + item
		if b.Len()+len(next)+1 > maxInspectSummaryBytes-32 {
			fmt.Fprintf(b, "\n  ... (+%d more)", len(items)-i)
			return
		}
		b.WriteByte('\n')
		b.WriteString(next)
	}
}

func writeOverflow(b *strings.Builder, rem int) {
	if rem <= 0 {
		return
	}
	msg := fmt.Sprintf("\n  ... (+%d more)", rem)
	if b.Len()+len(msg) <= maxInspectSummaryBytes {
		b.WriteString(msg)
	}
}

func formatRouteTarget(r InspectRoute) string {
	var target strings.Builder
	if r.Plugin != "" {
		target.WriteString(r.Plugin + ".")
	}
	if r.Prefix != "" {
		target.WriteString(r.Prefix + "/")
	}
	target.WriteString(r.Controller)
	if r.Action != "" {
		target.WriteString("." + r.Action)
	}
	if target.Len() == 0 {
		return r.Name
	}
	return target.String()
}

func formatScaffoldCompact(s *controller.ScaffoldMetadata) string {
	var parts []string
	if s.TableAlias != "" {
		parts = append(parts, "table="+s.TableAlias)
	}
	if s.JSON {
		parts = append(parts, "json=true")
	}
	if len(s.Filters) > 0 {
		fNames := make([]string, 0, len(s.Filters))
		for _, f := range s.Filters {
			fNames = append(fNames, f.Field)
		}
		parts = append(parts, "filters=["+strings.Join(fNames, ",")+"]")
	}
	if hooks := scaffoldHooks(s); len(hooks) > 0 {
		parts = append(parts, "hooks=["+strings.Join(hooks, ",")+"]")
	}
	return "scaffold(" + strings.Join(parts, " ") + ")"
}

func scaffoldHooks(s *controller.ScaffoldMetadata) []string {
	var hooks []string
	if s.HasScopeQuery {
		hooks = append(hooks, "ScopeQuery")
	}
	if s.HasAuthorize {
		hooks = append(hooks, "Authorize")
	}
	if s.HasBeforeMarshal {
		hooks = append(hooks, "BeforeMarshal")
	}
	if s.HasAfterSave {
		hooks = append(hooks, "AfterSave")
	}
	if s.HasAssociationOptions {
		hooks = append(hooks, "AssociationOptions")
	}
	return hooks
}

func formatInt64s(vals []int64) string {
	if len(vals) == 0 {
		return "none"
	}
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = strconv.FormatInt(v, 10)
	}
	return strings.Join(parts, ", ")
}

func renderInspectText(report InspectReport, io *console.ConsoleIo) error {
	io.Out(fmt.Sprintf("<info>GoCake Inspect</info> (gocake %s)", report.App.GoCakeVersion))
	io.Out()

	io.Out(fmt.Sprintf("<info>Plugins (%d)</info>", len(report.Plugins)))
	if len(report.Plugins) > 0 {
		rows := [][]string{{"Name", "Path", "Enabled Hooks"}}
		for _, p := range report.Plugins {
			rows = append(rows, []string{p.Name, p.Path, strings.Join(p.EnabledHooks, ", ")})
		}
		if err := console.NewTableHelper(io).Output(rows); err != nil {
			return err
		}
	} else {
		io.Out("None")
	}
	io.Out()

	io.Out(fmt.Sprintf("<info>Routes (%d)</info>", len(report.Routes)))
	if len(report.Routes) > 0 {
		rows := [][]string{{"Name", "URI", "Methods", "Plugin", "Prefix", "Controller", "Action"}}
		for _, r := range report.Routes {
			rows = append(rows, []string{
				r.Name, r.URI, strings.Join(r.Methods, ", "), r.Plugin, r.Prefix, r.Controller, r.Action,
			})
		}
		if err := console.NewTableHelper(io).Output(rows); err != nil {
			return err
		}
	} else {
		io.Out("None")
	}
	if len(report.Collisions) > 0 {
		io.Warning(fmt.Sprintf("Detected %d route collision URI(s).", len(report.Collisions)))
	}
	io.Out()

	io.Out(fmt.Sprintf("<info>Controllers (%d)</info>", len(report.Controllers)))
	if len(report.Controllers) > 0 {
		rows := [][]string{{"Name", "Type", "Actions", "Scaffold"}}
		for _, ctrl := range report.Controllers {
			scaf := ""
			if ctrl.Scaffold != nil {
				scaf = formatScaffoldCompact(ctrl.Scaffold)
			}
			rows = append(rows, []string{ctrl.Name, ctrl.Type, strings.Join(ctrl.Actions, ", "), scaf})
		}
		if err := console.NewTableHelper(io).Output(rows); err != nil {
			return err
		}
	} else {
		io.Out("None")
	}
	io.Out()

	io.Out("<info>Migrations</info>")
	m := report.Migrations
	switch {
	case !m.Configured:
		io.Out("Not configured")
	case len(m.Entries) == 0:
		io.Out("No migrations declared")
	default:
		if !m.DBReachable && m.DBError != "" {
			io.Out(fmt.Sprintf("<comment>Database unreachable (%s): %s</comment>", m.Connection, m.DBError))
		}
		rows := [][]string{{"Version", "Name", "Status"}}
		for _, e := range m.Entries {
			rows = append(rows, []string{strconv.FormatInt(e.Version, 10), e.Name, e.Status})
		}
		if err := console.NewTableHelper(io).Output(rows); err != nil {
			return err
		}
	}
	return nil
}
