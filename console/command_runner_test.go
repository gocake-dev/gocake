package console_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// describedCommand stands in for one of CakePHP's core commands in the
// runner and help tests: it has a description and prints a line.
type describedCommand struct {
	console.BaseCommand
	description string
	output      string
}

func (c *describedCommand) Description() string { return c.description }

func (c *describedCommand) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	if c.output != "" {
		io.Out(c.output)
	}
	return console.CodeSuccess, nil
}

// sampleCommand is CakePHP's TestApp SampleCommand.
type sampleCommand struct{ console.BaseCommand }

func (c *sampleCommand) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	io.Out("This is the main method called from SampleCommand")
	return console.CodeSuccess, nil
}

// executedHiddenCommand is CakePHP's TestApp HiddenCommand.
type executedHiddenCommand struct{ console.BaseCommand }

func (c *executedHiddenCommand) Hidden() bool        { return true }
func (c *executedHiddenCommand) Description() string { return "This command should not appear in help" }

func (c *executedHiddenCommand) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	io.Out("Hidden Command Executed!")
	return console.CodeSuccess, nil
}

// groupedCommand is CakePHP's TestApp GroupedCommand.
type groupedCommand struct{ console.BaseCommand }

func (c *groupedCommand) Group() string { return "custom_group" }

func (c *groupedCommand) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	io.Out("Grouped Command!")
	return console.CodeSuccess, nil
}

// widgetCommand takes an optional name argument.
type widgetCommand struct{ console.BaseCommand }

func (c *widgetCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.AddArgument(console.ArgumentConfig{Name: "name", Help: "A name."})
}

func (c *widgetCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	name, err := args.Argument("name")
	if err != nil {
		return console.CodeError, err
	}
	io.Out("ran widget with " + name)
	return console.CodeSuccess, nil
}

// testApp is an application with a fixed list of commands, added after the
// runner's help command, and an optional help header.
type testApp struct {
	names        []string
	commands     []console.Command
	header       string
	bootstrapped int
	bootErr      error
}

func (a *testApp) add(name string, cmd console.Command) *testApp {
	a.names = append(a.names, name)
	a.commands = append(a.commands, cmd)
	return a
}

func (a *testApp) Bootstrap(context.Context) error {
	a.bootstrapped++
	return a.bootErr
}

func (a *testApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	for i, name := range a.names {
		commands.Add(name, a.commands[i])
	}
	return commands
}

// headerApp is a testApp that provides the help header.
type headerApp struct{ *testApp }

func (a headerApp) ConsoleHelpHeader() string { return a.header }

// coreApp is the application of CakePHP's runner tests: the framework's
// commands (stand-ins for those not ported yet) and the test application's.
func coreApp() *testApp {
	sample := &sampleCommand{}
	return (&testApp{}).
		add("version", &command.VersionCommand{}).
		add("cache clear", &describedCommand{description: "Clear all data in a single cache engine"}).
		add("cache list", &describedCommand{description: "Show a list of configured caches."}).
		add("i18n", &describedCommand{description: "I18n commands let you generate .pot files."}).
		add("i18n extract", &describedCommand{description: "Extract translated strings."}).
		add("i18n init", &describedCommand{description: "Initialize a language PO file."}).
		add("routes", &describedCommand{description: "Get the list of routes connected in this application.", output: "URI template"}).
		add("routes check", &describedCommand{description: "Check a URL string against the routes."}).
		add("routes generate", &describedCommand{description: "Check a routing array against the routes."}).
		add("schema_cache build", &describedCommand{description: "Build all metadata caches.", output: "Cache build complete"}).
		add("schema_cache clear", &describedCommand{description: "Clear all metadata caches."}).
		add("abort", &abortCommand{}).
		add("demo", &demoCommand{}).
		add("grouped", &groupedCommand{}).
		add("hidden", &executedHiddenCommand{}).
		add("sample", sample).
		add("test_plugin.sample", sample)
}

// run runs argv with a runner for app and returns the exit code and all
// output, standard output and error together.
func run(t *testing.T, app console.Application, root string, argv ...string) (int, string) {
	t.Helper()
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	code, err := console.NewCommandRunner(app, root).Run(context.Background(), argv, io)
	if err != nil {
		t.Fatalf("Run(%q) error: %v", argv, err)
	}
	return code, out.Output()
}

func wantContains(t *testing.T, output string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("output does not contain %q:\n%s", want, output)
		}
	}
}

func wantNotContains(t *testing.T, output string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(output, u) {
			t.Errorf("output contains %q:\n%s", u, output)
		}
	}
}

// An empty argv, which only an embedding program can pass, is an error
// the caller can report rather than a panic.
func TestRunnerEmptyArgv(t *testing.T) {
	code, err := console.NewCommandRunner(coreApp(), "cake").Run(context.Background(), nil, nil)
	if code != console.CodeError || !errors.Is(err, console.ErrConsole) {
		t.Errorf("Run(nil) = %d, %v; want %d and ErrConsole", code, err, console.CodeError)
	}
}

// An unknown command names the root and the way to list commands, whatever
// characters it contains, and suggests the closest names.
//
// Ports: Console/CommandRunnerTest::testRunInvalidCommand, Console/CommandRunnerTest::testRunInvalidCommandWithSpecialCharacters
func TestRunnerInvalidCommand(t *testing.T) {
	code, output := run(t, coreApp(), "cake", "cake", "nope", "nope", "nope")
	if code != console.CodeError {
		t.Errorf("code = %d, want %d", code, console.CodeError)
	}
	wantContains(t, output, "Unknown command `cake nope`. Run `cake --help` to get the list of commands.")

	_, output = run(t, coreApp(), "cake", "cake", "s/pec[ial")
	wantContains(t, output, "Unknown command `cake s/pec[ial`. Run `cake --help` to get the list of commands.")

	_, output = run(t, coreApp(), "cake", "cake", "rotes")
	wantContains(t, output, "Did you mean: `routes`?", "Other valid choices:")
}

// A word that only starts command names lists those commands, and so does it
// with an unknown word after it, rather than failing.
//
// Ports: Console/CommandRunnerTest::testRunCommandPrefixShowsHelp, Console/CommandRunnerTest::testRunInvalidSubcommandShowsPrefixHelp
func TestRunnerCommandPrefixShowsHelp(t *testing.T) {
	code, output := run(t, coreApp(), "cake", "cake", "cache")
	if code != console.CodeSuccess {
		t.Errorf("code = %d, want 0", code)
	}
	wantContains(t, output, "<info>cache:</info>", "cache clear", "cache list")
	wantNotContains(t, output, "routes")

	code, output = run(t, coreApp(), "cake", "cake", "schema_cache", "invalid")
	if code != console.CodeSuccess {
		t.Errorf("code = %d, want 0", code)
	}
	wantContains(t, output, "<info>schema_cache:</info>", "schema_cache build", "schema_cache clear")
}

// A typo for a subcommand of a command without arguments is an error that
// lists the subcommands; an option or a command's own argument is not.
//
// Ports: Console/CommandRunnerTest::testRunUnknownSubcommandErrorsWhenSiblingsExist, Console/CommandRunnerTest::testRunOptionAfterParentCommandIsNotASubcommand, Console/CommandRunnerTest::testRunPositionalArgumentNotTreatedAsUnknownSubcommand
func TestRunnerUnknownSubcommand(t *testing.T) {
	code, output := run(t, coreApp(), "cake", "cake", "i18n", "nonsense")
	if code != console.CodeError {
		t.Errorf("code = %d, want %d", code, console.CodeError)
	}
	wantContains(t, output, "Unknown command `cake i18n nonsense`.",
		"Available subcommands: `i18n extract`, `i18n init`.", "Run `cake i18n --help` to see usage.")

	code, output = run(t, coreApp(), "cake", "cake", "i18n", "--help")
	if code != console.CodeSuccess {
		t.Errorf("i18n --help: code = %d, want 0", code)
	}
	wantNotContains(t, output, "Unknown command")

	app := (&testApp{}).add("widget", &widgetCommand{}).add("widget all", &emptyCommand{})
	code, output = run(t, app, "cake", "cake", "widget", "Articles")
	if code != console.CodeSuccess {
		t.Errorf("widget Articles: code = %d, want 0", code)
	}
	wantNotContains(t, output, "Unknown command")
	wantContains(t, output, "ran widget with Articles")
}

// --help, -h, no command at all and -v show the list of commands, -v with
// the verbose listing.
//
// Ports: Console/CommandRunnerTest::testRunHelpLongOption, Console/CommandRunnerTest::testRunHelpShortOption, Console/CommandRunnerTest::testRunNoCommand, Console/CommandRunnerTest::testRunVerboseShortOption
func TestRunnerHelp(t *testing.T) {
	for _, argv := range [][]string{{"cake", "--help"}, {"cake", "-h"}, {"cake"}} {
		code, output := run(t, coreApp(), "cake", argv...)
		if code != console.CodeSuccess {
			t.Errorf("%q: code = %d, want 0", argv, code)
		}
		wantContains(t, output, "<info>i18n:</info>", "Available Commands:")
		wantNotContains(t, output, "No command provided")
	}
	for _, flag := range []string{"-v", "--verbose"} {
		code, output := run(t, coreApp(), "cake", "cake", flag)
		if code != console.CodeSuccess {
			t.Errorf("%s: code = %d, want 0", flag, code)
		}
		wantContains(t, output, "Available Commands:", "Current Paths")
	}
}

// An application can replace the help header.
//
// Ports: Console/CommandRunnerTest::testRunNoCommandWithCustomHeaderProvider
func TestRunnerCustomHelpHeader(t *testing.T) {
	app := headerApp{coreApp()}
	app.header = "<info>Acme CLI:</info> 1.2.3"
	code, output := run(t, app, "cake", "cake")
	if code != console.CodeSuccess {
		t.Errorf("code = %d, want 0", code)
	}
	wantContains(t, output, "<info>Acme CLI:</info> 1.2.3")
}

// --version runs the version command.
//
// Ports: Console/CommandRunnerTest::testRunVersionAlias
func TestRunnerVersionAlias(t *testing.T) {
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, nil)
	if _, err := console.NewCommandRunner(coreApp(), "cake").Run(context.Background(), []string{"cake", "--version"}, io); err != nil {
		t.Fatal(err)
	}
	if got := out.Messages(); len(got) == 0 || got[0] != "unknown" {
		t.Errorf("messages = %q, want the version (unknown in tests) first", got)
	}
}

// A command found by one, two or three words runs with the rest of the
// command line, and the longest name wins.
//
// Ports: Console/CommandRunnerTest::testRunValidCommand, Console/CommandRunnerTest::testRunValidCommandInflection, Console/CommandRunnerTest::testRunValidCommandClass, Console/CommandRunnerTest::testRunValidCommandSubcommandName, Console/CommandRunnerTest::testRunValidCommandNestedName
func TestRunnerValidCommand(t *testing.T) {
	code, output := run(t, coreApp(), "cake", "cake", "routes")
	if code != console.CodeSuccess {
		t.Errorf("routes: code = %d", code)
	}
	wantContains(t, output, "URI template")

	code, output = run(t, coreApp(), "cake", "cake", "schema_cache", "build")
	if code != console.CodeSuccess {
		t.Errorf("schema_cache build: code = %d", code)
	}
	wantContains(t, output, "Cache")

	code, output = run(t, (&testApp{}).add("ex", &demoCommand{}), "cake", "cake", "ex")
	if code != console.CodeSuccess {
		t.Errorf("ex: code = %d", code)
	}
	wantContains(t, output, "Demo Command!")

	app := (&testApp{}).add("tool build", &demoCommand{}).add("tool", &abortCommand{})
	code, output = run(t, app, "cake", "cake", "tool", "build")
	if code != console.CodeSuccess {
		t.Errorf("tool build: code = %d", code)
	}
	wantContains(t, output, "Demo Command!")

	app = (&testApp{}).add("tool build assets", &demoCommand{}).add("tool", &abortCommand{})
	code, output = run(t, app, "cake", "cake", "tool", "build", "assets", "extra")
	if code != console.CodeSuccess {
		t.Errorf("tool build assets: code = %d", code)
	}
	wantContains(t, output, "Demo Command!", "extra")
}

// A plugin's command is found by its underscored name, unprefixed, and by
// the plugin's name in CamelCase.
//
// Ports: Console/CommandRunnerTest::testRunSubcommandNameInflection
func TestRunnerSubcommandNameInflection(t *testing.T) {
	app := (&testApp{}).add("my_plugin.tool demo", &demoCommand{}).add("tool demo", &demoCommand{})
	for _, argv := range [][]string{
		{"cake", "my_plugin.tool", "demo"},
		{"cake", "tool", "demo"},
		{"cake", "MyPlugin.tool", "demo"},
	} {
		code, output := run(t, app, "cake", argv...)
		if code != console.CodeSuccess {
			t.Errorf("%q: code = %d, output %s", argv, code, output)
		}
	}
	// A single word is underscored when no command has it as typed.
	code, _ := run(t, (&testApp{}).add("my_tool", &demoCommand{}), "cake", "cake", "MyTool")
	if code != console.CodeSuccess {
		t.Errorf("MyTool: code = %d, want 0 (underscored to my_tool)", code)
	}
}

// A command's StopError gives its code as the exit code.
//
// Ports: Console/CommandRunnerTest::testRunValidCommandWithAbort
func TestRunnerCommandWithAbort(t *testing.T) {
	code, output := run(t, (&testApp{}).add("failure", &abortCommand{}), "cake", "cake", "failure")
	if code != 127 {
		t.Errorf("code = %d, want 127", code)
	}
	wantContains(t, output, "Command aborted")
}

// The runner's root name is the command's root, so a command's help shows
// how it is called.
//
// Ports: Console/CommandRunnerTest::testRunRootNamePropagates, Console/CommandRunnerTest::testRunValidCommandClassHelp
func TestRunnerRootNameAndCommandHelp(t *testing.T) {
	_, output := run(t, (&testApp{}).add("sample", &sampleCommand{}), "widget", "widget", "sample", "-h")
	wantContains(t, output, "widget sample [-h]")
	wantNotContains(t, output, "cake sample [-h]")

	code, output := run(t, (&testApp{}).add("ex", &demoCommand{}), "cake", "cake", "ex", "-h")
	if code != console.CodeSuccess {
		t.Errorf("code = %d, want 0", code)
	}
	wantContains(t, output, "\ncake ex [-h]")
	wantNotContains(t, output, "Demo Command!")
}

// The command's lifecycle callbacks run around Execute.
//
// Ports: Console/CommandRunnerTest::testRunInvokesCommandLifecycleHooks
func TestRunnerInvokesLifecycleHooks(t *testing.T) {
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, nil)
	app := (&testApp{}).add("lifecycle", &eventsCommand{})
	code, err := console.NewCommandRunner(app, "cake").Run(context.Background(), []string{"cake", "lifecycle"}, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("Run = %d, %v", code, err)
	}
	want := []string{"beforeExecute run", "execute run", "afterExecute run"}
	if got := out.Messages(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("messages = %q, want %q", got, want)
	}
}

// failWithCode fails with an ordinary error and an exit code.
type failWithCode struct {
	console.BaseCommand
	code int
	err  error
}

func (c *failWithCode) Execute(context.Context, *console.Arguments, *console.ConsoleIo) (int, error) {
	return c.code, c.err
}

// The runner bootstraps the application once, stops when that fails, keeps
// exit codes within 0..255, and returns a command's error for the caller to
// report.
func TestRunnerBootstrapAndExitCodes(t *testing.T) {
	app := (&testApp{}).add("ok", &emptyCommand{})
	run(t, app, "cake", "cake", "ok")
	if app.bootstrapped != 1 {
		t.Errorf("bootstrapped %d times, want 1", app.bootstrapped)
	}

	boom := errors.New("boom")
	app = (&testApp{bootErr: boom}).add("ok", &emptyCommand{})
	code, err := console.NewCommandRunner(app, "").Run(context.Background(), []string{"cake", "ok"}, console.NewConsoleIo(consoletest.NewStubOutput(), consoletest.NewStubOutput(), nil))
	if !errors.Is(err, boom) || code != console.CodeError {
		t.Errorf("bootstrap failure: Run = %d, %v", code, err)
	}

	for _, c := range []struct{ code, want int }{{0, 0}, {3, 3}, {255, 255}, {256, 1}, {-1, 1}} {
		app := (&testApp{}).add("exit", &failWithCode{code: c.code})
		if code, _ := run(t, app, "cake", "cake", "exit"); code != c.want {
			t.Errorf("Execute returned %d: exit code %d, want %d", c.code, code, c.want)
		}
	}

	app = (&testApp{}).add("fail", &failWithCode{code: 4, err: boom})
	code, err = console.NewCommandRunner(app, "").Run(context.Background(), []string{"cake", "fail"}, console.NewConsoleIo(consoletest.NewStubOutput(), consoletest.NewStubOutput(), nil))
	if !errors.Is(err, boom) || code != 4 {
		t.Errorf("failing command: Run = %d, %v; want 4, boom", code, err)
	}
}

// SetAliases replaces the aliases: without them --version is unknown.
func TestRunnerSetAliases(t *testing.T) {
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, nil)
	runner := console.NewCommandRunner(coreApp(), "cake").SetAliases(map[string]string{"--sample": "sample"})
	if code, _ := runner.Run(context.Background(), []string{"cake", "--sample"}, io); code != console.CodeSuccess {
		t.Errorf("--sample: code = %d", code)
	}
	wantContains(t, out.Output(), "This is the main method called from SampleCommand")
	if code, _ := runner.Run(context.Background(), []string{"cake", "--version"}, io); code != console.CodeError {
		t.Errorf("--version without its alias: code = %d, want 1", code)
	}
}
