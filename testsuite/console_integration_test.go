package testsuite_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/testsuite"
)

type sampleTestCmd struct{ console.BaseCommand }

func (c *sampleTestCmd) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	io.Out("This is the main method called from SampleCommand")
	return console.CodeSuccess, nil
}

type abortTestCmd struct{ console.BaseCommand }

func (c *abortTestCmd) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	return 0, io.Abort("Command aborted", 127)
}

type formatSpecifierTestCmd struct{ console.BaseCommand }

func (c *formatSpecifierTestCmd) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	io.Out("Be careful! %s is a format specifier!")
	return console.CodeSuccess, nil
}

type integrationTestCmd struct{ console.BaseCommand }

func (c *integrationTestCmd) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.
		AddArgument(console.ArgumentConfig{Name: "arg", Required: true}).
		AddOption(console.OptionConfig{Name: "opt"})
}

func (c *integrationTestCmd) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	arg, _ := args.Argument("arg")
	opt, _ := args.Option("opt")
	io.Out("arg: " + arg)
	if opt != "" {
		io.Out("opt: " + opt)
	}
	return console.CodeSuccess, nil
}

type bridgeTestCmd struct{ console.BaseCommand }

func (c *bridgeTestCmd) Execute(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	q1, err := io.Ask("What is your quest?", "")
	if err != nil {
		return console.CodeError, err
	}
	if q1 != "cake" {
		io.Error("No!")
		return console.CodeError, nil
	}
	q2, err := io.Ask("What is your favorite color?", "")
	if err != nil {
		return console.CodeError, err
	}
	if q2 == "blue" {
		io.Out("You may pass")
		return console.CodeSuccess, nil
	}
	io.Error("No!")
	return console.CodeError, nil
}

type dependencyTestCmd struct {
	console.BaseCommand
	container *core.Container
}

func (c *dependencyTestCmd) Execute(ctx context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
	val, err := c.container.Get(ctx, "stdClass")
	if err != nil {
		return console.CodeError, err
	}
	b, err := json.Marshal(val)
	if err != nil {
		return console.CodeError, err
	}
	io.Out("constructor inject: " + string(b))
	return console.CodeSuccess, nil
}

type integrationConsoleApp struct {
	container *core.Container
	routes    *routing.RouteCollection
}

func newIntegrationConsoleApp() *integrationConsoleApp {
	routes := routing.NewRouteCollection()
	rb := routes.CreateRouteBuilder("/")
	rb.Connect("/", map[string]string{"controller": "Pages", "action": "display"}, routing.RouteOptions{})
	c := core.NewContainer(nil)
	c.Add("stdClass", map[string]any{"default": true})
	return &integrationConsoleApp{container: c, routes: routes}
}

func (a *integrationConsoleApp) Container() *core.Container { return a.container }

func (a *integrationConsoleApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("sample", &sampleTestCmd{}).
		Add("abort", &abortTestCmd{}).
		Add("abort_command", &abortTestCmd{}).
		Add("format_specifier_command", &formatSpecifierTestCmd{}).
		Add("routes", command.NewRoutesCommand(a.routes)).
		Add("integration", &integrationTestCmd{}).
		Add("bridge", &bridgeTestCmd{}).
		Add("dependency", &dependencyTestCmd{container: a.container})
}

// Ports: Console/TestSuite/ConsoleIntegrationTestTraitTest::testExecWithCommandRunner, Console/TestSuite/ConsoleIntegrationTestTraitTest::testExec, Console/TestSuite/ConsoleIntegrationTestTraitTest::testExecCommandWithStopException, Console/TestSuite/ConsoleIntegrationTestTraitTest::testExecCommandWithFormatSpecifier, Console/TestSuite/ConsoleIntegrationTestTraitTest::testExecClearsOutput, Console/TestSuite/ConsoleIntegrationTestTraitTest::testExecCoreCommand
func TestConsoleIntegrationExecBasics(t *testing.T) {
	ctx := context.Background()
	ct := testsuite.NewConsoleIntegrationTest(t, newIntegrationConsoleApp())

	// testExecWithCommandRunner
	if err := ct.Exec(ctx, ""); err != nil {
		t.Fatalf("Exec empty: %v", err)
	}
	ct.AssertExitCode(console.CodeSuccess)
	ct.AssertOutputContains("Available Commands")
	ct.AssertExitSuccess()

	// testExec
	if err := ct.Exec(ctx, "sample"); err != nil {
		t.Fatalf("Exec sample: %v", err)
	}
	ct.AssertOutputContains("SampleCommand")
	ct.AssertExitCode(console.CodeSuccess)

	// testExecCommandWithStopException
	if err := ct.Exec(ctx, "abort_command"); err != nil {
		t.Fatalf("Exec abort_command: %v", err)
	}
	ct.AssertExitCode(127)
	ct.AssertErrorContains("Command aborted")

	// testExecCommandWithFormatSpecifier
	if err := ct.Exec(ctx, "format_specifier_command"); err != nil {
		t.Fatalf("Exec format_specifier_command: %v", err)
	}
	ct.AssertOutputContains("format specifier")
	ct.AssertExitCode(console.CodeSuccess)

	// testExecClearsOutput
	if err := ct.Exec(ctx, "sample"); err != nil {
		t.Fatalf("Exec sample: %v", err)
	}
	ct.AssertOutputContains("SampleCommand")
	ct.AssertExitCode(console.CodeSuccess)
	if err := ct.Exec(ctx, "abort"); err != nil {
		t.Fatalf("Exec abort: %v", err)
	}
	ct.AssertOutputNotContains("SampleCommand")
	ct.AssertErrorContains("Command aborted")
	ct.AssertExitCode(127)

	// testExecCoreCommand
	if err := ct.Exec(ctx, "routes"); err != nil {
		t.Fatalf("Exec routes: %v", err)
	}
	ct.AssertExitCode(console.CodeSuccess)
}

// Ports: Console/TestSuite/ConsoleIntegrationTestTraitTest::testExecWithArgsAndOption, Console/TestSuite/ConsoleIntegrationTestTraitTest::testExecWithJsonArg, Console/TestSuite/ConsoleIntegrationTestTraitTest::testExecWithMissingRequiredArg, Console/TestSuite/ConsoleIntegrationTestTraitTest::testAssertOutputRegExp, Console/TestSuite/ConsoleIntegrationTestTraitTest::testCommandStringToArgs
func TestConsoleIntegrationArgsAndPatterns(t *testing.T) {
	ctx := context.Background()
	ct := testsuite.NewConsoleIntegrationTest(t, newIntegrationConsoleApp())

	// testExecWithArgsAndOption
	if err := ct.Exec(ctx, `integration arg --opt="some string"`); err != nil {
		t.Fatalf("Exec args/opt: %v", err)
	}
	ct.AssertErrorEmpty()
	ct.AssertOutputContains("arg: arg")
	ct.AssertOutputContains("opt: some string")
	ct.AssertExitCode(console.CodeSuccess)

	// testExecWithJsonArg
	if err := ct.Exec(ctx, `integration '{"key":"value"}'`); err != nil {
		t.Fatalf("Exec json arg: %v", err)
	}
	ct.AssertErrorEmpty()
	ct.AssertOutputContains(`arg: {"key":"value"}`)
	ct.AssertExitCode(console.CodeSuccess)

	// testExecWithMissingRequiredArg
	if err := ct.Exec(ctx, "integration"); err != nil {
		t.Fatalf("Exec missing required arg: %v", err)
	}
	ct.AssertErrorContains("Missing required argument")
	ct.AssertErrorContains("`arg` argument is required")
	ct.AssertExitCode(console.CodeError)

	// testAssertOutputRegExp
	if err := ct.Exec(ctx, "sample"); err != nil {
		t.Fatalf("Exec sample: %v", err)
	}
	ct.AssertOutputRegExp(`/^[A-Z]+/mi`)

	// testCommandStringToArgs
	got := testsuite.CommandStringToArgs(`command --something=nothing --with-spaces="quote me on that" 'quoted \"arg\"'`)
	want := []string{"command", "--something=nothing", "--with-spaces=quote me on that", `quoted \"arg\"`}
	if !slices.Equal(got, want) {
		t.Fatalf("CommandStringToArgs = %#v, want %#v", got, want)
	}
	gotJSON := testsuite.CommandStringToArgs(`   --json='{"key":"\"val\"","this":true}'`)
	wantJSON := []string{`--json={"key":"\"val\"","this":true}`}
	if !slices.Equal(gotJSON, wantJSON) {
		t.Fatalf("CommandStringToArgs(json) = %#v, want %#v", gotJSON, wantJSON)
	}
}

// Ports: Console/TestSuite/ConsoleIntegrationTestTraitTest::testExecWithInput, Console/TestSuite/ConsoleIntegrationTestTraitTest::testExecWithMissingInput, Console/TestSuite/ConsoleIntegrationTestTraitTest::testExecWithMultipleInput, Console/TestSuite/ConsoleIntegrationTestTraitTest::testExecWithInputOnSecondCall, Console/TestSuite/ConsoleIntegrationTestTraitTest::testExecWithMockServiceDependencies
func TestConsoleIntegrationInputAndMockServices(t *testing.T) {
	ctx := context.Background()
	ct := testsuite.NewConsoleIntegrationTest(t, newIntegrationConsoleApp())

	// testExecWithInput
	if err := ct.Exec(ctx, "bridge", "javascript"); err != nil {
		t.Fatalf("Exec bridge(javascript): %v", err)
	}
	ct.AssertErrorContains("No!")
	ct.AssertExitCode(console.CodeError)

	// testExecWithMissingInput
	err := ct.Exec(ctx, "bridge", "cake")
	if !errors.Is(err, consoletest.ErrMissingInput) || !strings.Contains(err.Error(), "no more input") {
		t.Fatalf("expected ErrMissingInput, got %v", err)
	}

	// testExecWithMultipleInput
	if err := ct.Exec(ctx, "bridge", "cake", "blue"); err != nil {
		t.Fatalf("Exec bridge(cake, blue): %v", err)
	}
	ct.AssertOutputContains("You may pass")
	ct.AssertExitCode(console.CodeSuccess)

	// testExecWithInputOnSecondCall
	ct2 := testsuite.NewConsoleIntegrationTest(t, newIntegrationConsoleApp())
	if err := ct2.Exec(ctx, `integration "test"`); err != nil {
		t.Fatalf("Exec integration: %v", err)
	}
	ct2.AssertExitCode(console.CodeSuccess)
	if err := ct2.Exec(ctx, "bridge", "cake", "blue"); err != nil {
		t.Fatalf("Exec bridge second call: %v", err)
	}
	ct2.AssertOutputContains("You may pass")
	ct2.AssertExitCode(console.CodeSuccess)

	// testExecWithMockServiceDependencies
	ct3 := testsuite.NewConsoleIntegrationTest(t, newIntegrationConsoleApp())
	ct3.MockService("stdClass", core.Factory(func(_ context.Context, _ *core.Container) (any, error) {
		return map[string]any{"console-mock": true}, nil
	}))
	if err := ct3.Exec(ctx, "dependency"); err != nil {
		t.Fatalf("Exec dependency: %v", err)
	}
	ct3.AssertOutputContains(`constructor inject: {"console-mock":true}`)
	ct3.AssertExitCode(console.CodeSuccess)
}

// Ports: Console/TestSuite/ConsoleIntegrationTestTraitTest::testAssertionFailureMessages, Console/TestSuite/ConsoleIntegrationTestTraitTest::testDebugOutput
func TestConsoleIntegrationFailureMessagesAndDebugOutput(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name    string
		pattern string
		invoke  func(ct *testsuite.ConsoleIntegrationTest)
	}{
		{"assertExitCode", "Failed asserting that `1` matches exit code `0`", func(ct *testsuite.ConsoleIntegrationTest) { ct.AssertExitCode(console.CodeError) }},
		{"assertExitCodeOutput", `(?s)STDOUT.*Route name.*STDERR`, func(ct *testsuite.ConsoleIntegrationTest) { ct.AssertExitCode(console.CodeError) }},
		{"assertOutputEmpty", "Failed asserting that output is empty", func(ct *testsuite.ConsoleIntegrationTest) { ct.AssertOutputEmpty() }},
		{"assertOutputContains", "Failed asserting that 'missing' is in output", func(ct *testsuite.ConsoleIntegrationTest) { ct.AssertOutputContains("missing") }},
		{"assertOutputNotContains", "Failed asserting that 'Pages' is not in output", func(ct *testsuite.ConsoleIntegrationTest) { ct.AssertOutputNotContains("Pages") }},
		{"assertOutputRegExp", "Failed asserting that `/missing/` PCRE pattern found in output", func(ct *testsuite.ConsoleIntegrationTest) { ct.AssertOutputRegExp("/missing/") }},
		{"assertOutputContainsRow", "Failed asserting that .* row was in output", func(ct *testsuite.ConsoleIntegrationTest) { ct.AssertOutputContainsRow([]string{"test", "missing"}) }},
		{"assertErrorContains", "Failed asserting that 'test' is in error output", func(ct *testsuite.ConsoleIntegrationTest) { ct.AssertErrorContains("test") }},
		{"assertErrorRegExp", "Failed asserting that `/test/` PCRE pattern found in error output", func(ct *testsuite.ConsoleIntegrationTest) { ct.AssertErrorRegExp("/test/") }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spy := newSpyTB(t)
			ct := testsuite.NewConsoleIntegrationTest(spy, newIntegrationConsoleApp())
			if err := ct.Exec(ctx, "routes"); err != nil {
				t.Fatalf("Exec routes: %v", err)
			}
			tc.invoke(ct)
			if len(spy.errors) == 0 {
				t.Fatalf("expected assertion failure for %s", tc.name)
			}
			re := regexp.MustCompile(tc.pattern)
			if !re.MatchString(spy.errors[0]) {
				t.Fatalf("failure message %q does not match %q", spy.errors[0], tc.pattern)
			}
		})
	}

	// testDebugOutput
	ct := testsuite.NewConsoleIntegrationTest(t, newIntegrationConsoleApp())
	if err := ct.Exec(ctx, "sample"); err != nil {
		t.Fatalf("Exec sample: %v", err)
	}
	var buf bytes.Buffer
	_, file, line, _ := runtime.Caller(0)
	if err := ct.DebugOutput(&buf); err != nil {
		t.Fatalf("DebugOutput: %v", err)
	}
	want := fmt.Sprintf(
		"%s on %d\n########## debugOutput() ##########\nExit Code\n0\n\nSTDOUT\nThis is the main method called from SampleCommand\n\nSTDERR\n\n###################################\n",
		file, line+1,
	)
	if buf.String() != want {
		t.Fatalf("DebugOutput:\n%s\nwant:\n%s", buf.String(), want)
	}
}
