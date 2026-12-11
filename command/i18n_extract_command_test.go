package command_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
)

type extractFixture struct {
	root       string
	appDir     string
	templates  string
	pagesDir   string
	postsDir   string
	layoutDir  string
	enumDir    string
	coreDir    string
	pluginDir  string
	vendorPlug string
	plugins    *core.PluginCollection
	cfg        *core.Configure
}

func setupExtractFixture(t *testing.T) extractFixture {
	t.Helper()
	root := t.TempDir()
	appDir := filepath.Join(root, "app")
	templates := filepath.Join(root, "templates")
	pagesDir := filepath.Join(templates, "Pages")
	postsDir := filepath.Join(templates, "Posts")
	layoutDir := filepath.Join(templates, "Layout")
	enumDir := filepath.Join(appDir, "Model", "Enum")
	coreDir := filepath.Join(root, "corelib")
	pluginBase := filepath.Join(root, "Plugin")
	pluginDir := filepath.Join(pluginBase, "TestPlugin")
	vendorPlug := filepath.Join(pluginBase, "Company", "TestPluginThree")

	for _, d := range []string{
		appDir, pagesDir, postsDir, layoutDir, enumDir, coreDir,
		filepath.Join(pluginDir, "src"), filepath.Join(pluginDir, "templates"),
		filepath.Join(vendorPlug, "src"), filepath.Join(vendorPlug, "templates"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Pages/extract.go with singular, plural, multiline, quotes, contexts, domains, and marker error.
	writeFile(t, filepath.Join(pagesDir, "extract.go"), `package pages

import "github.com/gocake-dev/gocake/i18n"

func render(n int, dyn string) {
	_ = i18n.T("You have %d new message.")
	_ = i18n.Tn("You have %d new message.", "You have %d new messages.", n)
	_ = i18n.Tn("You deleted %d message.", "You deleted %d messages.", n)
	_ = i18n.T("Hot features!" +
		"\n - No Configuration: Set-up the database and let the magic begin" +
		"\n - Extremely Simple: Just look at the name...It's Cake" +
		"\n - Active, Friendly Community: Join us #cakephp on IRC. We'd love to help you get started")
	_ = i18n.T("double \"quoted\"")
	_ = i18n.T("single 'quoted'")
	_ = i18n.Tx("mail", "letter")
	_ = i18n.Tx("alphabet", "letter")
	_ = i18n.Tdn("domain", "You have %d new message (domain).", "You have %d new messages (domain).", n)
	_ = i18n.Tdn("domain", "You deleted %d message (domain).", "You deleted %d messages (domain).", n)
	_ = i18n.T(dyn) // intentional marker error
}
`)

	// Posts/add.go
	writeFile(t, filepath.Join(postsDir, "add.go"), `package posts

import "github.com/gocake-dev/gocake/i18n"

func add() { _ = i18n.T("Add User") }
`)

	// Layout/default.go
	writeFile(t, filepath.Join(layoutDir, "default.go"), `package layout

import "github.com/gocake-dev/gocake/i18n"

func layout() { _ = i18n.T("Layout Title") }
`)

	// App/main.go (and a plugin inside App to verify --exclude-plugins)
	writeFile(t, filepath.Join(appDir, "main.go"), `package app

import "github.com/gocake-dev/gocake/i18n"

func main() { _ = i18n.T("App message") }
`)
	inAppPlugin := filepath.Join(appDir, "Plugin", "TestPlugin")
	_ = os.MkdirAll(inAppPlugin, 0o755)
	writeFile(t, filepath.Join(inAppPlugin, "plugin.go"), `package plugin

import "github.com/gocake-dev/gocake/i18n"

func pluginMsg() { _ = i18n.T("Inside app plugin") }
`)

	// Enum with labels
	writeFile(t, filepath.Join(enumDir, "status.go"), `package enum

import "github.com/gocake-dev/gocake/database"

type Status string

func (Status) EnumCases() []database.EnumCase[Status] {
	return []database.EnumCase[Status]{
		{Name: "Published", Value: "p", Label: "Published"},
		{Name: "Unpublished", Value: "u", Label: "Unpublished"},
		{Name: "Archived", Value: "a", Label: "Archived"}, // i18n:context=article_status
	}
}
`)

	// Core library file (and a _test.go that must be excluded)
	writeFile(t, filepath.Join(coreDir, "messages.go"), `package corelib

import "github.com/gocake-dev/gocake/i18n"

func coreMsg() { _ = i18n.Td("cake", "Core message") }
`)
	writeFile(t, filepath.Join(coreDir, "messages_test.go"), `package corelib

import "github.com/gocake-dev/gocake/i18n"

func testMsg() { _ = i18n.Td("cake", "Test only message") }
`)

	// TestPlugin
	writeFile(t, filepath.Join(pluginDir, "src", "translate.go"), `package testplugin

import "github.com/gocake-dev/gocake/i18n"

func translate() { _ = i18n.T("This is a translatable string") }
`)

	// Company/TestPluginThree
	writeFile(t, filepath.Join(vendorPlug, "src", "default.go"), `package testpluginthree

import "github.com/gocake-dev/gocake/i18n"

func vendor() { _ = i18n.Td("company/test_plugin_three", "A vendor message") }
`)

	plugins := core.NewPluginCollection(nil)
	_ = plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: "TestPlugin", Path: pluginDir}))
	_ = plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: "Company/TestPluginThree", Path: vendorPlug}))

	cfg := core.NewConfigure()
	_ = cfg.Write("App.paths.plugins", []string{filepath.Join(appDir, "Plugin")})

	return extractFixture{
		root:       root,
		appDir:     appDir,
		templates:  templates,
		pagesDir:   pagesDir,
		postsDir:   postsDir,
		layoutDir:  layoutDir,
		enumDir:    enumDir,
		coreDir:    coreDir,
		pluginDir:  pluginDir,
		vendorPlug: vendorPlug,
		plugins:    plugins,
		cfg:        cfg,
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFileStr(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	return string(b)
}

func (f extractFixture) app() i18nTestApp {
	return newI18nTestApp(command.I18nOptions{
		Config:   f.cfg,
		Plugins:  f.plugins,
		Root:     f.root,
		AppPath:  f.appDir,
		CorePath: f.coreDir,
	})
}

// Ports: Command/I18nExtractCommandTest::testExecute, Command/I18nExtractCommandTest::testExecuteNoPathOption, Command/I18nExtractCommandTest::testExecuteMerge, Command/I18nExtractCommandTest::testExtractWithExclude, Command/I18nExtractCommandTest::testExtractWithoutLocations, Command/I18nExtractCommandTest::testExtractMultiplePaths
func TestI18nExtractCoreScenarios(t *testing.T) {
	f := setupExtractFixture(t)

	// testExecute
	outDir := t.TempDir()
	code, _, _ := runI18n(t, f.app(), nil, "i18n", "extract",
		"--merge=no", "--extract-core=no", "--paths="+f.pagesDir, "--output="+outDir)
	if code != console.CodeSuccess {
		t.Fatalf("extract = %d", code)
	}
	assertFileExists(t, filepath.Join(outDir, "default.pot"))
	assertNotExists(t, filepath.Join(outDir, "cake.pot"))
	defPot := readFileStr(t, filepath.Join(outDir, "default.pot"))

	for _, pat := range []string{
		`#: \./templates/Pages/extract\.go:\d+\n#: \./templates/Pages/extract\.go:\d+\nmsgid "You have %d new message\."\nmsgid_plural "You have %d new messages\."`,
		`#: \./templates/Pages/extract\.go:\d+\nmsgid "You deleted %d message\."\nmsgid_plural "You deleted %d messages\."`,
		`#: \./templates/Pages/extract\.go:\d+\nmsgctxt "mail"\nmsgid "letter"`,
		`#: \./templates/Pages/extract\.go:\d+\nmsgctxt "alphabet"\nmsgid "letter"`,
	} {
		if !regexp.MustCompile(pat).MatchString(defPot) {
			t.Errorf("default.pot did not match %s:\n%s", pat, defPot)
		}
	}
	if strings.Contains(defPot, "msgid \"You have %d new message.\"\nmsgstr \"\"") {
		t.Errorf("duplicate singular msgid for plural message:\n%s", defPot)
	}
	if !strings.Contains(defPot, `msgid "double \"quoted\""`) || !strings.Contains(defPot, `msgid "single 'quoted'"`) {
		t.Errorf("quoted strings missing:\n%s", defPot)
	}
	if !strings.Contains(defPot, `Hot features!\n - No Configuration: Set-up the database`) {
		t.Errorf("multiline string missing:\n%s", defPot)
	}

	domPot := readFileStr(t, filepath.Join(outDir, "domain.pot"))
	if strings.Contains(domPot, `msgid "You have %d new message."`) {
		t.Errorf("domain.pot should not contain default messages:\n%s", domPot)
	}
	if !strings.Contains(domPot, `msgid "You have %d new message (domain)."`) ||
		!strings.Contains(domPot, `msgid "You deleted %d message (domain)."`) {
		t.Errorf("domain.pot missing domain messages:\n%s", domPot)
	}

	// testExecuteNoPathOption
	outDir2 := t.TempDir()
	code, _, _ = runI18n(t, f.app(), []string{f.templates, "D"}, "i18n", "extract",
		"--merge=no", "--extract-core=no", "--output="+outDir2)
	if code != console.CodeSuccess {
		t.Fatalf("extract interactive paths = %d", code)
	}
	assertFileExists(t, filepath.Join(outDir2, "default.pot"))

	// testExecuteMerge
	outDir3 := t.TempDir()
	code, _, _ = runI18n(t, f.app(), nil, "i18n", "extract",
		"--merge=yes", "--extract-core=no", "--paths="+f.pagesDir, "--output="+outDir3)
	if code != console.CodeSuccess {
		t.Fatalf("extract merge = %d", code)
	}
	assertFileExists(t, filepath.Join(outDir3, "default.pot"))
	assertNotExists(t, filepath.Join(outDir3, "cake.pot"))
	assertNotExists(t, filepath.Join(outDir3, "domain.pot"))

	// testExtractWithExclude
	outDir4 := t.TempDir()
	code, _, _ = runI18n(t, f.app(), nil, "i18n", "extract",
		"--extract-core=no", "--exclude=Pages,Layout", "--paths="+f.templates, "--output="+outDir4)
	if code != console.CodeSuccess {
		t.Fatalf("extract exclude = %d", code)
	}
	exclPot := readFileStr(t, filepath.Join(outDir4, "default.pot"))
	if strings.Contains(exclPot, "extract.go:") || strings.Contains(exclPot, "default.go:") {
		t.Errorf("excluded files present:\n%s", exclPot)
	}

	// testExtractWithoutLocations
	outDir5 := t.TempDir()
	code, _, _ = runI18n(t, f.app(), nil, "i18n", "extract",
		"--extract-core=no", "--no-location=true", "--exclude=Pages,Layout", "--paths="+f.templates, "--output="+outDir5)
	if code != console.CodeSuccess {
		t.Fatalf("extract no-location = %d", code)
	}
	noLocPot := readFileStr(t, filepath.Join(outDir5, "default.pot"))
	if strings.Contains(noLocPot, "\n#: ") {
		t.Errorf("no-location still contains location comments:\n%s", noLocPot)
	}

	// testExtractMultiplePaths
	outDir6 := t.TempDir()
	code, _, _ = runI18n(t, f.app(), nil, "i18n", "extract",
		"--extract-core=no", "--exclude=Pages,Layout", "--paths="+f.pagesDir+","+f.postsDir, "--output="+outDir6)
	if code != console.CodeSuccess {
		t.Fatalf("extract multiple paths = %d", code)
	}
	multiPot := readFileStr(t, filepath.Join(outDir6, "default.pot"))
	if !strings.Contains(multiPot, `msgid "Add User"`) {
		t.Errorf("multiple paths missing Add User:\n%s", multiPot)
	}
}

// Ports: Command/I18nExtractCommandTest::testExtractExcludePlugins, Command/I18nExtractCommandTest::testExtractPlugin, Command/I18nExtractCommandTest::testExtractVendorPrefixedPlugin, Command/I18nExtractCommandTest::testExtractOverwrite, Command/I18nExtractCommandTest::testExtractCore
func TestI18nExtractPluginsOverwriteAndCore(t *testing.T) {
	f := setupExtractFixture(t)

	// testExtractExcludePlugins
	outDir := t.TempDir()
	code, _, _ := runI18n(t, f.app(), nil, "i18n", "extract",
		"--extract-core=no", "--exclude-plugins=true", "--paths="+f.appDir, "--output="+outDir)
	if code != console.CodeSuccess {
		t.Fatalf("extract exclude-plugins = %d", code)
	}
	pot := readFileStr(t, filepath.Join(outDir, "default.pot"))
	if strings.Contains(pot, "TestPlugin") {
		t.Errorf("plugin file not excluded:\n%s", pot)
	}

	// testExtractPlugin
	outDir2 := t.TempDir()
	code, _, _ = runI18n(t, f.app(), nil, "i18n", "extract",
		"--extract-core=no", "--plugin=TestPlugin", "--output="+outDir2)
	if code != console.CodeSuccess {
		t.Fatalf("extract plugin = %d", code)
	}
	plugPot := readFileStr(t, filepath.Join(outDir2, "default.pot"))
	if strings.Contains(plugPot, "Pages") || !strings.Contains(plugPot, "translate.go:") || !strings.Contains(plugPot, "This is a translatable string") {
		t.Errorf("unexpected plugin pot:\n%s", plugPot)
	}

	// testExtractVendorPrefixedPlugin
	outDir3 := t.TempDir()
	code, _, _ = runI18n(t, f.app(), nil, "i18n", "extract",
		"--extract-core=no", "--plugin=Company/TestPluginThree", "--output="+outDir3)
	if code != console.CodeSuccess {
		t.Fatalf("extract vendor plugin = %d", code)
	}
	vendorPot := readFileStr(t, filepath.Join(outDir3, "company_test_plugin_three.pot"))
	if strings.Contains(vendorPot, "Pages") || !strings.Contains(vendorPot, "default.go:") || !strings.Contains(vendorPot, "A vendor message") {
		t.Errorf("unexpected vendor plugin pot:\n%s", vendorPot)
	}

	// testExtractOverwrite
	outDir4 := t.TempDir()
	existing := filepath.Join(outDir4, "default.pot")
	writeFile(t, existing, "will be overwritten")
	code, _, _ = runI18n(t, f.app(), nil, "i18n", "extract",
		"--extract-core=no", "--overwrite", "--paths="+f.appDir, "--output="+outDir4)
	if code != console.CodeSuccess {
		t.Fatalf("extract overwrite = %d", code)
	}
	if readFileStr(t, existing) == "will be overwritten" {
		t.Fatal("default.pot was not overwritten")
	}

	// testExtractCore
	outDir5 := t.TempDir()
	code, _, errOut := runI18n(t, f.app(), nil, "i18n", "extract",
		"--extract-core=yes", "--paths="+f.appDir, "--output="+outDir5)
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("extract core = %d, stderr=%q", code, errOut)
	}
	cakePot := readFileStr(t, filepath.Join(outDir5, "cake.pot"))
	if !strings.Contains(cakePot, `msgid "Core message"`) {
		t.Errorf("cake.pot missing Core message:\n%s", cakePot)
	}
	if strings.Contains(cakePot, "Test only message") {
		t.Errorf("cake.pot should not include test files:\n%s", cakePot)
	}
}

// Ports: Command/I18nExtractCommandTest::testMarkerErrorSets, Command/I18nExtractCommandTest::testExtractLabelAttributes, Command/I18nExtractCommandTest::testExtractWithRelativePaths, Command/I18nExtractCommandTest::testExtractWithInvalidPaths, Command/I18nExtractCommandTest::testExtractWithAssociativePaths
func TestI18nExtractMarkerLabelsAndPaths(t *testing.T) {
	f := setupExtractFixture(t)

	// testMarkerErrorSets
	outDir := t.TempDir()
	code, _, errOut := runI18n(t, f.app(), nil, "i18n", "extract",
		"--marker-error", "--merge=no", "--extract-core=no", "--paths="+f.pagesDir, "--output="+outDir)
	if code != console.CodeSuccess || !strings.Contains(errOut, "Invalid marker content in") || !strings.Contains(errOut, "extract.go") {
		t.Fatalf("extract marker-error = %d, stderr=%q", code, errOut)
	}

	// testExtractLabelAttributes
	outDir2 := t.TempDir()
	code, _, _ = runI18n(t, f.app(), nil, "i18n", "extract",
		"--merge=no", "--extract-core=no", "--paths="+f.enumDir, "--output="+outDir2)
	if code != console.CodeSuccess {
		t.Fatalf("extract labels = %d", code)
	}
	labelPot := readFileStr(t, filepath.Join(outDir2, "default.pot"))
	for _, want := range []string{`msgid "Published"`, `msgid "Unpublished"`, "msgctxt \"article_status\"\nmsgid \"Archived\""} {
		if !strings.Contains(labelPot, want) {
			t.Errorf("label pot missing %q:\n%s", want, labelPot)
		}
	}

	// testExtractWithRelativePaths
	outDir3 := t.TempDir()
	code, _, _ = runI18n(t, f.app(), nil, "i18n", "extract",
		"--extract-core=no", "--paths="+f.templates, "--output="+outDir3)
	if code != console.CodeSuccess {
		t.Fatalf("extract relative paths = %d", code)
	}
	relPot := readFileStr(t, filepath.Join(outDir3, "default.pot"))
	if !strings.Contains(relPot, "#: ./templates/Pages/extract.go:") {
		t.Errorf("relative path missing:\n%s", relPot)
	}

	// testExtractWithInvalidPaths
	outDir4 := t.TempDir()
	code, _, _ = runI18n(t, f.app(), nil, "i18n", "extract",
		"--extract-core=no", "--paths="+f.templates+","+filepath.Join(f.root, "unknown"), "--output="+outDir4)
	if code != console.CodeSuccess {
		t.Fatalf("extract invalid paths = %d", code)
	}
	invPot := readFileStr(t, filepath.Join(outDir4, "default.pot"))
	if !strings.Contains(invPot, "#: ./templates/Pages/extract.go:") {
		t.Errorf("valid path not extracted alongside invalid path:\n%s", invPot)
	}

	// testExtractWithAssociativePaths
	outDir5 := t.TempDir()
	_ = f.cfg.Write("App.paths", map[string]any{
		"plugins":   map[string]string{"customKey": filepath.Join(f.root, "Plugin")},
		"templates": map[string]string{"customKey": f.templates},
		"locales":   map[string]string{"customKey": outDir5},
	})
	code, _, _ = runI18n(t, f.app(), []string{"", "", "D", outDir5}, "i18n", "extract",
		"--merge=no", "--extract-core=no")
	if code != console.CodeSuccess {
		t.Fatalf("extract associative paths = %d", code)
	}
	assocPot := readFileStr(t, filepath.Join(outDir5, "default.pot"))
	if !strings.Contains(assocPot, "#: ./templates/Pages/extract.go:") {
		t.Errorf("associative paths pot missing extract.go:\n%s", assocPot)
	}
}
