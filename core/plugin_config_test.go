package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// writeInstallerFile writes the installer's plugin list {"plugins":
// plugins} to a temporary file and returns its path.
func writeInstallerFile(t *testing.T, plugins map[string]string) string {
	t.Helper()
	content, err := json.Marshal(map[string]any{"plugins": plugins})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), DefaultInstallerFile)
	if err := os.WriteFile(file, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func allHooks(on bool) map[Hook]bool {
	m := map[Hook]bool{}
	for _, h := range Hooks() {
		m[h] = on
	}
	return m
}

// loaded is a known plugin the application loads with default options.
func loaded(name, path string) InstalledPlugin {
	return InstalledPlugin{Name: name, Path: path, IsLoaded: true, Hooks: allHooks(true)}
}

func installedPlugins(t *testing.T, pc PluginConfig) []InstalledPlugin {
	t.Helper()
	got, err := pc.InstalledPlugins()
	if err != nil {
		t.Fatalf("InstalledPlugins: %v", err)
	}
	return got
}

func expectPlugins(t *testing.T, got, want []InstalledPlugin) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("plugins =\n%+v\nwant\n%+v", got, want)
	}
}

// Ports: Core/PluginCollectionTest::testFindPathLoadsConfigureData
//
// Plugins installed outside the application's plugin directories are
// found through the installer's list, read on first use.
func TestPluginCollectionFindPathInstallerFile(t *testing.T) {
	plugins := NewPluginCollection(NewConfigure())
	plugins.SetInstallerFile(writeInstallerFile(t, map[string]string{"TestPlugin": "/config/path/"}))
	if got, err := plugins.FindPath("TestPlugin"); err != nil || got != "/config/path/" {
		t.Errorf("FindPath = %q, %v", got, err)
	}
	// A setting already there wins over the file.
	c := NewConfigure()
	mustWrite(t, c, "plugins", map[string]any{"TestPlugin": "/some/path"})
	plugins = NewPluginCollection(c)
	plugins.SetInstallerFile(writeInstallerFile(t, map[string]string{"TestPlugin": "/config/path/"}))
	if got, err := plugins.FindPath("TestPlugin"); err != nil || got != "/some/path" {
		t.Errorf("FindPath with the setting = %q, %v", got, err)
	}
}

// A broken installer list is an error, not an empty one: plugins would
// otherwise silently go missing.
func TestLoadInstallerConfigErrors(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"invalid.json":   "invalid-json",
		"array.json":     "[1]",
		"noplugins.json": `{"other": 1}`,
	} {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := LoadInstallerConfig(NewConfigure(), file); !errors.Is(err, ErrConfigFile) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	c := NewConfigure()
	if err := LoadInstallerConfig(c, filepath.Join(dir, "missing.json")); err != nil {
		t.Fatal(err)
	}
	if got := c.Read("plugins"); !reflect.DeepEqual(got, map[string]any{}) {
		t.Errorf("plugins after a missing file = %#v", got)
	}
}

// Ports: Core/PluginConfigTest::testSimpleConfig, Core/PluginConfigTest::testOnlyOnePlugin, Core/PluginConfigTest::testGetInstalledPluginsSimple
//
// The plugin list command shows which installed plugins the application
// loads; a loaded one has every hook on unless its entry says otherwise.
func TestPluginConfigInstalledPlugins(t *testing.T) {
	file := writeInstallerFile(t, map[string]string{"TestPlugin": "/config/path/", "OtherPlugin": "/other/path/"})
	pc := PluginConfig{Config: NewConfigure(), InstallerFile: file, Load: []PluginLoad{{Name: "TestPlugin"}, {Name: "OtherPlugin"}}}
	expectPlugins(t, installedPlugins(t, pc), []InstalledPlugin{
		loaded("OtherPlugin", "/other/path/"),
		loaded("TestPlugin", "/config/path/"),
	})

	pc = PluginConfig{Config: NewConfigure(), InstallerFile: file, Load: []PluginLoad{{Name: "TestPlugin"}}}
	expectPlugins(t, installedPlugins(t, pc), []InstalledPlugin{
		{Name: "OtherPlugin", Path: "/other/path/"},
		loaded("TestPlugin", "/config/path/"),
	})
}

// Ports: Core/PluginConfigTest::testSpecificEnvironmentsAndHooks, Core/PluginConfigTest::testGetInstalledPluginsWithOptions
//
// Load options and switched-off hooks are reported as configured.
func TestPluginConfigOptionsAndHooks(t *testing.T) {
	file := writeInstallerFile(t, map[string]string{
		"OtherPlugin": "/config/path/", "AnotherPlugin": "/config/path/",
		"DebugPlugin": "/debug/path/", "CliPlugin": "/cli/path/", "OptionalPlugin": "/optional/path/",
	})
	pc := PluginConfig{Config: NewConfigure(), InstallerFile: file, Load: []PluginLoad{
		{Name: "OtherPlugin", OnlyDebug: true, Optional: true},
		{Name: "AnotherPlugin", Options: PluginOptions{Hooks: allHooks(false)}},
		{Name: "DebugPlugin", OnlyDebug: true},
		{Name: "CliPlugin", OnlyCLI: true},
		{Name: "OptionalPlugin", Optional: true, Options: PluginOptions{Hooks: map[Hook]bool{HookBootstrap: false}}},
	}}
	another := loaded("AnotherPlugin", "/config/path/")
	another.Hooks = allHooks(false)
	cli := loaded("CliPlugin", "/cli/path/")
	cli.OnlyCLI = true
	debug := loaded("DebugPlugin", "/debug/path/")
	debug.OnlyDebug = true
	optional := loaded("OptionalPlugin", "/optional/path/")
	optional.Optional = true
	optional.Hooks[HookBootstrap] = false
	other := loaded("OtherPlugin", "/config/path/")
	other.OnlyDebug, other.Optional = true, true
	expectPlugins(t, installedPlugins(t, pc), []InstalledPlugin{another, cli, debug, optional, other})
}

// Ports: Core/PluginConfigTest::testUnknownPlugin, Core/PluginConfigTest::testGetInstalledPluginsUnknownPlugin
//
// A plugin the application loads but nobody installed is reported, so
// that a typo in the load list shows up.
func TestPluginConfigUnknownPlugin(t *testing.T) {
	file := writeInstallerFile(t, map[string]string{"TestPlugin": "/config/path/", "OtherPlugin": "/config/path/"})
	pc := PluginConfig{Config: NewConfigure(), InstallerFile: file, Load: []PluginLoad{{Name: "UnknownPlugin"}}}
	expectPlugins(t, installedPlugins(t, pc), []InstalledPlugin{
		{Name: "OtherPlugin", Path: "/config/path/"},
		{Name: "TestPlugin", Path: "/config/path/"},
		{Name: "UnknownPlugin", IsUnknown: true},
	})

	file = writeInstallerFile(t, map[string]string{"TestPlugin": "/test/path/"})
	pc = PluginConfig{Config: NewConfigure(), InstallerFile: file, Load: []PluginLoad{{Name: "TestPlugin"}, {Name: "UnknownPlugin"}, {Name: "UnknownPlugin"}}}
	expectPlugins(t, installedPlugins(t, pc), []InstalledPlugin{
		loaded("TestPlugin", "/test/path/"),
		{Name: "UnknownPlugin", IsUnknown: true},
	})
}

// Ports: Core/PluginConfigTest::testNoPluginConfig, Core/PluginConfigTest::testGetInstalledPluginsNoPluginsConfig
//
// With nothing to load, every installed plugin is listed as not loaded.
func TestPluginConfigNothingLoaded(t *testing.T) {
	file := writeInstallerFile(t, map[string]string{"TestPlugin": "/test/path/", "OtherPlugin": "/config/path/"})
	pc := PluginConfig{Config: NewConfigure(), InstallerFile: file}
	expectPlugins(t, installedPlugins(t, pc), []InstalledPlugin{
		{Name: "OtherPlugin", Path: "/config/path/"},
		{Name: "TestPlugin", Path: "/test/path/"},
	})
	// Without an installer list there is nothing at all.
	pc = PluginConfig{Config: NewConfigure(), InstallerFile: filepath.Join(t.TempDir(), "none.json")}
	expectPlugins(t, installedPlugins(t, pc), []InstalledPlugin{})
}

// Ports: Core/PluginConfigTest::testGetVersions
//
// Versions come from the application's go.mod, direct requirements apart
// from indirect ones.
func TestModuleVersions(t *testing.T) {
	got, err := ModuleVersions(filepath.Join("testdata", "plugin_config", "app.mod"))
	if err != nil {
		t.Fatal(err)
	}
	want := Versions{
		Direct: map[string]string{
			"example.com/chronos/v3":     "v3.0.4",
			"example.com/simplecache/v3": "v3.0.0",
		},
		Indirect: map[string]string{
			"example.com/codesniffer/v5": "v5.1.1",
			"example.com/phpcs/v3":       "v3.8.1",
			"example.com/tokenizer":      "v1.2.2",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ModuleVersions = %+v", got)
	}
}

// Ports: Core/PluginConfigTest::testSimpleConfiWithVersions
//
// The plugin list shows each plugin's module and the version the
// application requires of it.
func TestPluginConfigAppConfigVersions(t *testing.T) {
	installed, err := filepath.Abs(filepath.Join("testdata", "plugin_config", "installed"))
	if err != nil {
		t.Fatal(err)
	}
	chronosDir, snifferDir := filepath.Join(installed, "chronos"), filepath.Join(installed, "codesniffer")
	file := writeInstallerFile(t, map[string]string{"Chronos": chronosDir, "CodeSniffer": snifferDir})
	pc := PluginConfig{Config: NewConfigure(), InstallerFile: file, Load: []PluginLoad{{Name: "Chronos"}, {Name: "CodeSniffer"}}}
	got, err := pc.WithVersions(filepath.Join("testdata", "plugin_config", "app.mod"))
	if err != nil {
		t.Fatal(err)
	}
	chronos := loaded("Chronos", chronosDir)
	chronos.Package, chronos.Version = "example.com/chronos/v3", "v3.0.4"
	sniffer := loaded("CodeSniffer", snifferDir)
	sniffer.Package, sniffer.Version, sniffer.Indirect = "example.com/codesniffer/v5", "v5.1.1", true
	expectPlugins(t, got, []InstalledPlugin{chronos, sniffer})
}

// Ports: Core/PluginConfigTest::testInvalidComposerLock, Core/PluginConfigTest::testInvalidComposerJson
//
// A missing or broken go.mod leaves the module fields empty instead of
// failing the whole list.
func TestPluginConfigAppConfigBrokenModFiles(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "unknown.mod")
	pc := PluginConfig{Config: NewConfigure(), InstallerFile: filepath.Join(dir, "none.json")}
	if got, err := pc.WithVersions(missing); err != nil || len(got) != 0 {
		t.Errorf("WithVersions(missing) = %+v, %v", got, err)
	}
	if _, err := ModuleVersions(missing); !errors.Is(err, ErrModFile) {
		t.Errorf("ModuleVersions(missing) = %v", err)
	}
	invalid := filepath.Join(dir, "invalid.mod")
	if err := os.WriteFile(invalid, []byte("invalid-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ModuleVersions(invalid); !errors.Is(err, ErrModFile) {
		t.Errorf("ModuleVersions(invalid) = %v", err)
	}

	plugin := filepath.Join(dir, "TestPlugin")
	if err := os.Mkdir(plugin, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugin, "go.mod"), []byte("invalid-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := writeInstallerFile(t, map[string]string{"TestPlugin": plugin})
	pc = PluginConfig{Config: NewConfigure(), InstallerFile: file, Load: []PluginLoad{{Name: "TestPlugin"}}}
	got, err := pc.WithVersions(filepath.Join("testdata", "plugin_config", "app.mod"))
	if err != nil {
		t.Fatal(err)
	}
	expectPlugins(t, got, []InstalledPlugin{loaded("TestPlugin", plugin)})
}
