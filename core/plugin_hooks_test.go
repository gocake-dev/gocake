package core

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// Bootstrap is TestPlugin's config/bootstrap.php: it writes a setting.
func (p *testPlugin) Bootstrap(context.Context, *PluginCollection) error {
	return AppConfig().Write("PluginTest.test_plugin.bootstrap", "loaded plugin bootstrap")
}

// hookPlugin records its bootstrap in log, and may fail or add a plugin.
type hookPlugin struct {
	*BasePlugin
	log  *[]string
	err  error
	adds Plugin
}

func (p *hookPlugin) Bootstrap(_ context.Context, plugins *PluginCollection) error {
	*p.log = append(*p.log, p.Name())
	if p.adds != nil {
		if err := plugins.Add(p.adds); err != nil {
			return err
		}
	}
	return p.err
}

// Ports: Core/BasePluginTest::testConfigForRoutesAndBootstrap
//
// An application turns off a plugin's routes or bootstrap in its plugin
// list; the other hooks stay on.
func TestBasePluginHookSwitches(t *testing.T) {
	p := NewBasePlugin(PluginOptions{Name: "Hooks", Hooks: map[Hook]bool{HookBootstrap: false, HookRoutes: false}})
	for hook, want := range map[Hook]bool{
		HookRoutes: false, HookBootstrap: false,
		HookConsole: true, HookMiddleware: true, HookServices: true,
		HookEvents: true, HookJobs: true, HookRealtime: true,
		HookMigrations: true, HookTemplates: true, HookPermissions: true,
	} {
		if got := p.IsEnabled(hook); got != want {
			t.Errorf("IsEnabled(%s) = %v, want %v", hook, got, want)
		}
	}
}

func TestHooksJobsAndRealtime(t *testing.T) {
	all := Hooks()
	for _, want := range []Hook{
		HookBootstrap, HookConsole, HookMiddleware, HookRoutes, HookServices,
		HookEvents, HookJobs, HookRealtime, HookMigrations, HookTemplates, HookPermissions,
	} {
		if !want.Valid() || !slices.Contains(all, want) {
			t.Errorf("hook %q missing from Hooks() = %v", want, all)
		}
	}

	on := NewBasePlugin(PluginOptions{Name: "RealtimeJobsOn"})
	off := NewBasePlugin(PluginOptions{
		Name: "RealtimeJobsOff",
		Hooks: map[Hook]bool{
			HookJobs: false, HookRealtime: false,
			HookMigrations: false, HookTemplates: false, HookPermissions: false,
		},
	})
	plugins := NewPluginCollection(NewConfigure())
	mustAdd(t, plugins, on)
	mustAdd(t, plugins, off)

	for _, hook := range []Hook{HookJobs, HookRealtime, HookMigrations, HookTemplates, HookPermissions} {
		if got := slices.Collect(plugins.With(hook)); !slices.Equal(got, []Plugin{on}) {
			t.Errorf("With(%s) = %v, want [%v]", hook, got, on)
		}
	}

	off.Enable(HookJobs)
	off.Enable(HookMigrations)
	on.Disable(HookRealtime)
	on.Disable(HookTemplates)
	if got := slices.Collect(plugins.With(HookJobs)); !slices.Equal(got, []Plugin{on, off}) {
		t.Errorf("after Enable(HookJobs): With(HookJobs) = %v, want [%v, %v]", got, on, off)
	}
	if got := slices.Collect(plugins.With(HookMigrations)); !slices.Equal(got, []Plugin{on, off}) {
		t.Errorf("after Enable(HookMigrations): With(HookMigrations) = %v, want [%v, %v]", got, on, off)
	}
	if got := slices.Collect(plugins.With(HookRealtime)); !slices.Equal(got, []Plugin{}) {
		t.Errorf("after Disable(HookRealtime): With(HookRealtime) = %v, want empty", got)
	}
	if got := slices.Collect(plugins.With(HookTemplates)); !slices.Equal(got, []Plugin{}) {
		t.Errorf("after Disable(HookTemplates): With(HookTemplates) = %v, want empty", got)
	}
}

// Ports: Core/BasePluginTest::testBootstrap, Core/BasePluginTest::testBootstrapSkipMissingFile
//
// A plugin's bootstrap is where it sets itself up (CakePHP's
// config/bootstrap.php); a plugin without one must not stop the
// application from starting.
func TestPluginCollectionBootstrap(t *testing.T) {
	const key = "PluginTest.test_plugin.bootstrap"
	t.Cleanup(func() {
		if err := AppConfig().Delete(key); err != nil {
			t.Error(err)
		}
	})
	c := testPlugins(t)
	mustAdd(t, c, newTestPlugin(t))
	mustAdd(t, c, NewBasePlugin(PluginOptions{Name: "Bare"}))
	if AppConfig().Check(key) {
		t.Fatalf("%s set before the bootstrap", key)
	}
	if err := c.Bootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := AppConfig().Read(key); got != "loaded plugin bootstrap" {
		t.Errorf("%s = %v after the bootstrap", key, got)
	}
}

// The bootstraps run in the order the plugins were added, skip plugins
// whose bootstrap is off, take in plugins added by a bootstrap (as
// CakePHP's live iteration does), and stop at the first error.
func TestPluginCollectionBootstrapOrder(t *testing.T) {
	var log []string
	plugin := func(name string, on bool) *hookPlugin {
		return &hookPlugin{BasePlugin: NewBasePlugin(PluginOptions{Name: name, Hooks: map[Hook]bool{HookBootstrap: on}}), log: &log}
	}
	c := NewPluginCollection(NewConfigure())
	first, off, adder := plugin("First", true), plugin("Off", false), plugin("Adder", true)
	adder.adds = plugin("Added", true)
	for _, p := range []Plugin{first, off, adder} {
		mustAdd(t, c, p)
	}
	if err := c.Bootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"First", "Adder", "Added"}; !slices.Equal(log, want) {
		t.Errorf("bootstrapped %v, want %v", log, want)
	}

	log = nil
	failed := errors.New("no database")
	first.err = failed
	adder.adds = nil
	err := c.Bootstrap(context.Background())
	if !errors.Is(err, failed) || err.Error() != "plugin First: bootstrap: no database" {
		t.Errorf("error = %v", err)
	}
	if want := []string{"First"}; !slices.Equal(log, want) {
		t.Errorf("bootstrapped %v after an error, want %v", log, want)
	}
}

type servicesPlugin struct {
	*BasePlugin
	id  string
	val string
}

func (p *servicesPlugin) Services(_ context.Context, c *Container) error {
	c.AddShared(p.id, p.val)
	return nil
}

// Ports: Core/BasePluginTest::testServices
//
// A plugin's default Services hook is a no-op so bare plugins do not fail
// startup, while a plugin that implements Services registers its bindings
// in the application's container when the services hook is enabled.
func TestPluginServices(t *testing.T) {
	ctx := context.Background()
	bare := NewBasePlugin(PluginOptions{Name: "Bare"})
	c := NewContainer(nil)
	if err := bare.Services(ctx, c); err != nil {
		t.Fatalf("BasePlugin.Services: %v", err)
	}

	plugins := NewPluginCollection(NewConfigure())
	mustAdd(t, plugins, bare)
	mustAdd(t, plugins, &servicesPlugin{BasePlugin: NewBasePlugin(PluginOptions{Name: "On"}), id: "greeter", val: "hello"})
	mustAdd(t, plugins, &servicesPlugin{
		BasePlugin: NewBasePlugin(PluginOptions{Name: "Off", Hooks: map[Hook]bool{HookServices: false}}),
		id:         "disabled",
		val:        "nope",
	})
	if err := plugins.Services(ctx, c); err != nil {
		t.Fatalf("PluginCollection.Services: %v", err)
	}
	got, err := c.Get(ctx, "greeter")
	if err != nil || got != "hello" {
		t.Errorf("Get(greeter) = %v, %v; want hello", got, err)
	}
	if c.Has("disabled") {
		t.Error("disabled services hook registered a service")
	}
}
