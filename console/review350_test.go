package console_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

type rev142App struct {
	cmds map[string]console.Command
}

func (a rev142App) Console(commands *console.CommandCollection) *console.CommandCollection {
	for name, cmd := range a.cmds {
		commands.Add(name, cmd)
	}
	return commands
}

type noopCmd struct {
	console.BaseCommand
	run func(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error)
}

func (c *noopCmd) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	if c.run != nil {
		return c.run(ctx, args, io)
	}
	return console.CodeSuccess, nil
}

// REV-142: runner treats command name "0" as empty (shows help).
func TestCommandRunnerZeroCommandShowsHelp(t *testing.T) {
	out := consoletest.NewStubOutput()
	errOut := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)
	runner := console.NewCommandRunner(rev142App{}, "cake")

	code, err := runner.Run(t.Context(), []string{"cake", "0"}, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("Run([cake, 0]) = %d, %v; want CodeSuccess, nil", code, err)
	}
	if len(errOut.Messages()) > 0 {
		t.Errorf("unexpected stderr: %v", errOut.Messages())
	}
	joined := strings.Join(out.Messages(), "\n")
	if !strings.Contains(joined, "Current Paths:") && !strings.Contains(joined, "Available Commands") && !strings.Contains(joined, "help") {
		t.Errorf("expected help output, got: %q", joined)
	}
}

// REV-142: answers are trimmed by PHP's trim set (space, \t, \n, \r, \0, \x0B),
// not strings.TrimSpace (so NUL is trimmed while \f and \u00A0 stay).
func TestConsoleIoAskTrimSet(t *testing.T) {
	out := consoletest.NewStubOutput()
	in := console.NewConsoleInput(strings.NewReader("\x00 \t\vhello\x00\r\n\fval\u00A0\n"))
	io := console.NewConsoleIo(out, out, in)

	got, err := io.Ask("first", "")
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello" {
		t.Errorf("Ask(NUL/space/vtab) = %q, want %q", got, "hello")
	}

	got, err = io.Ask("second", "")
	if err != nil {
		t.Fatal(err)
	}
	want := "\fval\u00A0"
	if got != want {
		t.Errorf("Ask(formfeed/NBSP) = %q, want %q", got, want)
	}
}

// REV-142: bundled short options (100k letters) and Color-mode unclosed tags
// (300k unclosed tags) both run in linear time.
func TestConsoleLinearComplexity(t *testing.T) {
	start := time.Now()
	p := console.NewOptionParser("perf", false).
		AddOption(console.OptionConfig{Name: "alpha", Short: "a", Boolean: true})
	bundle := "-" + strings.Repeat("a", 100_000)
	params, _, err := p.Parse([]string{bundle}, nil)
	if err != nil {
		t.Fatalf("100k short option bundle failed: %v", err)
	}
	if params["alpha"] != true {
		t.Fatalf("alpha = %v, want true", params["alpha"])
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("100k short option bundle took %v (expected linear time)", elapsed)
	}

	start = time.Now()
	var buf bytes.Buffer
	co := console.NewConsoleOutput(&buf)
	co.SetOutputAs(console.Color)
	// Mix repeated unclosed tags and a single closing tag at the end of a different name.
	unclosed := strings.Repeat("<info>", 300_000) + "</other>"
	styled := co.StyleText(unclosed)
	if styled != unclosed {
		t.Errorf("unclosed tags should remain unchanged (len %d vs %d)", len(styled), len(unclosed))
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("300k unclosed tags took %v (expected linear time)", elapsed)
	}
}

// REV-142: ReadLine caps line length and Overwrite with negative size does not panic.
func TestConsoleReadLineCapAndOverwriteNegativeSize(t *testing.T) {
	tooLong := strings.Repeat("a", console.MaxLineLength+10) + "\n"
	in := console.NewConsoleInput(strings.NewReader(tooLong))
	_, err := in.ReadLine()
	if !errors.Is(err, console.ErrConsole) {
		t.Fatalf("ReadLine past cap = %v, want error wrapping ErrConsole", err)
	}

	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, nil)
	io.Overwrite(0, -5, "safe")
	if got := out.Messages(); len(got) == 0 || !strings.Contains(strings.Join(got, ""), "safe") {
		t.Errorf("Overwrite(-5) output = %q", got)
	}
}

// REV-142: CommandRunner.Run returns CodeError when command succeeded but
// ConsoleIo.OutputError is set.
func TestCommandRunnerReturnsErrorOnOutputError(t *testing.T) {
	diskFull := errors.New("no space left on device")
	out := console.NewConsoleOutput(failingWriter{err: diskFull})
	errOut := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)

	cmd := &noopCmd{run: func(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
		io.Out("writing to full disk")
		return console.CodeSuccess, nil
	}}
	runner := console.NewCommandRunner(rev142App{cmds: map[string]console.Command{"write": cmd}}, "cake")
	code, err := runner.Run(t.Context(), []string{"cake", "write"}, io)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if code != console.CodeError {
		t.Errorf("Run code = %d, want CodeError (%d) when OutputError is set", code, console.CodeError)
	}
	if !errors.Is(io.OutputError(), diskFull) {
		t.Errorf("OutputError = %v, want %v", io.OutputError(), diskFull)
	}
}

// REV-142: ExecuteCommand with nil io reuses caller's ConsoleIo; RunCommand
// with nil io does not panic.
func TestExecuteCommandAndRunCommandNilIO(t *testing.T) {
	var childSawAnswer string
	var childLevel console.Level
	child := &noopCmd{run: func(_ context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
		childLevel = io.Level()
		ans, err := io.Ask("prompt", "def")
		if err != nil {
			return console.CodeError, err
		}
		childSawAnswer = ans
		io.Out("from-child")
		return console.CodeSuccess, nil
	}}

	parent := &noopCmd{}
	parent.run = func(ctx context.Context, _ *console.Arguments, _ *console.ConsoleIo) (int, error) {
		return parent.ExecuteCommand(ctx, child, nil, nil)
	}

	out := consoletest.NewStubOutput()
	in := console.NewConsoleInput(strings.NewReader("buffered-reply\n"))
	io := console.NewConsoleIo(out, out, in)
	io.SetLevel(console.Verbose)

	code, err := console.RunCommand(t.Context(), parent, nil, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("RunCommand(parent) = %d, %v", code, err)
	}
	if childSawAnswer != "buffered-reply" {
		t.Errorf("child saw answer %q, want buffered-reply (caller's stdin)", childSawAnswer)
	}
	if childLevel != console.Verbose {
		t.Errorf("child saw level %v, want Verbose (caller's level)", childLevel)
	}
	if !strings.Contains(strings.Join(out.Messages(), "\n"), "from-child") {
		t.Errorf("child output not written to caller's ConsoleIo: %v", out.Messages())
	}

	// RunCommand with nil io must not panic.
	code, err = console.RunCommand(t.Context(), &noopCmd{}, nil, nil)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("RunCommand(nil io) = %d, %v", code, err)
	}
}
