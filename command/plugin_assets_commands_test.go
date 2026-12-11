package command_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/core"
)

type pluginAssetsApp struct {
	plugins *core.PluginCollection
	wwwRoot string
}

func (a pluginAssetsApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("plugin assets copy", command.NewPluginAssetsCopyCommand(a.plugins, a.wwwRoot)).
		Add("plugin assets symlink", command.NewPluginAssetsSymlinkCommand(a.plugins, a.wwwRoot)).
		Add("plugin assets remove", command.NewPluginAssetsRemoveCommand(a.plugins, a.wwwRoot))
}

func setupPluginAssetsFixtures(t *testing.T, names ...string) (*core.PluginCollection, string, map[string]string) {
	t.Helper()
	root := t.TempDir()
	wwwRoot := filepath.Join(root, "webroot")
	if err := os.MkdirAll(wwwRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	paths := map[string]string{}
	plugins := core.NewPluginCollection(nil)
	for _, name := range names {
		pDir := filepath.Join(root, "plugins", filepath.FromSlash(name))
		switch name {
		case "TestPlugin":
			if err := os.MkdirAll(filepath.Join(pDir, "webroot"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(pDir, "webroot", "root.js"), []byte("console.log('root');"), 0o644); err != nil {
				t.Fatal(err)
			}
		case "Company/TestPluginThree":
			if err := os.MkdirAll(filepath.Join(pDir, "webroot", "css"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(pDir, "webroot", "css", "company.css"), []byte("body{}"), 0o644); err != nil {
				t.Fatal(err)
			}
		case "TestPluginTwo":
			// No webroot directory!
			if err := os.MkdirAll(pDir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		paths[name] = pDir
		if err := plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: name, Path: pDir})); err != nil {
			t.Fatal(err)
		}
	}
	return plugins, wwwRoot, paths
}

func execPluginAssets(t *testing.T, plugins *core.PluginCollection, wwwRoot string, argv ...string) int {
	t.Helper()
	out := consoletest.NewStubOutput()
	errOut := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, consoletest.NewStubInput())
	code, err := console.NewCommandRunner(pluginAssetsApp{plugins: plugins, wwwRoot: wwwRoot}, "cake").
		Run(context.Background(), append([]string{"cake"}, argv...), io)
	if err != nil {
		t.Fatalf("Run(%v): %v", argv, err)
	}
	return code
}

func assertIsSymlink(t *testing.T, path string, want bool) {
	t.Helper()
	info, err := os.Lstat(path)
	got := err == nil && info.Mode()&os.ModeSymlink != 0
	if got != want {
		t.Fatalf("isSymlink(%q) = %v, want %v (err=%v)", path, got, want, err)
	}
}

func assertFileExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected file %q to exist: %v", path, err)
	}
}

func assertNotExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err == nil {
		t.Fatalf("expected %q not to exist", path)
	}
}

// Ports: Command/PluginAssetsCommandsTest::testSymlink, Command/PluginAssetsCommandsTest::testRelativeSymlink, Command/PluginAssetsCommandsTest::testSymlinkWhenVendorDirectoryExists, Command/PluginAssetsCommandsTest::testSymlinkWhenTargetAlreadyExits, Command/PluginAssetsCommandsTest::testSymlinkWhenSymlinkExistsButTargetMissing
func TestPluginAssetsSymlinkScenarios(t *testing.T) {
	// testSymlink
	plugins, wwwRoot, _ := setupPluginAssetsFixtures(t, "TestPlugin", "Company/TestPluginThree")
	if code := execPluginAssets(t, plugins, wwwRoot, "plugin", "assets", "symlink"); code != console.CodeSuccess {
		t.Fatalf("symlink = %d", code)
	}
	p1 := filepath.Join(wwwRoot, "test_plugin")
	assertIsSymlink(t, p1, true)
	assertFileExists(t, filepath.Join(p1, "root.js"))
	p2 := filepath.Join(wwwRoot, "company", "test_plugin_three")
	assertIsSymlink(t, p2, true)
	assertFileExists(t, filepath.Join(p2, "css", "company.css"))

	// testSymlinkWhenTargetAlreadyExits (re-run is idempotent)
	if code := execPluginAssets(t, plugins, wwwRoot, "plugin", "assets", "symlink"); code != console.CodeSuccess {
		t.Fatalf("symlink re-run = %d", code)
	}
	assertIsSymlink(t, p1, true)
	assertFileExists(t, filepath.Join(p1, "root.js"))

	// testSymlinkWhenSymlinkExistsButTargetMissing
	fakeTarget := filepath.Join(wwwRoot, "target_dir")
	_ = os.MkdirAll(fakeTarget, 0o755)
	_ = os.Remove(p1)
	if err := os.Symlink(fakeTarget, p1); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(fakeTarget)
	assertIsSymlink(t, p1, true)
	if code := execPluginAssets(t, plugins, wwwRoot, "plugin", "assets", "symlink"); code != console.CodeSuccess {
		t.Fatalf("symlink broken target = %d", code)
	}
	assertIsSymlink(t, p1, true)
	assertFileExists(t, filepath.Join(p1, "root.js"))

	// testRelativeSymlink
	pluginsRel, wwwRootRel, _ := setupPluginAssetsFixtures(t, "TestPlugin", "Company/TestPluginThree")
	if code := execPluginAssets(t, pluginsRel, wwwRootRel, "plugin", "assets", "symlink", "--relative"); code != console.CodeSuccess {
		t.Fatalf("symlink --relative = %d", code)
	}
	relPath := filepath.Join(wwwRootRel, "company", "test_plugin_three")
	assertIsSymlink(t, relPath, true)
	assertFileExists(t, filepath.Join(relPath, "css", "company.css"))
	target, err := os.Readlink(relPath)
	if err != nil || !strings.HasPrefix(target, "../") {
		t.Fatalf("readlink = %q (err=%v), want prefix '../'", target, err)
	}

	// testSymlinkWhenVendorDirectoryExists
	pluginsV, wwwRootV, _ := setupPluginAssetsFixtures(t, "Company/TestPluginThree")
	if err := os.MkdirAll(filepath.Join(wwwRootV, "company"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := execPluginAssets(t, pluginsV, wwwRootV, "plugin", "assets", "symlink"); code != console.CodeSuccess {
		t.Fatalf("symlink with existing vendor dir = %d", code)
	}
	vPath := filepath.Join(wwwRootV, "company", "test_plugin_three")
	assertIsSymlink(t, vPath, true)
	assertFileExists(t, filepath.Join(vPath, "css", "company.css"))
}

// Ports: Command/PluginAssetsCommandsTest::testSymlinkWhenTargetAlreadyExitsAsDir, Command/PluginAssetsCommandsTest::testForPluginWithoutWebroot, Command/PluginAssetsCommandsTest::testSymlinkingSpecifiedPlugin, Command/PluginAssetsCommandsTest::testRemoveSymlink, Command/PluginAssetsCommandsTest::testRemoveFolder
func TestPluginAssetsSpecialAndRemove(t *testing.T) {
	// testSymlinkWhenTargetAlreadyExitsAsDir
	plugins, wwwRoot, _ := setupPluginAssetsFixtures(t, "TestPlugin")
	p1 := filepath.Join(wwwRoot, "test_plugin")
	if err := os.MkdirAll(p1, 0o755); err != nil {
		t.Fatal(err)
	}
	if code := execPluginAssets(t, plugins, wwwRoot, "plugin", "assets", "symlink"); code != console.CodeSuccess {
		t.Fatalf("symlink over dir = %d", code)
	}
	assertIsSymlink(t, p1, true)
	assertFileExists(t, filepath.Join(p1, "root.js"))

	// testForPluginWithoutWebroot
	pluginsNoWeb, wwwRootNoWeb, _ := setupPluginAssetsFixtures(t, "TestPluginTwo")
	if code := execPluginAssets(t, pluginsNoWeb, wwwRootNoWeb, "plugin", "assets", "symlink"); code != console.CodeSuccess {
		t.Fatalf("symlink without webroot = %d", code)
	}
	assertNotExists(t, filepath.Join(wwwRootNoWeb, "test_plugin_two"))

	// testSymlinkingSpecifiedPlugin
	pluginsSpec, wwwRootSpec, _ := setupPluginAssetsFixtures(t, "TestPlugin", "Company/TestPluginThree")
	if code := execPluginAssets(t, pluginsSpec, wwwRootSpec, "plugin", "assets", "symlink", "TestPlugin"); code != console.CodeSuccess {
		t.Fatalf("symlink TestPlugin = %d", code)
	}
	assertFileExists(t, filepath.Join(wwwRootSpec, "test_plugin", "root.js"))
	assertNotExists(t, filepath.Join(wwwRootSpec, "company", "test_plugin_three"))

	// testRemoveSymlink
	pluginsRemSym, wwwRootRemSym, _ := setupPluginAssetsFixtures(t, "TestPlugin", "Company/TestPluginThree")
	execPluginAssets(t, pluginsRemSym, wwwRootRemSym, "plugin", "assets", "symlink")
	execPluginAssets(t, pluginsRemSym, wwwRootRemSym, "plugin", "assets", "remove")
	assertIsSymlink(t, filepath.Join(wwwRootRemSym, "test_plugin"), false)
	assertIsSymlink(t, filepath.Join(wwwRootRemSym, "company", "test_plugin_three"), false)
	assertFileExists(t, filepath.Join(wwwRootRemSym, "company"))

	// testRemoveFolder
	pluginsRemDir, wwwRootRemDir, _ := setupPluginAssetsFixtures(t, "TestPlugin", "Company/TestPluginThree")
	execPluginAssets(t, pluginsRemDir, wwwRootRemDir, "plugin", "assets", "copy")
	assertFileExists(t, filepath.Join(wwwRootRemDir, "test_plugin", "root.js"))
	execPluginAssets(t, pluginsRemDir, wwwRootRemDir, "plugin", "assets", "remove")
	assertNotExists(t, filepath.Join(wwwRootRemDir, "test_plugin"))
	assertNotExists(t, filepath.Join(wwwRootRemDir, "company", "test_plugin_three"))
	assertFileExists(t, filepath.Join(wwwRootRemDir, "company"))
}

// Ports: Command/PluginAssetsCommandsTest::testCopy, Command/PluginAssetsCommandsTest::testCopyWithExistingSymlink, Command/PluginAssetsCommandsTest::testCopyOverwrite, Command/PluginAssetsCommandsTest::testCopyOverwriteWithExistingSymlink, Command/PluginAssetsCommandsTest::testOverwrite
func TestPluginAssetsCopyAndOverwrite(t *testing.T) {
	// testCopy
	plugins, wwwRoot, paths := setupPluginAssetsFixtures(t, "TestPlugin", "Company/TestPluginThree")
	if code := execPluginAssets(t, plugins, wwwRoot, "plugin", "assets", "copy"); code != console.CodeSuccess {
		t.Fatalf("copy = %d", code)
	}
	assertIsSymlink(t, filepath.Join(wwwRoot, "test_plugin"), false)
	assertFileExists(t, filepath.Join(wwwRoot, "test_plugin", "root.js"))
	assertFileExists(t, filepath.Join(wwwRoot, "company", "test_plugin_three", "css", "company.css"))

	// testCopyOverwrite
	copiedFile := filepath.Join(wwwRoot, "test_plugin", "root.js")
	origData, err := os.ReadFile(filepath.Join(paths["TestPlugin"], "webroot", "root.js"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copiedFile, []byte("updated"), 0o644); err != nil {
		t.Fatal(err)
	}
	execPluginAssets(t, plugins, wwwRoot, "plugin", "assets", "copy")
	got, _ := os.ReadFile(copiedFile)
	if string(got) != "updated" {
		t.Fatalf("copy without --overwrite replaced file: %q", string(got))
	}
	execPluginAssets(t, plugins, wwwRoot, "plugin", "assets", "copy", "--overwrite")
	got, _ = os.ReadFile(copiedFile)
	if string(got) != string(origData) {
		t.Fatalf("copy --overwrite = %q, want %q", string(got), string(origData))
	}

	// testCopyWithExistingSymlink
	plugins2, wwwRoot2, _ := setupPluginAssetsFixtures(t, "TestPlugin")
	execPluginAssets(t, plugins2, wwwRoot2, "plugin", "assets", "symlink")
	assertIsSymlink(t, filepath.Join(wwwRoot2, "test_plugin"), true)
	execPluginAssets(t, plugins2, wwwRoot2, "plugin", "assets", "copy")
	assertIsSymlink(t, filepath.Join(wwwRoot2, "test_plugin"), false)
	assertFileExists(t, filepath.Join(wwwRoot2, "test_plugin", "root.js"))

	// testCopyOverwriteWithExistingSymlink
	plugins3, wwwRoot3, _ := setupPluginAssetsFixtures(t, "TestPlugin")
	execPluginAssets(t, plugins3, wwwRoot3, "plugin", "assets", "symlink")
	assertIsSymlink(t, filepath.Join(wwwRoot3, "test_plugin"), true)
	execPluginAssets(t, plugins3, wwwRoot3, "plugin", "assets", "copy", "--overwrite")
	assertIsSymlink(t, filepath.Join(wwwRoot3, "test_plugin"), false)
	assertFileExists(t, filepath.Join(wwwRoot3, "test_plugin", "root.js"))

	// testOverwrite (symlink --overwrite over dir, and copy --overwrite over dir)
	plugins4, wwwRoot4, _ := setupPluginAssetsFixtures(t, "TestPlugin", "Company/TestPluginThree")
	pDir := filepath.Join(wwwRoot4, "test_plugin")
	_ = os.MkdirAll(pDir, 0o755)
	execPluginAssets(t, plugins4, wwwRoot4, "plugin", "assets", "symlink", "TestPlugin", "--overwrite")
	assertIsSymlink(t, pDir, true)
	assertFileExists(t, filepath.Join(pDir, "root.js"))

	pVendorDir := filepath.Join(wwwRoot4, "company", "test_plugin_three")
	_ = os.MkdirAll(pVendorDir, 0o755)
	_ = os.WriteFile(filepath.Join(pVendorDir, "stale.txt"), []byte("old"), 0o644)
	execPluginAssets(t, plugins4, wwwRoot4, "plugin", "assets", "copy", "Company/TestPluginThree", "--overwrite")
	assertNotExists(t, filepath.Join(pVendorDir, "stale.txt"))
	assertFileExists(t, filepath.Join(pVendorDir, "css", "company.css"))
}
