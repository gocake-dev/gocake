package core

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The plugin types of the tests, as CakePHP's test_app has them: TestPlugin
// and Company/TestPluginThree with a directory in testdata/plugins, Named
// without one. TestPluginTwo and TestTheme have a directory and no type.
type testPlugin struct{ *BasePlugin }

type testPluginThree struct{ *BasePlugin }

type namedPlugin struct{ *BasePlugin }

func init() {
	RegisterPlugin("TestPlugin", func(o PluginOptions) Plugin { return &testPlugin{NewBasePlugin(o)} })
	RegisterPlugin("Company/TestPluginThree", func(o PluginOptions) Plugin { return &testPluginThree{NewBasePlugin(o)} })
	RegisterPlugin("Named", func(o PluginOptions) Plugin { return &namedPlugin{NewBasePlugin(o)} })
}

func pluginsDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("testdata", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// newTestPlugin and newTestPluginThree are CakePHP's `new TestPlugin()`:
// the type knows its own name and directory.
func newTestPlugin(t *testing.T) *testPlugin {
	return &testPlugin{NewBasePlugin(PluginOptions{Name: "TestPlugin", Path: filepath.Join(pluginsDir(t), "TestPlugin")})}
}

func newTestPluginThree(t *testing.T) *testPluginThree {
	return &testPluginThree{NewBasePlugin(PluginOptions{Name: "Company/TestPluginThree", Path: filepath.Join(pluginsDir(t), "Company", "TestPluginThree")})}
}

// testPlugins returns a collection finding plugins in testdata/plugins.
func testPlugins(t *testing.T) *PluginCollection {
	t.Helper()
	c := NewConfigure()
	mustWrite(t, c, "App.paths.plugins", []any{pluginsDir(t)})
	return NewPluginCollection(c)
}

// useAppPlugins points AppPlugins at testdata/plugins and loads names into
// it, as CakePHP's loadPlugins; the cleanup is clearPlugins.
func useAppPlugins(t *testing.T, names ...string) {
	t.Helper()
	before := AppConfig().Read("App.paths.plugins")
	AppPlugins().Clear()
	mustWrite(t, AppConfig(), "App.paths.plugins", []any{pluginsDir(t)})
	t.Cleanup(func() {
		AppPlugins().Clear()
		if err := AppConfig().Write("App.paths.plugins", before); err != nil {
			t.Error(err)
		}
	})
	for _, name := range names {
		if _, err := AppPlugins().Get(name); err != nil {
			t.Fatalf("Get(%q): %v", name, err)
		}
	}
}

func mustAdd(t *testing.T, c *PluginCollection, p Plugin) {
	t.Helper()
	if err := c.Add(p); err != nil {
		t.Fatal(err)
	}
}

// Ports: Core/PluginCollectionTest::testConstructor, Core/PluginCollectionTest::testAdd, Core/PluginCollectionTest::testAddDuplicate, Core/PluginCollectionTest::testAddOperations, Core/PluginCollectionTest::testHas, Core/PluginCollectionTest::testGet
//
// The collection is keyed by name: a second plugin of a name is refused,
// so two copies of one plugin never register their hooks twice.
func TestPluginCollectionAdd(t *testing.T) {
	plugins := testPlugins(t)
	if plugins.Len() != 0 || plugins.Has("TestPlugin") {
		t.Fatalf("new collection: Len %d", plugins.Len())
	}
	plugin := newTestPlugin(t)
	mustAdd(t, plugins, plugin)
	if plugins.Len() != 1 || !plugins.Has("TestPlugin") || plugins.Has("Plugin") {
		t.Errorf("after Add: Len %d, Has(TestPlugin) %v", plugins.Len(), plugins.Has("TestPlugin"))
	}
	if got, err := plugins.Get("TestPlugin"); err != nil || got != Plugin(plugin) {
		t.Errorf("Get = %v, %v; want the plugin added", got, err)
	}
	err := plugins.Add(newTestPlugin(t))
	if !errors.Is(err, ErrPluginExists) || !strings.Contains(err.Error(), "plugin named `TestPlugin` is already loaded") {
		t.Errorf("Add twice = %v", err)
	}
	plugins.Remove("Nope")
	if !plugins.Has("TestPlugin") {
		t.Error("Remove(Nope) removed TestPlugin")
	}
	plugins.Remove("TestPlugin")
	if plugins.Len() != 0 || plugins.Has("TestPlugin") {
		t.Errorf("after Remove: Len %d", plugins.Len())
	}
}

// Ports: Core/PluginCollectionTest::testAddVendoredPlugin
//
// A vendored plugin is known by its full "Vendor/Name" only.
func TestPluginCollectionVendored(t *testing.T) {
	plugins := testPlugins(t)
	mustAdd(t, plugins, newTestPluginThree(t))
	if !plugins.Has("Company/TestPluginThree") {
		t.Error("Has(Company/TestPluginThree) = false")
	}
	for _, name := range []string{"TestPluginThree", "Company", "TestPlugin"} {
		if plugins.Has(name) {
			t.Errorf("Has(%q) = true", name)
		}
	}
}

// Ports: Core/PluginCollectionTest::testAddFromConfig
//
// config/plugins.php's switches: debug-only plugins stay out of
// production, optional ones may be missing, and hooks can be turned off.
func TestPluginCollectionAddFromConfig(t *testing.T) {
	plugins := testPlugins(t)
	mustWrite(t, plugins.config, "debug", false)
	err := plugins.AddFromConfig([]PluginLoad{
		{Name: "Company/TestPluginThree"},
		{Name: "TestPlugin", OnlyDebug: true},
		{Name: "Nope", Optional: true},
		{Name: "Named", Options: PluginOptions{Hooks: map[Hook]bool{HookRoutes: false}}},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if plugins.Len() != 2 || !plugins.Has("Company/TestPluginThree") || plugins.Has("TestPlugin") {
		t.Errorf("loaded %v", plugins.Loaded())
	}
	named, err := plugins.Get("Named")
	if err != nil || named.IsEnabled(HookRoutes) || !named.IsEnabled(HookConsole) {
		t.Errorf("Named: %v, routes enabled %v", err, named != nil && named.IsEnabled(HookRoutes))
	}

	// The other switches: onlyCli outside a console, and a missing
	// plugin that is not optional.
	plugins = testPlugins(t)
	if err := plugins.AddFromConfig([]PluginLoad{{Name: "TestPlugin", OnlyCLI: true}}, false); err != nil || plugins.Len() != 0 {
		t.Errorf("onlyCli outside the console: %v, %v", err, plugins.Loaded())
	}
	if err := plugins.AddFromConfig([]PluginLoad{{Name: "TestPlugin", OnlyCLI: true}}, true); err != nil || !plugins.Has("TestPlugin") {
		t.Errorf("onlyCli in the console: %v, %v", err, plugins.Loaded())
	}
	if err := plugins.AddFromConfig([]PluginLoad{{Name: "Nope"}}, true); !errors.Is(err, ErrMissingPlugin) {
		t.Errorf("missing plugin = %v", err)
	}
	if err := plugins.AddFromConfig([]PluginLoad{{Name: "Named", Options: PluginOptions{Hooks: map[Hook]bool{"bad": true}}}}, true); err == nil || plugins.Has("Named") {
		t.Errorf("invalid hook = %v", err)
	}
}

// Ports: Core/PluginCollectionTest::testGetAutoload, Core/PluginCollectionTest::testGetInvalid, Core/PluginTest::testLoadConcreteClass, Core/PluginTest::testLoadDynamicClass
//
// Get loads a plugin on first use: the registered type when there is
// one, a BasePlugin of its directory when there is only the directory.
func TestPluginCollectionGetLoads(t *testing.T) {
	plugins := testPlugins(t)
	p, err := plugins.Get("Named")
	if _, ok := p.(*namedPlugin); !ok || err != nil {
		t.Errorf("Get(Named) = %T, %v", p, err)
	}
	if !plugins.Has("Named") {
		t.Error("Get did not add the plugin")
	}
	p, err = plugins.Get("TestPlugin")
	if _, ok := p.(*testPlugin); !ok || err != nil {
		t.Errorf("Get(TestPlugin) = %T, %v", p, err)
	}
	p, err = plugins.Get("TestPluginTwo")
	if _, ok := p.(*BasePlugin); !ok || err != nil {
		t.Errorf("Get(TestPluginTwo) = %T, %v", p, err)
	}
	if _, err := plugins.Get("Invalid"); !errors.Is(err, ErrMissingPlugin) || !strings.Contains(err.Error(), "plugin `Invalid` could not be found") {
		t.Errorf("Get(Invalid) = %v", err)
	}
}

// Ports: Core/PluginCollectionTest::testCreate, Core/PluginCollectionTest::testCreateException
//
// Create makes a plugin without adding it; the options' name wins over
// the registered one, and an empty name is refused.
func TestPluginCollectionCreate(t *testing.T) {
	plugins := testPlugins(t)
	p, err := plugins.Create("Named", PluginOptions{})
	if _, ok := p.(*namedPlugin); !ok || err != nil {
		t.Errorf("Create(Named) = %T, %v", p, err)
	}
	p, err = plugins.Create("Named", PluginOptions{Name: "Granpa"})
	if _, ok := p.(*namedPlugin); !ok || err != nil || p.Name() != "Granpa" {
		t.Errorf("Create(Named, Granpa) = %T %v, %v", p, p, err)
	}
	p, err = plugins.Create("Company/TestPluginThree", PluginOptions{})
	if _, ok := p.(*testPluginThree); !ok || err != nil {
		t.Errorf("Create(Company/TestPluginThree) = %T, %v", p, err)
	}
	p, err = plugins.Create("TestTheme", PluginOptions{})
	if _, ok := p.(*BasePlugin); !ok || err != nil || p.Name() != "TestTheme" {
		t.Errorf("Create(TestTheme) = %T, %v", p, err)
	}
	if plugins.Len() != 0 {
		t.Errorf("Create added plugins: %v", plugins.Loaded())
	}
	if _, err := plugins.Create("", PluginOptions{}); !errors.Is(err, ErrPluginName) {
		t.Errorf("Create(\"\") = %v", err)
	}
}

// Ports: Core/PluginCollectionTest::testIterator, Core/PluginCollectionTest::testWith, Core/PluginCollectionTest::testWithInnerIteration, Core/PluginCollectionTest::testWithInvalidHook
//
// Hooks run in the order the plugins were added, skipping plugins that
// turned the hook off; a hook may iterate the collection itself.
func TestPluginCollectionIterate(t *testing.T) {
	one, three := newTestPlugin(t), newTestPluginThree(t)
	plugins := testPlugins(t)
	mustAdd(t, plugins, one)
	mustAdd(t, plugins, three)
	if got := slices.Collect(plugins.All()); !slices.Equal(got, []Plugin{one, three}) {
		t.Errorf("All = %v", got)
	}

	var out []Plugin
	for p := range plugins.With(HookRoutes) {
		for range plugins.All() {
			// Enumerating inside must not end the outer loop.
		}
		out = append(out, p)
	}
	if !slices.Equal(out, []Plugin{one, three}) {
		t.Errorf("With(routes), nested = %v", out)
	}

	one.Disable(HookRoutes)
	if got := slices.Collect(plugins.With(HookRoutes)); !slices.Equal(got, []Plugin{three}) {
		t.Errorf("With(routes) = %v, want only TestPluginThree", got)
	}

	defer func() {
		if recover() == nil {
			t.Error("With(bad) did not panic")
		}
	}()
	plugins.With("bad")
}

// Ports: Core/PluginCollectionTest::testFindPathNoConfigureData, Core/PluginCollectionTest::testFindPathConfigureData, Core/PluginCollectionTest::testFindPathMissingPlugin
//
// A plugin's directory is the "plugins" setting when the installer wrote
// one, else a directory of that name in App.paths.plugins.
func TestPluginCollectionFindPath(t *testing.T) {
	plugins := testPlugins(t)
	mustWrite(t, plugins.config, "plugins", map[string]any{})
	if got, err := plugins.FindPath("TestPlugin"); err != nil || got != filepath.Join(pluginsDir(t), "TestPlugin") {
		t.Errorf("FindPath(TestPlugin) = %q, %v", got, err)
	}
	if got, err := plugins.FindPath("Company/TestPluginThree"); err != nil || got != filepath.Join(pluginsDir(t), "Company", "TestPluginThree") {
		t.Errorf("FindPath(Company/TestPluginThree) = %q, %v", got, err)
	}
	if _, err := plugins.FindPath("InvalidPlugin"); !errors.Is(err, ErrMissingPlugin) {
		t.Errorf("FindPath(InvalidPlugin) = %v", err)
	}
	mustWrite(t, plugins.config, "plugins", map[string]any{"TestPlugin": "/some/path"})
	if got, err := plugins.FindPath("TestPlugin"); err != nil || got != "/some/path" {
		t.Errorf("FindPath with the setting = %q, %v", got, err)
	}
}

// Ports: Core/PluginTest::testPath, Core/PluginTest::testPathNotFound, Core/PluginTest::testClassPath, Core/PluginTest::testClassPathNotFound, Core/PluginTest::testTemplatePath
//
// Plugin::path and friends: where a plugin's files are, for plugins with
// and without a type of their own.
func TestPluginPaths(t *testing.T) {
	plugins := testPlugins(t)
	base := pluginsDir(t)
	for name, dir := range map[string]string{
		"TestPlugin":              filepath.Join(base, "TestPlugin"),
		"Company/TestPluginThree": filepath.Join(base, "Company", "TestPluginThree"),
		"TestPluginTwo":           filepath.Join(base, "TestPluginTwo"),
	} {
		p, err := plugins.Get(name)
		if err != nil {
			t.Fatalf("Get(%q): %v", name, err)
		}
		if p.Path() != dir || p.ClassPath() != filepath.Join(dir, "src") || p.TemplatePath() != filepath.Join(dir, "templates") || p.ConfigPath() != filepath.Join(dir, "config") {
			t.Errorf("%s: path %q class %q templates %q config %q", name, p.Path(), p.ClassPath(), p.TemplatePath(), p.ConfigPath())
		}
	}
	if _, err := plugins.Get("NonExistentPlugin"); !errors.Is(err, ErrMissingPlugin) {
		t.Errorf("Get(NonExistentPlugin) = %v", err)
	}
	if got := plugins.Loaded(); !slices.Equal(got, []string{"Company/TestPluginThree", "TestPlugin", "TestPluginTwo"}) {
		t.Errorf("Loaded = %v", got)
	}

	// Paths given as options win; a plugin without a directory has none.
	p := NewBasePlugin(PluginOptions{Name: "Own", Path: "/a", ClassPath: "/b", ConfigPath: "/c", TemplatePath: "/d"})
	if p.Path() != "/a" || p.ClassPath() != "/b" || p.ConfigPath() != "/c" || p.TemplatePath() != "/d" {
		t.Errorf("own paths: %q %q %q %q", p.Path(), p.ClassPath(), p.ConfigPath(), p.TemplatePath())
	}
	named, err := plugins.Get("Named")
	if err != nil || named.Path() != "" || named.ConfigPath() != "" {
		t.Errorf("Named without a directory: %q, %q, %v", named.Path(), named.ConfigPath(), err)
	}
}

// Ports: Core/AppTest::testPathWithPlugins, Core/AppTest::testPathWithPluginsException, Core/AppTest::testClassPathWithPlugins
//
// App::path and App::classPath ask a plugin for its directories; a
// plugin has templates and locales and nothing else App::path knows.
func TestPluginCollectionAppPaths(t *testing.T) {
	plugins := testPlugins(t)
	base := pluginsDir(t)
	for name, dir := range map[string]string{"TestPlugin": filepath.Join(base, "TestPlugin"), "Company/TestPluginThree": filepath.Join(base, "Company", "TestPluginThree")} {
		if got, err := plugins.AppPath("locales", name); err != nil || !slices.Equal(got, []string{filepath.Join(dir, "resources", "locales")}) {
			t.Errorf("AppPath(locales, %s) = %v, %v", name, got, err)
		}
		if got, err := plugins.AppPath("templates", name); err != nil || !slices.Equal(got, []string{filepath.Join(dir, "templates")}) {
			t.Errorf("AppPath(templates, %s) = %v, %v", name, got, err)
		}
		if got, err := plugins.AppClassPath("Controller", name); err != nil || !slices.Equal(got, []string{filepath.Join(dir, "src", "Controller")}) {
			t.Errorf("AppClassPath(Controller, %s) = %v, %v", name, got, err)
		}
	}
	if _, err := plugins.AppPath("invalid", "TestPlugin"); !errors.Is(err, ErrPathType) {
		t.Errorf("AppPath(invalid) = %v", err)
	}

	// Without a plugin: the App settings.
	mustWrite(t, plugins.config, "App.paths.templates", []any{"/app/templates"})
	if got, _ := plugins.AppPath("templates", ""); !slices.Equal(got, []string{"/app/templates"}) {
		t.Errorf("AppPath(templates) = %v", got)
	}
	if got, _ := plugins.AppClassPath("Controller", ""); !slices.Equal(got, []string{filepath.Join("src", "Controller")}) {
		t.Errorf("AppClassPath(Controller) = %v", got)
	}
}

// Ports: Core/BasePluginTest::testGetName, Core/BasePluginTest::testGetNameOption
//
// A plugin type knows its name; the name option renames it, which is how
// one plugin is loaded under another name.
func TestBasePluginName(t *testing.T) {
	if got := newTestPlugin(t).Name(); got != "TestPlugin" {
		t.Errorf("TestPlugin.Name = %q", got)
	}
	if got := newTestPluginThree(t).Name(); got != "Company/TestPluginThree" {
		t.Errorf("TestPluginThree.Name = %q", got)
	}
	p, err := testPlugins(t).Create("TestPlugin", PluginOptions{Name: "Elephants"})
	if err != nil || p.Name() != "Elephants" {
		t.Errorf("Create(TestPlugin, Elephants) = %v, %v", p, err)
	}
	defer func() {
		if recover() == nil {
			t.Error("NewBasePlugin without a name did not panic")
		}
	}()
	NewBasePlugin(PluginOptions{})
}

// Ports: Core/BasePluginTest::testConstructorArguments, Core/BasePluginTest::testGetPathOptionValue, Core/BasePluginTest::testGetPathSubclass
//
// Options switch hooks off and override paths; the other paths are the
// conventional directories under the plugin's path.
func TestBasePluginOptions(t *testing.T) {
	p := NewBasePlugin(PluginOptions{Name: "P", TemplatePath: "/plates", Hooks: map[Hook]bool{
		HookRoutes: false, HookBootstrap: false, HookConsole: false, HookMiddleware: false, HookServices: true,
	}})
	for _, hook := range Hooks() {
		want := hook == HookServices || hook == HookEvents || hook == HookJobs || hook == HookRealtime ||
			hook == HookMigrations || hook == HookTemplates || hook == HookPermissions
		if got := p.IsEnabled(hook); got != want {
			t.Errorf("IsEnabled(%s) = %v", hook, got)
		}
	}
	if p.TemplatePath() != "/plates" {
		t.Errorf("TemplatePath = %q", p.TemplatePath())
	}
	p.Enable(HookBootstrap)
	p.Disable(HookServices)
	if !p.IsEnabled(HookBootstrap) || p.IsEnabled(HookServices) {
		t.Error("Enable/Disable had no effect")
	}

	p = NewBasePlugin(PluginOptions{Name: "P", Path: "/some/path"})
	if p.Path() != "/some/path" || p.ConfigPath() != filepath.Join("/some/path", "config") ||
		p.ClassPath() != filepath.Join("/some/path", "src") || p.TemplatePath() != filepath.Join("/some/path", "templates") {
		t.Errorf("paths of /some/path: %q %q %q %q", p.Path(), p.ConfigPath(), p.ClassPath(), p.TemplatePath())
	}
	dir := filepath.Join(pluginsDir(t), "TestPlugin")
	if tp := newTestPlugin(t); tp.Path() != dir || tp.ConfigPath() != filepath.Join(dir, "config") {
		t.Errorf("TestPlugin paths: %q %q", tp.Path(), tp.ConfigPath())
	}

	// An unknown hook is a mistake in the code: it panics.
	for _, f := range []func(){
		func() { p.IsEnabled("bad") },
		func() { p.Enable("bad") },
		func() { p.Disable("bad") },
		func() { NewBasePlugin(PluginOptions{Name: "P", Hooks: map[Hook]bool{"bad": true}}) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			f()
		}()
	}
}

// Ports: Core/Configure/Engine/JsonConfigTest::testReadPluginValue, Core/Configure/Engine/IniConfigTest::testReadPluginValue, Core/Configure/Engine/PhpConfigTest::testReadPluginValue, Core/ConfigureTest::testLoadPlugin
//
// "Plugin.key" reads a plugin's own configuration files, so a plugin
// ships its defaults next to its code.
func TestConfigReadPluginValue(t *testing.T) {
	useAppPlugins(t, "TestPlugin")
	ctx := context.Background()

	got, err := NewJSONConfig(t.TempDir()).Read(ctx, "TestPlugin.load")
	if err != nil || got["plugin_load"] != "TestPlugin/config/load.json" {
		t.Errorf("JSON Read = %v, %v", got, err)
	}

	got, err = NewIniConfig(t.TempDir(), "").Read(ctx, "TestPlugin.nested")
	if err != nil {
		t.Fatal(err)
	}
	db, _ := got["database"].(map[string]any)["db"].(map[string]any)
	if db["username"] != "bar" || db["password"] != "foo" {
		t.Errorf("INI Read = %v", got)
	}

	goEngine := NewGoConfig(t.TempDir(), "config")
	goEngine.Add("TestPlugin.load", func() map[string]any { return map[string]any{"plugin_load": "go"} })
	goEngine.Add("Missing.load", func() map[string]any { return map[string]any{} })
	if got, err := goEngine.Read(ctx, "TestPlugin.load"); err != nil || got["plugin_load"] != "go" {
		t.Errorf("Go Read = %v, %v", got, err)
	}
	if _, err := goEngine.Read(ctx, "Missing.load"); !errors.Is(err, ErrMissingPlugin) {
		t.Errorf("Go Read of a missing plugin = %v", err)
	}

	c := NewConfigure()
	c.SetEngine("test", NewJSONConfig(t.TempDir()))
	if err := c.Load(ctx, "TestPlugin.load", "test", true); err != nil {
		t.Fatal(err)
	}
	if err := c.Load(ctx, "TestPlugin.more.load", "test", true); err != nil {
		t.Fatal(err)
	}
	expectRead(t, c, "plugin_load", "TestPlugin/config/load.json")
	expectRead(t, c, "plugin_more_load", "TestPlugin/config/more.load.json")

	// A plugin found on disk is loaded by its first key.
	if _, err := NewJSONConfig(t.TempDir()).Read(ctx, "TestPluginTwo.load"); err != nil || !AppPlugins().Has("TestPluginTwo") {
		t.Errorf("Read(TestPluginTwo.load) = %v", err)
	}
	if _, err := NewJSONConfig(t.TempDir()).Read(ctx, "Nope.load"); !errors.Is(err, ErrMissingPlugin) {
		t.Errorf("Read(Nope.load) = %v", err)
	}
}
