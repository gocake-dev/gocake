package console_test

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/routing"
)

type eventedApp struct {
	event.Dispatcher
	plugins *core.PluginCollection
	routes  *routing.RouteCollection

	bootstrapCalls int
	routesCalls    int
	consoleCalls   int
	customFired    bool
	extraCmds      map[string]console.Command
	onEvents       func(em *event.Manager)
}

func newEventedApp() *eventedApp {
	a := &eventedApp{
		plugins: core.NewPluginCollection(nil),
		routes:  routing.NewRouteCollection(),
	}
	a.SetEventManager(event.NewManager())
	return a
}

func (a *eventedApp) Bootstrap(context.Context) error {
	a.bootstrapCalls++
	return nil
}

func (a *eventedApp) Events(em *event.Manager) *event.Manager {
	if a.onEvents != nil {
		a.onEvents(em)
	}
	return em
}

func (a *eventedApp) Plugins() *core.PluginCollection { return a.plugins }

func (a *eventedApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	a.consoleCalls++
	commands.Add("version", &command.VersionCommand{})
	if a.extraCmds != nil {
		commands.AddMany(a.extraCmds)
	}
	return commands
}

func (a *eventedApp) RouteCollection() *routing.RouteCollection { return a.routes }

func (a *eventedApp) Routes(rb *routing.RouteBuilder) {
	a.routesCalls++
	rb.Connect("/", map[string]string{"controller": "Pages", "action": "display"}, routing.RouteOptions{})
	rb.Connect("/articles", map[string]string{"controller": "Articles", "action": "index"}, routing.RouteOptions{})
	rb.Connect("/articles/:id", map[string]string{"controller": "Articles", "action": "view"}, routing.RouteOptions{})
}

type hookTrackingPlugin struct {
	*core.BasePlugin
	bootstrapCalls int
	consoleCalls   int
	routesCalls    int
	eventFired     bool
}

func (p *hookTrackingPlugin) Bootstrap(context.Context, *core.PluginCollection) error {
	p.bootstrapCalls++
	return nil
}

func (p *hookTrackingPlugin) Console(commands *console.CommandCollection) *console.CommandCollection {
	p.consoleCalls++
	return commands
}

func (p *hookTrackingPlugin) Routes(rb *routing.RouteBuilder) {
	p.routesCalls++
	rb.Connect("/plugin-route", map[string]string{"controller": "Plugin", "action": "index"}, routing.RouteOptions{})
}

func (p *hookTrackingPlugin) Events(em *event.Manager) *event.Manager {
	em.On("Test.commandEvent", event.Func(func(_ context.Context, _ *event.Event) error {
		p.eventFired = true
		return nil
	}))
	return em
}

type dispatchEventCommand struct {
	console.BaseCommand
	eventName string
}

func (c *dispatchEventCommand) Execute(ctx context.Context, _ *console.Arguments, _ *console.ConsoleIo) (int, error) {
	if err := c.EventManager().Dispatch(ctx, event.New(c.eventName, c, nil)); err != nil {
		return console.CodeError, err
	}
	return console.CodeSuccess, nil
}

// Ports: Console/CommandRunnerTest::testEventManagerProxies
func TestCommandRunnerEventManagerProxies(t *testing.T) {
	app := newEventedApp()
	runner := console.NewCommandRunner(app, "cake")
	if runner.EventManager() != app.EventManager() {
		t.Fatal("runner.EventManager() should proxy to application's EventManager")
	}
}

// Ports: Console/CommandRunnerTest::testGetEventManagerNonEventedApplication
func TestCommandRunnerGetEventManagerNonEventedApplication(t *testing.T) {
	app := &testApp{}
	runner := console.NewCommandRunner(app, "cake")
	if runner.EventManager() != event.Instance() {
		t.Fatal("runner.EventManager() should return global event.Instance() for non-evented apps")
	}
}

// Ports: Console/CommandRunnerTest::testRunTriggersBuildCommandsEvent
func TestCommandRunnerTriggersBuildCommandsEvent(t *testing.T) {
	app := newEventedApp()
	runner := console.NewCommandRunner(app, "cake")

	triggered := false
	runner.EventManager().On("Console.buildCommands", event.Func(func(_ context.Context, e *event.Event) error {
		if _, ok := e.Data("commands").(*console.CommandCollection); !ok {
			t.Errorf("expected *CommandCollection in event data, got %T", e.Data("commands"))
		}
		triggered = true
		return nil
	}))

	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	code, err := runner.Run(context.Background(), []string{"cake", "--version"}, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("Run = %d, %v", code, err)
	}
	if !triggered {
		t.Fatal("Console.buildCommands event was not triggered")
	}
}

// Ports: Console/CommandRunnerTest::testRunTriggersCommandEvents
func TestCommandRunnerTriggersCommandEvents(t *testing.T) {
	app := newEventedApp()
	runner := console.NewCommandRunner(app, "cake")

	var started, finished bool
	runner.EventManager().On("Command.beforeExecute", event.Func(func(_ context.Context, e *event.Event) error {
		if _, ok := e.Subject().(*command.VersionCommand); !ok {
			t.Errorf("beforeExecute subject = %T, want *command.VersionCommand", e.Subject())
		}
		if _, ok := e.Data("args").(*console.Arguments); !ok {
			t.Errorf("beforeExecute args = %T", e.Data("args"))
		}
		if _, ok := e.Data("io").(*console.ConsoleIo); !ok {
			t.Errorf("beforeExecute io = %T", e.Data("io"))
		}
		started = true
		return nil
	}))
	runner.EventManager().On("Command.afterExecute", event.Func(func(_ context.Context, e *event.Event) error {
		if _, ok := e.Subject().(*command.VersionCommand); !ok {
			t.Errorf("afterExecute subject = %T, want *command.VersionCommand", e.Subject())
		}
		if _, ok := e.Data("args").(*console.Arguments); !ok {
			t.Errorf("afterExecute args = %T", e.Data("args"))
		}
		if _, ok := e.Data("io").(*console.ConsoleIo); !ok {
			t.Errorf("afterExecute io = %T", e.Data("io"))
		}
		if res, ok := e.Data("result").(int); !ok || res != console.CodeSuccess {
			t.Errorf("afterExecute result = %v, want CodeSuccess", e.Data("result"))
		}
		finished = true
		return nil
	}))

	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	code, err := runner.Run(context.Background(), []string{"cake", "--version"}, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("Run = %d, %v", code, err)
	}
	if !started || !finished {
		t.Fatalf("started=%v finished=%v, want both true", started, finished)
	}
}

// Ports: Console/CommandRunnerTest::testRunCallsPluginHookMethods
func TestCommandRunnerCallsPluginHookMethods(t *testing.T) {
	app := newEventedApp()
	p := &hookTrackingPlugin{BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "HookPlugin"})}
	if err := app.plugins.Add(p); err != nil {
		t.Fatal(err)
	}

	runner := console.NewCommandRunner(app, "cake")
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	code, err := runner.Run(context.Background(), []string{"cake", "--version"}, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("Run = %d, %v", code, err)
	}
	if app.bootstrapCalls != 1 || app.consoleCalls != 1 || app.routesCalls != 1 {
		t.Fatalf("app hooks: bootstrap=%d console=%d routes=%d", app.bootstrapCalls, app.consoleCalls, app.routesCalls)
	}
	if p.bootstrapCalls != 1 || p.consoleCalls != 1 || p.routesCalls != 1 {
		t.Fatalf("plugin hooks: bootstrap=%d console=%d routes=%d", p.bootstrapCalls, p.consoleCalls, p.routesCalls)
	}
}

// Ports: Console/CommandRunnerTest::testRunLoadsRoutes
func TestCommandRunnerLoadsRoutes(t *testing.T) {
	app := newEventedApp()
	runner := console.NewCommandRunner(app, "cake")
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	code, err := runner.Run(context.Background(), []string{"cake", "--version"}, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("Run = %d, %v", code, err)
	}
	if runner.Routes() == nil || len(runner.Routes().Routes()) <= 2 {
		t.Fatalf("expected > 2 routes loaded, got %v", runner.Routes())
	}
}

// Ports: Console/CommandRunnerTest::testRunRegistersEventsEarly
func TestCommandRunnerRegistersEventsEarly(t *testing.T) {
	app := newEventedApp()
	app.onEvents = func(em *event.Manager) {
		em.On("Test.customEvent", event.Func(func(_ context.Context, _ *event.Event) error {
			app.customFired = true
			return nil
		}))
	}

	runner := console.NewCommandRunner(app, "cake")
	runner.EventManager().On("Console.buildCommands", event.Func(func(ctx context.Context, _ *event.Event) error {
		return runner.EventManager().Dispatch(ctx, event.New("Test.customEvent", runner, nil))
	}))

	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	code, err := runner.Run(context.Background(), []string{"cake", "--version"}, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("Run = %d, %v", code, err)
	}
	if !app.customFired {
		t.Fatal("expected custom event registered in Events() to fire during Console.buildCommands")
	}
}

// Ports: Console/CommandRunnerTest::testRunRegistersPluginEventsForCommands
func TestCommandRunnerRegistersPluginEventsForCommands(t *testing.T) {
	app := newEventedApp()
	p := &hookTrackingPlugin{BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "EventPlugin"})}
	if err := app.plugins.Add(p); err != nil {
		t.Fatal(err)
	}
	app.extraCmds = map[string]console.Command{
		"test_command": &dispatchEventCommand{eventName: "Test.commandEvent"},
	}

	runner := console.NewCommandRunner(app, "cake")
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	code, err := runner.Run(context.Background(), []string{"cake", "test_command"}, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("Run = %d, %v", code, err)
	}
	if !p.eventFired {
		t.Fatal("expected plugin event listener to fire when dispatched by command")
	}
}
