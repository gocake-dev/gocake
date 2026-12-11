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

type i18nTestApp struct {
	extract *command.I18nExtractCommand
	initCmd *command.I18nInitCommand
	root    *command.I18nCommand
}

func newI18nTestApp(opts command.I18nOptions) i18nTestApp {
	ext := command.NewI18nExtractCommand(opts)
	ini := command.NewI18nInitCommand(opts)
	return i18nTestApp{
		extract: ext,
		initCmd: ini,
		root:    command.NewI18nCommand(ext, ini),
	}
}

func (a i18nTestApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("i18n", a.root).
		Add("i18n init", a.initCmd).
		Add("i18n extract", a.extract)
}

func runI18n(t *testing.T, app i18nTestApp, replies []string, argv ...string) (int, string, string) {
	t.Helper()
	out := consoletest.NewStubOutput()
	errOut := consoletest.NewStubOutput()
	in := consoletest.NewStubInput(replies...)
	io := console.NewConsoleIo(out, errOut, in)
	code, err := console.NewCommandRunner(app, "cake").Run(context.Background(), append([]string{"cake"}, argv...), io)
	if err != nil {
		t.Fatalf("Run(%v): %v", argv, err)
	}
	return code, out.Output(), errOut.Output()
}

// Ports: Command/I18nCommandTest::testInit, Command/I18nCommandTest::testInitWithAssociativePaths
func TestI18nInitCommand(t *testing.T) {
	// testInit
	localeDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(localeDir, "default.pot"), []byte("Testing POT file."), 0o644)
	_ = os.WriteFile(filepath.Join(localeDir, "cake.pot"), []byte("Testing POT file."), 0o644)

	app := newI18nTestApp(command.I18nOptions{Config: core.NewConfigure(), Root: localeDir})
	code, out, errOut := runI18n(t, app, []string{"de_DE", localeDir}, "i18n", "init", "--verbose")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("i18n init = %d, stderr=%q", code, errOut)
	}
	if !strings.Contains(out, "Generated 2 PO files") {
		t.Fatalf("output missing Generated 2 PO files:\n%s", out)
	}
	assertFileExists(t, filepath.Join(localeDir, "de_DE", "default.po"))
	assertFileExists(t, filepath.Join(localeDir, "de_DE", "cake.po"))

	// testInitWithAssociativePaths
	localeDir2 := t.TempDir()
	_ = os.WriteFile(filepath.Join(localeDir2, "default.pot"), []byte("Testing POT file."), 0o644)
	_ = os.WriteFile(filepath.Join(localeDir2, "cake.pot"), []byte("Testing POT file."), 0o644)
	cfg := core.NewConfigure()
	_ = cfg.Write("App.paths.locales", map[string]string{"customKey": localeDir2})

	app2 := newI18nTestApp(command.I18nOptions{Config: cfg, Root: localeDir2})
	code, out, errOut = runI18n(t, app2, []string{"de_DE", localeDir2}, "i18n", "init", "--verbose")
	if code != console.CodeSuccess || errOut != "" || !strings.Contains(out, "Generated 2 PO files") {
		t.Fatalf("i18n init associative = %d, out=%q, stderr=%q", code, out, errOut)
	}
	assertFileExists(t, filepath.Join(localeDir2, "de_DE", "default.po"))
	assertFileExists(t, filepath.Join(localeDir2, "de_DE", "cake.po"))
}

// Ports: Command/I18nCommandTest::testGetOptionParser, Command/I18nCommandTest::testInteractiveQuit, Command/I18nCommandTest::testInteractiveHelp, Command/I18nCommandTest::testInteractiveInit
func TestI18nInteractiveCommand(t *testing.T) {
	app := newI18nTestApp(command.I18nOptions{Config: core.NewConfigure(), Root: t.TempDir()})

	// testGetOptionParser
	code, out, _ := runI18n(t, app, nil, "i18n", "-h")
	if code != console.CodeSuccess || !strings.Contains(out, "cake i18n") {
		t.Fatalf("i18n -h = %d, out=%q", code, out)
	}

	// testInteractiveQuit
	code, _, _ = runI18n(t, app, []string{"q"}, "i18n")
	if code != console.CodeSuccess {
		t.Fatalf("i18n quit = %d", code)
	}

	// testInteractiveHelp
	code, out, _ = runI18n(t, app, []string{"h", "q"}, "i18n")
	if code != console.CodeSuccess || !strings.Contains(out, "cake i18n") {
		t.Fatalf("i18n help = %d, out=%q", code, out)
	}

	// testInteractiveInit (invalid language code 'x')
	code, _, errOut := runI18n(t, app, []string{"i", "x"}, "i18n")
	if code != console.CodeError || !strings.Contains(errOut, "Invalid language code") {
		t.Fatalf("i18n interactive init = %d, stderr=%q", code, errOut)
	}
}
