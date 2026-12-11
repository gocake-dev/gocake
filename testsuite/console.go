package testsuite

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/core"
)

// CommandStringToArgs splits a CLI command string into argv tokens following
// CakePHP 5's ConsoleIntegrationTestTrait::commandStringToArgs state machine:
// spaces delimit arguments outside quotes, single and double quotes group
// spaces while preserving the other quote character verbatim, and backslashes
// are kept literal.
func CommandStringToArgs(command string) []string {
	var (
		inDQuote bool
		inSQuote bool
		arg      strings.Builder
		argv     []string
	)
	for i := 0; i < len(command); i++ {
		ch := command[i]
		if ch == ' ' && !inDQuote && !inSQuote {
			if arg.Len() > 0 {
				argv = append(argv, arg.String())
				arg.Reset()
			}
			continue
		}
		if inSQuote && ch == '\'' {
			inSQuote = false
			continue
		}
		if inDQuote && ch == '"' {
			inDQuote = false
			continue
		}
		if ch == '"' && !inSQuote {
			inDQuote = true
			continue
		}
		if ch == '\'' && !inDQuote {
			inSQuote = true
			continue
		}
		arg.WriteByte(ch)
	}
	argv = append(argv, arg.String())
	return argv
}

// ConsoleIntegrationTest runs console commands against a console.Application
// with stubbed stdin/stdout/stderr and asserts exit codes and output, porting
// CakePHP 5's ConsoleIntegrationTestTrait.
type ConsoleIntegrationTest struct {
	t            testing.TB
	app          console.Application
	appFactory   func() console.Application
	root         string
	mockServices map[string]any
	out          *consoletest.StubOutput
	errOut       *consoletest.StubOutput
	in           *consoletest.StubInput
	exitCode     *int
	lastErr      error
}

// NewConsoleIntegrationTest creates a ConsoleIntegrationTest for app.
// root defaults to "cake".
func NewConsoleIntegrationTest(t testing.TB, app console.Application, root ...string) *ConsoleIntegrationTest {
	t.Helper()
	r := "cake"
	if len(root) > 0 && root[0] != "" {
		r = root[0]
	}
	return &ConsoleIntegrationTest{
		t:            t,
		app:          app,
		root:         r,
		mockServices: map[string]any{},
	}
}

// NewConsoleIntegrationTestFactory creates a ConsoleIntegrationTest that
// builds a fresh console.Application before each Exec call.
func NewConsoleIntegrationTestFactory(t testing.TB, factory func() console.Application, root ...string) *ConsoleIntegrationTest {
	t.Helper()
	ct := NewConsoleIntegrationTest(t, nil, root...)
	ct.appFactory = factory
	return ct
}

// MockService registers a replacement concrete value or core.Factory for id on
// applications implementing core.ContainerApplication.
func (c *ConsoleIntegrationTest) MockService(id string, concrete any) *ConsoleIntegrationTest {
	c.mockServices[id] = concrete
	return c
}

// RemoveMockService removes a previously registered mock service override.
func (c *ConsoleIntegrationTest) RemoveMockService(id string) *ConsoleIntegrationTest {
	delete(c.mockServices, id)
	return c
}

func (c *ConsoleIntegrationTest) resolveApp(ctx context.Context) console.Application {
	app := c.app
	if c.appFactory != nil {
		app = c.appFactory()
	}
	if app != nil && len(c.mockServices) > 0 {
		if ca, ok := app.(core.ContainerApplication); ok && ca.Container() != nil {
			applyMockServices(ctx, ca.Container(), c.mockServices)
		}
	}
	return app
}

// Exec executes command (without the leading executable name) with optional
// interactive input replies, capturing exit code, stdout, and stderr.
func (c *ConsoleIntegrationTest) Exec(ctx context.Context, command string, input ...string) error {
	c.t.Helper()
	app := c.resolveApp(ctx)
	if app == nil {
		return fmt.Errorf("%w: console application is nil", ErrTestSuite)
	}
	if c.out == nil {
		c.out = consoletest.NewStubOutput()
	}
	if c.errOut == nil {
		c.errOut = consoletest.NewStubOutput()
	}
	c.out.Clear()
	c.errOut.Clear()
	if c.in == nil || len(input) > 0 {
		c.in = consoletest.NewStubInput(input...)
	}

	fullCmd := c.root
	if strings.TrimSpace(command) != "" {
		fullCmd += " " + command
	}
	args := CommandStringToArgs(fullCmd)

	io := console.NewConsoleIo(c.out, c.errOut, c.in)
	runner := console.NewCommandRunner(app, c.root)
	code, err := runner.Run(ctx, args, io)
	if err != nil {
		var stopErr *console.StopError
		if errors.As(err, &stopErr) {
			code = stopErr.Code
			err = nil
		} else if errors.Is(err, consoletest.ErrMissingInput) {
			msgs := c.out.Messages()
			if len(msgs) > 0 {
				err = fmt.Errorf("%w\nThe question asked was: %s", err, msgs[len(msgs)-1])
			}
		}
	}
	c.exitCode = &code
	c.lastErr = err
	return err
}

// ExitCode returns the captured exit code and whether Exec has run.
func (c *ConsoleIntegrationTest) ExitCode() (int, bool) {
	if c.exitCode == nil {
		return 0, false
	}
	return *c.exitCode, true
}

// LastError returns the error returned by the most recent Exec call.
func (c *ConsoleIntegrationTest) LastError() error {
	return c.lastErr
}

// Output returns the captured stdout joined with newlines.
func (c *ConsoleIntegrationTest) Output() string {
	if c.out == nil {
		return ""
	}
	return c.out.Output()
}

// ErrorOutput returns the captured stderr joined with newlines.
func (c *ConsoleIntegrationTest) ErrorOutput() string {
	if c.errOut == nil {
		return ""
	}
	return c.errOut.Output()
}

// OutMessages returns individual captured stdout lines.
func (c *ConsoleIntegrationTest) OutMessages() []string {
	if c.out == nil {
		return nil
	}
	return c.out.Messages()
}

// ErrMessages returns individual captured stderr lines.
func (c *ConsoleIntegrationTest) ErrMessages() []string {
	if c.errOut == nil {
		return nil
	}
	return c.errOut.Messages()
}

// DebugOutput writes the caller file/line, exit code, stdout, and stderr of
// the last command run to w, porting ConsoleIntegrationTestTrait::debugOutput.
func (c *ConsoleIntegrationTest) DebugOutput(w io.Writer) error {
	_, file, line, _ := runtime.Caller(1)
	codeStr := ""
	if c.exitCode != nil {
		codeStr = fmt.Sprintf("%d", *c.exitCode)
	}
	_, err := fmt.Fprintf(w,
		"%s on %d\n########## debugOutput() ##########\nExit Code\n%s\n\nSTDOUT\n%s\n\nSTDERR\n%s\n###################################\n",
		file, line, codeStr, c.Output(), c.ErrorOutput(),
	)
	return err
}

// AssertExitCode asserts that the last command exited with expected.
func (c *ConsoleIntegrationTest) AssertExitCode(expected int, msg ...string) {
	c.t.Helper()
	actualStr := "null"
	matched := false
	if c.exitCode != nil {
		actualStr = fmt.Sprintf("%d", *c.exitCode)
		matched = *c.exitCode == expected
	}
	if !matched {
		detail := fmt.Sprintf("Failed asserting that `%d` matches exit code `%s`.\nSTDOUT\n%s\n\nSTDERR\n%s",
			expected, actualStr, c.Output(), c.ErrorOutput())
		c.t.Errorf("%s", formatMsg(detail, msg...))
	}
}

// AssertExitSuccess asserts that the last command exited with console.CodeSuccess (0).
func (c *ConsoleIntegrationTest) AssertExitSuccess(msg ...string) {
	c.t.Helper()
	c.AssertExitCode(console.CodeSuccess, msg...)
}

// AssertExitError asserts that the last command exited with console.CodeError (1).
func (c *ConsoleIntegrationTest) AssertExitError(msg ...string) {
	c.t.Helper()
	c.AssertExitCode(console.CodeError, msg...)
}

// AssertOutputEmpty asserts that stdout is empty.
func (c *ConsoleIntegrationTest) AssertOutputEmpty(msg ...string) {
	c.t.Helper()
	out := c.Output()
	if out != "" {
		c.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that output is empty.\nactual result:\n%s", out), msg...))
	}
}

// AssertOutputContains asserts that stdout contains expected.
func (c *ConsoleIntegrationTest) AssertOutputContains(expected string, msg ...string) {
	c.t.Helper()
	out := c.Output()
	if !strings.Contains(out, expected) {
		c.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that '%s' is in output.\nactual result:\n%s", expected, out), msg...))
	}
}

// AssertOutputNotContains asserts that stdout does not contain expected.
func (c *ConsoleIntegrationTest) AssertOutputNotContains(expected string, msg ...string) {
	c.t.Helper()
	out := c.Output()
	if strings.Contains(out, expected) {
		c.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that '%s' is not in output.\nactual result:\n%s", expected, out), msg...))
	}
}

// AssertOutputContainsRow asserts that stdout contains a table row whose cells
// match row separated by pipe columns (`\s+\|\s+`), porting
// ConsoleIntegrationTestTrait::assertOutputContainsRow.
func (c *ConsoleIntegrationTest) AssertOutputContainsRow(row []string, msg ...string) {
	c.t.Helper()
	quoted := make([]string, len(row))
	for i, cell := range row {
		quoted[i] = regexp.QuoteMeta(cell)
	}
	pat := strings.Join(quoted, `\s+\|\s+`)
	re, err := regexp.Compile(pat)
	if err != nil {
		c.t.Errorf("Invalid row regexp %q: %v", pat, err)
		return
	}
	out := c.Output()
	if !re.MatchString(out) {
		c.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that %v row was in output.\nactual result:\n%s", row, out), msg...))
	}
}

// AssertOutputRegExp asserts that stdout matches regular expression pattern.
func (c *ConsoleIntegrationTest) AssertOutputRegExp(pattern string, msg ...string) {
	c.t.Helper()
	re, err := compileCakeRegExp(pattern)
	if err != nil {
		c.t.Errorf("Invalid regexp %q: %v", pattern, err)
		return
	}
	out := c.Output()
	if !re.MatchString(out) {
		c.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that `%s` PCRE pattern found in output.\nactual result:\n%s", pattern, out), msg...))
	}
}

// AssertErrorEmpty asserts that stderr is empty.
func (c *ConsoleIntegrationTest) AssertErrorEmpty(msg ...string) {
	c.t.Helper()
	errOut := c.ErrorOutput()
	if errOut != "" {
		c.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that error output is empty.\nactual result:\n%s", errOut), msg...))
	}
}

// AssertErrorContains asserts that stderr contains expected.
func (c *ConsoleIntegrationTest) AssertErrorContains(expected string, msg ...string) {
	c.t.Helper()
	errOut := c.ErrorOutput()
	if !strings.Contains(errOut, expected) {
		c.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that '%s' is in error output.\nactual result:\n%s", expected, errOut), msg...))
	}
}

// AssertErrorRegExp asserts that stderr matches regular expression pattern.
func (c *ConsoleIntegrationTest) AssertErrorRegExp(pattern string, msg ...string) {
	c.t.Helper()
	re, err := compileCakeRegExp(pattern)
	if err != nil {
		c.t.Errorf("Invalid regexp %q: %v", pattern, err)
		return
	}
	errOut := c.ErrorOutput()
	if !re.MatchString(errOut) {
		c.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that `%s` PCRE pattern found in error output.\nactual result:\n%s", pattern, errOut), msg...))
	}
}

// compileCakeRegExp compiles either a raw Go regexp or a PHP delimited pattern
// such as `/foo/i` or `#bar#s`.
func compileCakeRegExp(pattern string) (*regexp.Regexp, error) {
	if len(pattern) >= 2 {
		delim := pattern[0]
		if delim == '/' || delim == '#' || delim == '~' || delim == '!' {
			if last := strings.LastIndexByte(pattern[1:], delim); last >= 0 {
				body := pattern[1 : last+1]
				flags := pattern[last+2:]
				validFlags := true
				var goFlags strings.Builder
				for i := 0; i < len(flags); i++ {
					switch flags[i] {
					case 'i', 'm', 's':
						goFlags.WriteByte(flags[i])
					case 'u':
						// Go regexp is UTF-8 by default.
					default:
						validFlags = false
					}
				}
				if validFlags {
					if goFlags.Len() > 0 {
						body = "(?" + goFlags.String() + ")" + body
					}
					return regexp.Compile(body)
				}
			}
		}
	}
	return regexp.Compile(pattern)
}

func applyMockServices(ctx context.Context, container *core.Container, services map[string]any) {
	for id, concrete := range services {
		if def, err := container.Extend(ctx, id); err == nil {
			def.SetConcrete(concrete)
			continue
		}
		container.Add(id, concrete)
	}
}
