package console_test

import (
	"context"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
)

// exampleCommand is TestPlugin's ExampleCommand.
type exampleCommand struct{ console.BaseCommand }

func (c *exampleCommand) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	io.Out("This is the main method called from TestPlugin ExampleCommand")
	return console.CodeSuccess, nil
}

// TestPlugin's commands, which CakePHP finds in its src/Command.
var (
	pluginExample = &exampleCommand{}
	pluginSample  = &sampleCommand{}
	pluginCompany = &demoCommand{}
)

// commandsPlugin lists its commands, as a Go plugin does in place of
// CakePHP's src/Command directory.
type commandsPlugin struct {
	*core.BasePlugin
	commands map[string]console.Command
}

func (p *commandsPlugin) Commands() map[string]console.Command { return p.commands }

// ownConsolePlugin adds a command of its own on top of the default.
type ownConsolePlugin struct {
	commandsPlugin
	plugins *core.PluginCollection
}

func (p *ownConsolePlugin) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.AddMany(commands.DiscoverPlugin(p.plugins, p.Name())).Add("own", &demoCommand{})
}

// testPlugins returns a collection of TestPlugin and
// Company/TestPluginThree, as CakePHP's loadPlugins.
func testPlugins(t *testing.T) *core.PluginCollection {
	t.Helper()
	plugins := core.NewPluginCollection(core.NewConfigure())
	for _, p := range []core.Plugin{
		&commandsPlugin{core.NewBasePlugin(core.PluginOptions{Name: "TestPlugin"}),
			map[string]console.Command{"example": pluginExample, "sample": pluginSample}},
		&commandsPlugin{core.NewBasePlugin(core.PluginOptions{Name: "Company/TestPluginThree"}),
			map[string]console.Command{"company": pluginCompany}},
	} {
		if err := plugins.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	return plugins
}

func keys(m map[string]console.Command) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// Ports: Console/CommandCollectionTest::testDiscoverPlugin, Console/CommandCollectionTest::testDiscoverPluginUnknown
//
// A plugin's commands get a long name that cannot clash, and their short
// name only when the application has not taken it: the application's
// commands win.
func TestDiscoverPlugin(t *testing.T) {
	plugins := testPlugins(t)
	commands := console.NewCommandCollection().Add("sample", &demoCommand{})

	got := commands.DiscoverPlugin(plugins, "TestPlugin")
	if want := []string{"example", "test_plugin.example", "test_plugin.sample"}; !slices.Equal(keys(got), want) {
		t.Fatalf("names %v, want %v", keys(got), want)
	}
	if got["example"] != pluginExample || got["test_plugin.example"] != pluginExample {
		t.Error("example and test_plugin.example are not the plugin's ExampleCommand")
	}
	if got["test_plugin.sample"] != pluginSample {
		t.Error("test_plugin.sample is not the plugin's SampleCommand")
	}

	got = commands.DiscoverPlugin(plugins, "Company/TestPluginThree")
	if want := []string{"company", "company/test_plugin_three.company"}; !slices.Equal(keys(got), want) {
		t.Fatalf("names %v, want %v", keys(got), want)
	}
	if got["company"] != got["company/test_plugin_three.company"] {
		t.Error("the short and long names are different commands")
	}

	if got := commands.DiscoverPlugin(plugins, "Nope"); len(got) != 0 {
		t.Errorf("unknown plugin has commands %v", keys(got))
	}
	if got := commands.DiscoverPlugin(plugins, "TestPlugin"); plugins.Has("Nope") || len(got) == 0 {
		t.Error("discovering an unknown plugin loaded it")
	}
}

// Ports: Core/BasePluginTest::testConsole, Core/BasePluginTest::testConsoleFind
//
// A plugin without commands leaves the collection as it is; a plugin's
// commands are added under their short and long names.
func TestPluginConsole(t *testing.T) {
	bare := core.NewPluginCollection(core.NewConfigure())
	if err := bare.Add(core.NewBasePlugin(core.PluginOptions{Name: "Bare"})); err != nil {
		t.Fatal(err)
	}
	commands := console.NewCommandCollection()
	if got := console.PluginConsole(bare, commands); got != commands || got.Len() != 0 {
		t.Fatalf("a plugin without commands changed the collection: %v", got.Keys())
	}

	got := console.PluginConsole(testPlugins(t), console.NewCommandCollection())
	for _, name := range []string{"sample", "test_plugin.sample", "example", "test_plugin.example", "company"} {
		if !got.Has(name) {
			t.Errorf("no command %q in %v", name, got.Keys())
		}
	}
}

// A plugin with its own Console method replaces the default, and a plugin
// whose console hook is off adds nothing.
func TestPluginConsoleHook(t *testing.T) {
	plugins := core.NewPluginCollection(core.NewConfigure())
	own := &ownConsolePlugin{commandsPlugin{core.NewBasePlugin(core.PluginOptions{Name: "Own"}),
		map[string]console.Command{"tool": &demoCommand{}}}, plugins}
	off := &commandsPlugin{core.NewBasePlugin(core.PluginOptions{Name: "Off", Hooks: map[core.Hook]bool{core.HookConsole: false}}),
		map[string]console.Command{"quiet": &demoCommand{}}}
	for _, p := range []core.Plugin{own, off} {
		if err := plugins.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	got := console.PluginConsole(plugins, console.NewCommandCollection()).Keys()
	if want := []string{"own.tool", "tool", "own"}; !slices.Equal(got, want) {
		t.Errorf("commands %v, want %v", got, want)
	}
}

// bootPlugin records that the runner bootstrapped it.
type bootPlugin struct {
	*core.BasePlugin
	booted *int
}

func (p bootPlugin) Bootstrap(context.Context, *core.PluginCollection) error {
	*p.booted++
	return nil
}

// pluginRunnerApp is a testApp with plugins.
type pluginRunnerApp struct {
	*testApp
	plugins *core.PluginCollection
}

func (a pluginRunnerApp) Plugins() *core.PluginCollection { return a.plugins }

// The runner of an application with plugins bootstraps them after the
// application and adds their commands after the application's, which
// keep their short names (CakePHP's CommandRunner::run).
func TestCommandRunnerRunsPluginHooks(t *testing.T) {
	plugins := testPlugins(t)
	booted := 0
	if err := plugins.Add(bootPlugin{core.NewBasePlugin(core.PluginOptions{Name: "Boot"}), &booted}); err != nil {
		t.Fatal(err)
	}
	app := pluginRunnerApp{(&testApp{}).add("sample", &demoCommand{}), plugins}

	code, out := run(t, app, "cake", "cake", "example")
	if code != console.CodeSuccess {
		t.Fatalf("exit code %d: %s", code, out)
	}
	wantContains(t, out, "TestPlugin ExampleCommand")
	if app.bootstrapped != 1 || booted != 1 {
		t.Errorf("application bootstrapped %d times, plugin %d, want 1 and 1", app.bootstrapped, booted)
	}

	_, out = run(t, app, "cake", "cake", "test_plugin.sample")
	wantContains(t, out, "This is the main method called from SampleCommand")
}

type consoleEventsPlugin struct {
	*core.BasePlugin
}

func (p *consoleEventsPlugin) Events(em *event.Manager) *event.Manager {
	em.On("testTrue", event.Func(func(_ context.Context, e *event.Event) error {
		e.SetResult(true)
		return nil
	}))
	return em
}

type eventPluginRunnerApp struct {
	*testApp
	event.Dispatcher
	plugins *core.PluginCollection
}

func (a *eventPluginRunnerApp) Plugins() *core.PluginCollection { return a.plugins }

// Ports: Core/BasePluginTest::testConsoleEventsAreRegistered
//
// CommandRunner registers plugin event listeners on the application's
// event manager when bootstrapping plugins for a CLI command.
func TestCommandRunnerRegistersPluginEvents(t *testing.T) {
	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(&consoleEventsPlugin{core.NewBasePlugin(core.PluginOptions{Name: "Events"})}); err != nil {
		t.Fatal(err)
	}
	app := &eventPluginRunnerApp{testApp: (&testApp{}).add("version", &demoCommand{}), plugins: plugins}
	code, _ := run(t, app, "cake", "cake", "version")
	if code != console.CodeSuccess {
		t.Fatalf("exit code %d, want 0", code)
	}
	if len(app.EventManager().Listeners("testTrue")) == 0 {
		t.Error("expected plugin event listener to be registered during console run")
	}
}
