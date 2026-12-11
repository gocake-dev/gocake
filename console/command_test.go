package console_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// demoCommand is CakePHP's TestApp DemoCommand: one line per output level
// and the first argument, if any.
type demoCommand struct{ console.BaseCommand }

func (c *demoCommand) Description() string { return "This is a demo command" }

func (c *demoCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	io.Quiet("Quiet!")
	io.Out("Demo Command!")
	io.Verbose("Verbose!")
	if args.HasArgumentAt(0) {
		first, err := args.ArgumentAt(0)
		if err != nil {
			return console.CodeError, err
		}
		io.Out(first)
	}
	return console.CodeSuccess, nil
}

// emptyCommand is CakePHP's plain Command: it does nothing.
type emptyCommand struct{ console.BaseCommand }

func (c *emptyCommand) Execute(context.Context, *console.Arguments, *console.ConsoleIo) (int, error) {
	return console.CodeSuccess, nil
}

// abortCommand is CakePHP's TestApp AbortCommand.
type abortCommand struct{ console.BaseCommand }

func (c *abortCommand) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	io.Error("Command aborted")
	return console.CodeSuccess, c.Abort(127)
}

// nonInteractiveCommand is CakePHP's TestApp NonInteractiveCommand.
type nonInteractiveCommand struct{ console.BaseCommand }

func (c *nonInteractiveCommand) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	result, err := io.Ask("What?", "Default!")
	if err != nil {
		return console.CodeError, err
	}
	io.Quiet("Result: " + result)
	return console.CodeSuccess, nil
}

// eventsCommand is CakePHP's TestApp EventsCommand, with the lifecycle
// callbacks as the optional BeforeExecuter and AfterExecuter interfaces.
type eventsCommand struct{ console.BaseCommand }

func (c *eventsCommand) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	io.Out("execute run")
	return console.CodeSuccess, nil
}

func (c *eventsCommand) BeforeExecute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) {
	io.Out("beforeExecute run")
}

func (c *eventsCommand) AfterExecute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo, _ int) {
	io.Out("afterExecute run")
}

// hiddenCommand is CakePHP's TestApp HiddenCommand.
type hiddenCommand struct{ emptyCommand }

func (c *hiddenCommand) Hidden() bool { return true }

// recordingCommand captures what a command sees during its run.
type recordingCommand struct {
	console.BaseCommand
	parser          func(*console.OptionParser) *console.OptionParser
	initArgs        *console.Arguments
	initIO          *console.ConsoleIo
	initialized     bool
	executeArgs     *console.Arguments
	hydratedArgs    *console.Arguments
	hydratedIO      *console.ConsoleIo
	capturedName    string
	capturedNameErr error
}

func (c *recordingCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	if c.parser != nil {
		return c.parser(p)
	}
	return p
}

func (c *recordingCommand) Initialize(context.Context) error {
	c.initialized = true
	c.initArgs, c.initIO = c.Args(), c.IO()
	return nil
}

func (c *recordingCommand) Execute(_ context.Context, args *console.Arguments, _ *console.ConsoleIo) (int, error) {
	c.executeArgs = args
	c.hydratedArgs, c.hydratedIO = c.Args(), c.IO()
	if args.HasArgument("name") {
		c.capturedName, c.capturedNameErr = c.Args().Argument("name")
	}
	return console.CodeSuccess, nil
}

// newTestIo is CakePHP's getMockIo: a ConsoleIo writing both streams to
// one recording output.
func newTestIo(out *consoletest.StubOutput) *console.ConsoleIo {
	return console.NewConsoleIo(out, out, consoletest.NewStubInput())
}

func mustPanicWith(t *testing.T, target error, message string, fn func()) {
	t.Helper()
	defer func() {
		t.Helper()
		r := recover()
		err, ok := r.(error)
		if !ok {
			t.Fatalf("want a panic with an error, got %v", r)
		}
		if !errors.Is(err, target) {
			t.Errorf("panic %v does not wrap %v", err, target)
		}
		if !strings.Contains(err.Error(), message) {
			t.Errorf("panic %q does not contain %q", err, message)
		}
	}()
	fn()
}

// The full name is what help and the runner print; the root is the program
// name in usage lines.
//
// Ports: Console/CommandTest::testSetName
func TestCommandSetName(t *testing.T) {
	cmd := &emptyCommand{}
	if got := cmd.Name(); got != "cake unknown" {
		t.Errorf("default name = %q", got)
	}
	cmd.SetName("routes show")
	if got := cmd.Name(); got != "routes show" {
		t.Errorf("Name() = %q", got)
	}
	if got := cmd.RootName(); got != "routes" {
		t.Errorf("RootName() = %q", got)
	}
}

// A name without a root cannot build a usage line, so naming a command that
// way is a programming error caught at start-up.
//
// Ports: Console/CommandTest::testSetNameInvalid, Console/CommandTest::testSetNameInvalidLeadingSpace
func TestCommandSetNameInvalid(t *testing.T) {
	mustPanicWith(t, console.ErrInvalidDefinition,
		"the name 'routes_show' is missing a space. Names should look like `cake routes`",
		func() { (&emptyCommand{}).SetName("routes_show") })
	mustPanicWith(t, console.ErrInvalidDefinition, "the name ' routes_show' is missing a space",
		func() { (&emptyCommand{}).SetName(" routes_show") })
}

// The parser is named after the command without its root, so help reads
// "cake routes show".
//
// Ports: Console/CommandTest::testGetOptionParser
func TestCommandOptionParser(t *testing.T) {
	cmd := &demoCommand{}
	cmd.SetName("cake routes show")
	parser := console.CommandOptionParser(cmd)
	if got := parser.Command(); got != "routes show" {
		t.Errorf("Command() = %q", got)
	}
	if got := parser.RootName(); got != "cake" {
		t.Errorf("RootName() = %q", got)
	}
	if got := parser.Description(); got != "This is a demo command" {
		t.Errorf("Description() = %q", got)
	}
}

// Hidden commands are left out of the help list but must still be commands.
//
// Ports: Console/CommandTest::testCommandHiddenInterfaceNotImplementedByDefault, Console/CommandTest::testCommandHiddenInterfaceImplementation
func TestCommandHidden(t *testing.T) {
	var plain console.Command = &emptyCommand{}
	if _, ok := plain.(console.HiddenCommand); ok {
		t.Error("a plain command is hidden")
	}
	var hidden console.Command = &hiddenCommand{}
	h, ok := hidden.(console.HiddenCommand)
	if !ok || !h.Hidden() {
		t.Error("hiddenCommand is not hidden")
	}
}

// Initialize is where a command does set-up that needs its arguments.
//
// Ports: Console/CommandTest::testRunCallsInitialize, Console/BaseCommandTest::testInitializeCanAccessIo, Console/BaseCommandTest::testInitializeCanAccessArgs
func TestRunCommandCallsInitialize(t *testing.T) {
	cmd := &recordingCommand{}
	cmd.SetName("cake example")
	io := newTestIo(consoletest.NewStubOutput())
	if _, err := console.RunCommand(context.Background(), cmd, nil, io); err != nil {
		t.Fatal(err)
	}
	if !cmd.initialized {
		t.Fatal("Initialize was not called")
	}
	if cmd.initIO != io {
		t.Error("IO() is not the run's ConsoleIo in Initialize")
	}
	if cmd.initArgs == nil {
		t.Error("Args() is nil in Initialize")
	}
}

// Commands and the helpers they share read the run's arguments and io from
// the embedded BaseCommand, so they must be set before Execute.
//
// Ports: Console/BaseCommandTest::testRunHydratesArgs, Console/BaseCommandTest::testRunHydratesIo, Console/BaseCommandTest::testRunHydratedArgsMatchExecuteArgs, Console/BaseCommandTest::testRunHydratesPropertiesBeforeExecute
func TestRunCommandHydrates(t *testing.T) {
	cmd := &recordingCommand{}
	cmd.SetName("cake test")
	io := newTestIo(consoletest.NewStubOutput())
	code, err := console.RunCommand(context.Background(), cmd, nil, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("RunCommand = %d, %v", code, err)
	}
	if cmd.hydratedArgs == nil {
		t.Error("Args() is nil in Execute")
	}
	if cmd.hydratedArgs != cmd.executeArgs {
		t.Error("Args() is not the Arguments passed to Execute")
	}
	if cmd.hydratedIO != io {
		t.Error("IO() is not the run's ConsoleIo")
	}
}

// The hydrated arguments are the parsed command line.
//
// Ports: Console/BaseCommandTest::testRunHydratedArgsContainParsedValues
func TestRunCommandHydratedArgsContainParsedValues(t *testing.T) {
	cmd := &recordingCommand{parser: func(p *console.OptionParser) *console.OptionParser {
		return p.AddArgument(console.ArgumentConfig{Name: "name", Required: true})
	}}
	cmd.SetName("cake test")
	if _, err := console.RunCommand(context.Background(), cmd, []string{"Alice"}, newTestIo(consoletest.NewStubOutput())); err != nil {
		t.Fatal(err)
	}
	if cmd.capturedNameErr != nil || cmd.capturedName != "Alice" {
		t.Errorf("Argument(name) = %q, %v", cmd.capturedName, cmd.capturedNameErr)
	}
}

// -h and --help print the usage instead of running the command.
//
// Ports: Console/CommandTest::testRunOutputHelp, Console/CommandTest::testRunOutputHelpLongOption
func TestRunCommandOutputHelp(t *testing.T) {
	for _, flag := range []string{"-h", "--help"} {
		cmd := &emptyCommand{}
		cmd.SetName("cake demo")
		out := consoletest.NewStubOutput()
		code, err := console.RunCommand(context.Background(), cmd, []string{flag}, newTestIo(out))
		if err != nil || code != console.CodeSuccess {
			t.Fatalf("%s: RunCommand = %d, %v", flag, code, err)
		}
		messages := out.Output()
		if strings.Contains(messages, "Demo") {
			t.Errorf("%s: the command ran: %q", flag, messages)
		}
		if !strings.Contains(messages, "cake demo [-h]") {
			t.Errorf("%s: no usage line in %q", flag, messages)
		}
	}
}

// `--help xml` prints the help as XML, for tools that read it.
func TestRunCommandOutputHelpXML(t *testing.T) {
	cmd := &demoCommand{}
	cmd.SetName("cake demo")
	out := consoletest.NewStubOutput()
	code, err := console.RunCommand(context.Background(), cmd, []string{"--help", "xml"}, newTestIo(out))
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("RunCommand = %d, %v", code, err)
	}
	if got := out.Output(); !strings.HasPrefix(got, `<?xml version="1.0"?>`) || !strings.Contains(got, "<command>demo</command>") {
		t.Errorf("help is not XML: %q", got)
	}
	if out.OutputAs() != console.Raw {
		t.Errorf("output mode = %v, want Raw", out.OutputAs())
	}
}

// --verbose and --quiet set how much a command prints.
//
// Ports: Console/CommandTest::testRunVerboseOption, Console/CommandTest::testRunQuietOption
func TestRunCommandOutputLevel(t *testing.T) {
	cmd := &demoCommand{}
	cmd.SetName("cake demo")
	out := consoletest.NewStubOutput()
	code, err := console.RunCommand(context.Background(), cmd, []string{"--verbose"}, newTestIo(out))
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("RunCommand = %d, %v", code, err)
	}
	messages := out.Output()
	for _, want := range []string{"Verbose!", "Demo Command!", "Quiet!"} {
		if !strings.Contains(messages, want) {
			t.Errorf("--verbose: %q missing from %q", want, messages)
		}
	}
	if strings.Contains(messages, "cake demo [-h]") {
		t.Errorf("--verbose printed the help: %q", messages)
	}

	out = consoletest.NewStubOutput()
	if _, err := console.RunCommand(context.Background(), cmd, []string{"--quiet"}, newTestIo(out)); err != nil {
		t.Fatal(err)
	}
	if got := out.Messages(); !reflect.DeepEqual(got, []string{"Quiet!"}) {
		t.Errorf("--quiet printed %q", got)
	}
}

// A command line the parser rejects is the user's mistake: it is printed
// and the exit code is an error, without an error value for the caller.
//
// Ports: Console/CommandTest::testRunOptionParserFailure
func TestRunCommandOptionParserFailure(t *testing.T) {
	cmd := &recordingCommand{parser: func(p *console.OptionParser) *console.OptionParser {
		return p.AddArgument(console.ArgumentConfig{Name: "name", Required: true})
	}}
	cmd.SetName("cake example")
	out := consoletest.NewStubOutput()
	code, err := console.RunCommand(context.Background(), cmd, nil, newTestIo(out))
	if err != nil || code != console.CodeError {
		t.Fatalf("RunCommand = %d, %v", code, err)
	}
	if want := "Error: Missing required argument. The `name` argument is required"; !strings.Contains(out.Output(), want) {
		t.Errorf("output %q lacks %q", out.Output(), want)
	}

	out = consoletest.NewStubOutput()
	code, _ = console.RunCommand(context.Background(), cmd, []string{"--nope", "x"}, newTestIo(out))
	if want := "<error>Error: Unknown option `nope`.</error>"; code != console.CodeError || !strings.Contains(out.Output(), want) {
		t.Errorf("unknown option: code %d, output %q", code, out.Output())
	}
}

// failingCommand returns an error that is not a StopError.
type failingCommand struct{ emptyCommand }

var errBroken = errors.New("broken")

func (c *failingCommand) Execute(context.Context, *console.Arguments, *console.ConsoleIo) (int, error) {
	return console.CodeSuccess, fmt.Errorf("execute: %w", errBroken)
}

// An error from Execute is a failure even when the code claims success, and
// AfterExecute does not run after it (CakePHP skips afterExecute when
// execute throws).
func TestRunCommandExecuteError(t *testing.T) {
	cmd := &failingCommand{}
	cmd.SetName("cake fail")
	code, err := console.RunCommand(context.Background(), cmd, nil, newTestIo(consoletest.NewStubOutput()))
	if !errors.Is(err, errBroken) || code != console.CodeError {
		t.Errorf("RunCommand = %d, %v", code, err)
	}
}

// Abort stops a command with a chosen exit code.
//
// Ports: Console/CommandTest::testAbort, Console/CommandTest::testAbortCustomCode
func TestCommandAbort(t *testing.T) {
	cmd := &emptyCommand{}
	for _, code := range []int{console.CodeError, 99} {
		var stop *console.StopError
		if err := cmd.Abort(code); !errors.As(err, &stop) || stop.Code != code || stop.Message != "Command aborted" {
			t.Errorf("Abort(%d) = %#v", code, err)
		}
	}
}

// A command can run another one, with its own command line, on the same io.
//
// Ports: Console/CommandTest::testExecuteCommandInstance, Console/CommandTest::testExecuteCommandArguments, Console/CommandTest::testExecuteCommandArgumentsOptions
func TestExecuteCommand(t *testing.T) {
	tests := []struct {
		argv []string
		want []string
	}{
		{nil, []string{"Quiet!", "Demo Command!"}},
		{[]string{"Jane"}, []string{"Quiet!", "Demo Command!", "Jane"}},
		{[]string{"--quiet", "Jane"}, []string{"Quiet!"}},
	}
	for _, tt := range tests {
		out := consoletest.NewStubOutput()
		cmd := &emptyCommand{}
		code, err := cmd.ExecuteCommand(context.Background(), &demoCommand{}, tt.argv, newTestIo(out))
		if err != nil || code != console.CodeSuccess {
			t.Fatalf("%q: ExecuteCommand = %d, %v", tt.argv, code, err)
		}
		if got := out.Messages(); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%q: printed %q, want %q", tt.argv, got, tt.want)
		}
	}
}

// An aborted inner command gives its exit code back to the caller instead
// of stopping the caller too.
//
// Ports: Console/CommandTest::testExecuteCommandAbort
func TestExecuteCommandAbort(t *testing.T) {
	out := consoletest.NewStubOutput()
	code, err := (&emptyCommand{}).ExecuteCommand(context.Background(), &abortCommand{}, nil, newTestIo(out))
	if err != nil || code != 127 {
		t.Fatalf("ExecuteCommand = %d, %v", code, err)
	}
	if got := out.Messages(); !reflect.DeepEqual(got, []string{"<error>Command aborted</error>"}) {
		t.Errorf("printed %q", got)
	}
}

// --quiet makes questions take their defaults, so scripts never block.
//
// Ports: Console/CommandTest::testExecuteCommandNonInteractive
func TestExecuteCommandNonInteractive(t *testing.T) {
	out := consoletest.NewStubOutput()
	if _, err := (&emptyCommand{}).ExecuteCommand(context.Background(), &nonInteractiveCommand{}, []string{"--quiet"}, newTestIo(out)); err != nil {
		t.Fatal(err)
	}
	if got := out.Messages(); !reflect.DeepEqual(got, []string{"Result: Default!"}) {
		t.Errorf("printed %q", got)
	}
}

// The lifecycle callbacks run around Execute, in order.
//
// Ports: Console/CommandTest::testExecuteCommandWithEventHooks
func TestExecuteCommandWithLifecycleHooks(t *testing.T) {
	out := consoletest.NewStubOutput()
	if _, err := (&emptyCommand{}).ExecuteCommand(context.Background(), &eventsCommand{}, nil, newTestIo(out)); err != nil {
		t.Fatal(err)
	}
	want := []string{"beforeExecute run", "execute run", "afterExecute run"}
	if got := out.Messages(); !reflect.DeepEqual(got, want) {
		t.Errorf("printed %q, want %q", got, want)
	}
}
