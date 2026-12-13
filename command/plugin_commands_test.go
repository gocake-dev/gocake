package command_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/core"
)

type pluginCmdApp struct {
	cmds map[string]console.Command
}

func (a pluginCmdApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.AddMany(a.cmds)
}

func runPluginCmd(t *testing.T, cmds map[string]console.Command, replies []string, argv ...string) (int, string, string, error) {
	t.Helper()
	out := consoletest.NewStubOutput()
	errOut := consoletest.NewStubOutput()
	in := consoletest.NewStubInput(replies...)
	io := console.NewConsoleIo(out, errOut, in)
	code, err := console.NewCommandRunner(pluginCmdApp{cmds: cmds}, "cake").Run(context.Background(), append([]string{"cake"}, argv...), io)
	return code, out.Output(), errOut.Output(), err
}

// Ports: Command/PluginLoadedCommandTest::testLoaded
func TestPluginLoadedCommand(t *testing.T) {
	plugins := core.NewPluginCollection(nil)
	_ = plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: "TestPlugin"}))
	_ = plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: "Company/TestPluginThree"}))

	code, out, errOut, err := runPluginCmd(t, map[string]console.Command{
		"plugin loaded": command.NewPluginLoadedCommand(plugins),
	}, nil, "plugin", "loaded")
	if err != nil || code != console.CodeSuccess || errOut != "" {
		t.Fatalf("plugin loaded = %d, err=%v, stderr=%q", code, err, errOut)
	}
	want := []string{"Company/TestPluginThree", "TestPlugin"}
	if !slices.Equal(plugins.Loaded(), want) {
		t.Fatalf("Loaded = %v, want %v", plugins.Loaded(), want)
	}
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("output missing %q:\n%s", w, out)
		}
	}
}

func writeInstallerJSON(t *testing.T, dir string, plugins map[string]string) string {
	t.Helper()
	path := filepath.Join(dir, "gocake-plugins.json")
	b, err := json.Marshal(map[string]any{"plugins": plugins})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Ports: Command/PluginListCommandTest::testHelp, Command/PluginListCommandTest::testList, Command/PluginListCommandTest::testListEmpty, Command/PluginListCommandTest::testListEnabled, Command/PluginListCommandTest::testListUnknown, Command/PluginListCommandTest::testListWithVersions
func TestPluginListCommand(t *testing.T) {
	dir := t.TempDir()

	// testHelp
	code, out, _, err := runPluginCmd(t, map[string]console.Command{
		"plugin list": command.NewPluginListCommand(core.NewPluginCollection(nil), core.PluginConfig{Config: core.NewConfigure()}),
	}, nil, "plugin", "list", "--help")
	if err != nil || code != console.CodeSuccess || !strings.Contains(out, "plugin list") {
		t.Fatalf("plugin list --help = %d, err=%v, out=%q", code, err, out)
	}

	// testList
	inst := writeInstallerJSON(t, dir, map[string]string{
		"TestPlugin":  "/config/path/",
		"OtherPlugin": "/config/path/",
	})
	code, out, _, err = runPluginCmd(t, map[string]console.Command{
		"plugin list": command.NewPluginListCommand(core.NewPluginCollection(nil), core.PluginConfig{
			Config:        core.NewConfigure(),
			InstallerFile: inst,
		}),
	}, nil, "plugin", "list")
	if err != nil || code != console.CodeSuccess || !strings.Contains(out, "TestPlugin") || !strings.Contains(out, "OtherPlugin") {
		t.Fatalf("plugin list = %d, err=%v, out=%q", code, err, out)
	}

	// testListEmpty
	emptyInst := writeInstallerJSON(t, t.TempDir(), map[string]string{})
	code, _, errOut, err := runPluginCmd(t, map[string]console.Command{
		"plugin list": command.NewPluginListCommand(core.NewPluginCollection(nil), core.PluginConfig{
			Config:        core.NewConfigure(),
			InstallerFile: emptyInst,
		}),
	}, nil, "plugin", "list")
	if err != nil || code != console.CodeError || !strings.Contains(errOut, "No plugins have been found.") {
		t.Fatalf("plugin list empty = %d, err=%v, stderr=%q", code, err, errOut)
	}

	// testListEnabled
	code, out, _, err = runPluginCmd(t, map[string]console.Command{
		"plugin list": command.NewPluginListCommand(core.NewPluginCollection(nil), core.PluginConfig{
			Config:        core.NewConfigure(),
			InstallerFile: inst,
			Load: []core.PluginLoad{
				{Name: "TestPlugin"},
				{Name: "OtherPlugin", OnlyDebug: true, OnlyCLI: true, Optional: true},
			},
		}),
	}, nil, "plugin", "list")
	if err != nil || code != console.CodeSuccess || !strings.Contains(out, "TestPlugin") || !strings.Contains(out, "OtherPlugin") {
		t.Fatalf("plugin list enabled = %d, err=%v, out=%q", code, err, out)
	}

	// testListUnknown
	_, _, _, err = runPluginCmd(t, map[string]console.Command{
		"plugin list": command.NewPluginListCommand(core.NewPluginCollection(nil), core.PluginConfig{
			Config:        core.NewConfigure(),
			InstallerFile: inst,
			Load:          []core.PluginLoad{{Name: "Unknown"}},
		}),
	}, nil, "plugin", "list")
	if !errors.Is(err, core.ErrMissingPlugin) || !strings.Contains(err.Error(), "plugin `Unknown` could not be found") {
		t.Fatalf("plugin list unknown err = %v, want ErrMissingPlugin", err)
	}

	// testListWithVersions
	verDir := t.TempDir()
	chronosDir := filepath.Join(verDir, "chronos")
	snifferDir := filepath.Join(verDir, "sniffer")
	_ = os.MkdirAll(chronosDir, 0o755)
	_ = os.MkdirAll(snifferDir, 0o755)
	_ = os.WriteFile(filepath.Join(chronosDir, "go.mod"), []byte("module example.com/chronos/v3\n"), 0o644)
	_ = os.WriteFile(filepath.Join(snifferDir, "go.mod"), []byte("module example.com/sniffer/v5\n"), 0o644)
	appMod := filepath.Join(verDir, "go.mod")
	_ = os.WriteFile(appMod, []byte("module example.com/app\n\nrequire (\n\texample.com/chronos/v3 v3.0.4\n\texample.com/sniffer/v5 v5.1.1\n)\n"), 0o644)

	verInst := writeInstallerJSON(t, verDir, map[string]string{
		"Chronos":     chronosDir,
		"CodeSniffer": snifferDir,
	})
	code, out, _, err = runPluginCmd(t, map[string]console.Command{
		"plugin list": command.NewPluginListCommand(core.NewPluginCollection(nil), core.PluginConfig{
			Config:        core.NewConfigure(),
			InstallerFile: verInst,
			Load: []core.PluginLoad{
				{Name: "Chronos"},
				{Name: "CodeSniffer"},
			},
		}),
	}, nil, "plugin", "list", "--mod-file", appMod)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("plugin list versions = %d, err=%v", code, err)
	}
	if !strings.Contains(out, "| Chronos     | X         |            |          |          | v3.0.4  |") ||
		!strings.Contains(out, "| CodeSniffer | X         |            |          |          | v5.1.1  |") {
		t.Fatalf("unexpected versions output:\n%s", out)
	}
}

func readPluginsJSON(t *testing.T, path string) map[string]map[string]bool {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	var m map[string]map[string]bool
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("Unmarshal(%s): %v", path, err)
	}
	return m
}

// Ports: Command/PluginLoadCommandTest::testHelp, Command/PluginLoadCommandTest::testLoad, Command/PluginLoadCommandTest::testLoadRecommendations, Command/PluginLoadCommandTest::testLoadUnknownPlugin, Command/PluginLoadCommandTest::testLoadOptionalPlugin
func TestPluginLoadCommand(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "plugins.json")
	if err := os.WriteFile(cfgFile, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	p1Dir := filepath.Join(dir, "TestPlugin")
	p2Dir := filepath.Join(dir, "TestPluginTwo")
	p3Dir := filepath.Join(dir, "Company", "TestPluginThree")
	p4Dir := filepath.Join(dir, "TestPluginFour")
	for _, d := range []string{p1Dir, p2Dir, p3Dir, p4Dir} {
		_ = os.MkdirAll(d, 0o755)
	}
	_ = os.WriteFile(filepath.Join(p4Dir, "composer.json"), []byte(`{"keywords":["dev","cli"]}`), 0o644)

	inst := writeInstallerJSON(t, dir, map[string]string{
		"TestPlugin":              p1Dir,
		"TestPluginTwo":           p2Dir,
		"Company/TestPluginThree": p3Dir,
		"TestPluginFour":          p4Dir,
	})
	cfg := core.NewConfigure()
	plugins := core.NewPluginCollection(cfg)
	plugins.SetInstallerFile(inst)

	cmds := map[string]console.Command{
		"plugin load": command.NewPluginLoadCommand(plugins, cfgFile),
	}

	// testHelp
	code, out, _, err := runPluginCmd(t, cmds, nil, "plugin", "load", "--help")
	if err != nil || code != console.CodeSuccess || !strings.Contains(out, "plugin load") {
		t.Fatalf("plugin load --help = %d, err=%v, out=%q", code, err, out)
	}

	// testLoad
	if code, _, errOut, err := runPluginCmd(t, cmds, nil, "plugin", "load", "TestPlugin"); err != nil || code != console.CodeSuccess {
		t.Fatalf("load TestPlugin = %d, err=%v, stderr=%q", code, err, errOut)
	}
	if code, _, errOut, err := runPluginCmd(t, cmds, nil, "plugin", "load", "TestPluginTwo",
		"--no-bootstrap", "--no-console", "--no-middleware", "--no-routes", "--no-services", "--no-events", "--no-jobs", "--no-realtime"); err != nil || code != console.CodeSuccess {
		t.Fatalf("load TestPluginTwo = %d, err=%v, stderr=%q", code, err, errOut)
	}
	if code, _, errOut, err := runPluginCmd(t, cmds, nil, "plugin", "load", "Company/TestPluginThree", "--only-debug", "--only-cli"); err != nil || code != console.CodeSuccess {
		t.Fatalf("load TestPluginThree = %d, err=%v, stderr=%q", code, err, errOut)
	}
	m := readPluginsJSON(t, cfgFile)
	if _, ok := m["TestPlugin"]; !ok {
		t.Fatal("missing TestPlugin")
	}
	if !m["Company/TestPluginThree"]["onlyDebug"] || !m["Company/TestPluginThree"]["onlyCli"] {
		t.Fatalf("TestPluginThree options = %v", m["Company/TestPluginThree"])
	}
	for _, hook := range []string{"bootstrap", "console", "middleware", "routes", "services", "events", "jobs", "realtime"} {
		if v, exists := m["TestPluginTwo"][hook]; !exists || v {
			t.Fatalf("TestPluginTwo[%s] = %v (exists=%v), want false", hook, v, exists)
		}
	}

	// testLoadRecommendations
	if code, _, errOut, err := runPluginCmd(t, cmds, []string{"y", "y", "y"}, "plugin", "load", "TestPluginFour"); err != nil || code != console.CodeSuccess {
		t.Fatalf("load TestPluginFour = %d, err=%v, stderr=%q", code, err, errOut)
	}
	m = readPluginsJSON(t, cfgFile)
	if !m["TestPluginFour"]["onlyDebug"] || !m["TestPluginFour"]["onlyCli"] || !m["TestPluginFour"]["optional"] {
		t.Fatalf("TestPluginFour options = %v", m["TestPluginFour"])
	}

	// testLoadUnknownPlugin
	code, _, errOut, err := runPluginCmd(t, cmds, nil, "plugin", "load", "NopeNotThere")
	if err != nil || code != console.CodeError || !strings.Contains(errOut, "Plugin `NopeNotThere` could not be found") {
		t.Fatalf("load NopeNotThere = %d, err=%v, stderr=%q", code, err, errOut)
	}
	m = readPluginsJSON(t, cfgFile)
	if _, ok := m["NopeNotThere"]; ok {
		t.Fatal("unknown plugin should not be written")
	}

	// testLoadOptionalPlugin
	if code, _, errOut, err := runPluginCmd(t, cmds, nil, "plugin", "load", "NopeNotThere", "--optional"); err != nil || code != console.CodeSuccess {
		t.Fatalf("load NopeNotThere --optional = %d, err=%v, stderr=%q", code, err, errOut)
	}
	m = readPluginsJSON(t, cfgFile)
	if !m["NopeNotThere"]["optional"] {
		t.Fatalf("NopeNotThere options = %v, want optional:true", m["NopeNotThere"])
	}
}

// Ports: Command/PluginUnloadCommandTest::testUnload, Command/PluginUnloadCommandTest::testUnloadNoConfigFile, Command/PluginUnloadCommandTest::testUnloadUnknownPlugin
func TestPluginUnloadCommand(t *testing.T) {
	for _, target := range []string{"TestPlugin", "TestPluginTwo"} {
		dir := t.TempDir()
		cfgFile := filepath.Join(dir, "plugins.json")
		_ = os.WriteFile(cfgFile, []byte(`{"TestPlugin":{"routes":false},"TestPluginTwo":{},"Company/TestPluginThree":{}}`), 0o644)

		cmds := map[string]console.Command{
			"plugin unload": command.NewPluginUnloadCommand(cfgFile),
		}
		code, _, errOut, err := runPluginCmd(t, cmds, nil, "plugin", "unload", target)
		if err != nil || code != console.CodeSuccess || errOut != "" {
			t.Fatalf("unload %s = %d, err=%v, stderr=%q", target, code, err, errOut)
		}
		m := readPluginsJSON(t, cfgFile)
		if _, ok := m[target]; ok {
			t.Fatalf("plugin %s was not removed", target)
		}
		if _, ok := m["Company/TestPluginThree"]; !ok {
			t.Fatal("Company/TestPluginThree should remain")
		}
	}

	// testUnloadUnknownPlugin
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "plugins.json")
	_ = os.WriteFile(cfgFile, []byte(`{"TestPlugin":{}}`), 0o644)
	cmds := map[string]console.Command{
		"plugin unload": command.NewPluginUnloadCommand(cfgFile),
	}
	code, _, errOut, err := runPluginCmd(t, cmds, nil, "plugin", "unload", "NopeNotThere")
	if err != nil || code != console.CodeError || !strings.Contains(errOut, "Plugin `NopeNotThere` could not be found") {
		t.Fatalf("unload unknown = %d, err=%v, stderr=%q", code, err, errOut)
	}

	// testUnloadNoConfigFile
	_ = os.Remove(cfgFile)
	code, _, errOut, err = runPluginCmd(t, cmds, nil, "plugin", "unload", "TestPlugin")
	if err != nil || code != console.CodeError || !strings.Contains(errOut, "not found or does not return an array") {
		t.Fatalf("unload missing config = %d, err=%v, stderr=%q", code, err, errOut)
	}
}
