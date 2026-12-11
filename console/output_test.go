package console_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// colorOutput returns a ConsoleOutput in colour mode writing to a buffer.
func colorOutput() (*console.ConsoleOutput, *bytes.Buffer) {
	var buf bytes.Buffer
	out := console.NewConsoleOutput(&buf)
	out.SetOutputAs(console.Color)
	return out, &buf
}

// Ports: Console/ConsoleOutputTest::testNoColorEnvironmentVariable
//
// NO_COLOR is the convention for turning colour off; escape codes in a log
// file or a pipe are noise.
func TestNoColorEnvironmentVariable(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	if got := console.NewConsoleOutput(os.Stdout).OutputAs(); got != console.Plain {
		t.Errorf("OutputAs = %v, want Plain", got)
	}
	// A writer that is not a terminal is plain whatever the environment.
	if got := console.NewConsoleOutput(&bytes.Buffer{}).OutputAs(); got != console.Plain {
		t.Errorf("OutputAs on a buffer = %v, want Plain", got)
	}
}

// Ports: Console/ConsoleOutputTest::testWriteNoNewLine, Console/ConsoleOutputTest::testWriteNewLine, Console/ConsoleOutputTest::testWriteMultipleNewLines, Console/ConsoleOutputTest::testWriteArray
//
// Commands print with an exact number of line endings; a list of lines is
// one write.
func TestConsoleOutputWrite(t *testing.T) {
	cases := []struct {
		lines    []string
		newlines int
		want     string
	}{
		{[]string{"Some output"}, 0, "Some output"},
		{[]string{"Some output"}, 1, "Some output\n"},
		{[]string{"Some output"}, 4, "Some output\n\n\n\n"},
		{[]string{"Line", "Line", "Line"}, 1, "Line\nLine\nLine\n"},
	}
	for _, c := range cases {
		out, buf := colorOutput()
		n, err := out.WriteLines(c.lines, c.newlines)
		if err != nil || buf.String() != c.want || n != len(c.want) {
			t.Errorf("WriteLines(%q, %d) = %d, %v, wrote %q; want %q", c.lines, c.newlines, n, err, buf.String(), c.want)
		}
	}
}

// Ports: Console/ConsoleOutputTest::testStylesGet, Console/ConsoleOutputTest::testStylesAdding
//
// Commands define their own styles; a removed style is gone.
func TestConsoleOutputStyles(t *testing.T) {
	out, _ := colorOutput()
	if got := out.Style("error"); !reflect.DeepEqual(got, console.Style{Text: "red"}) {
		t.Errorf("Style(error) = %+v", got)
	}
	if got := out.Style("made_up_goop"); !got.IsZero() {
		t.Errorf("Style(made_up_goop) = %+v, want zero", got)
	}
	styles := out.Styles()
	if _, ok := styles["error"]; !ok {
		t.Error("error is missing")
	}
	if _, ok := styles["warning"]; !ok {
		t.Error("warning is missing")
	}

	out.SetStyle("test", console.Style{Text: "red", Background: "black"})
	if got := out.Style("test"); !reflect.DeepEqual(got, console.Style{Text: "red", Background: "black"}) {
		t.Errorf("Style(test) = %+v", got)
	}
	out.SetStyle("test", console.Style{})
	if got := out.Style("test"); !got.IsZero() {
		t.Errorf("removed style = %+v, want zero", got)
	}

	// Each output has its own styles.
	other, _ := colorOutput()
	out.SetStyle("mine", console.Style{Text: "blue"})
	if !other.Style("mine").IsZero() {
		t.Error("a style set on one output leaked into another")
	}
}

// Ports: Console/ConsoleOutputTest::testFormattingSimple, Console/ConsoleOutputTest::testFormattingNotEatingTags, Console/ConsoleOutputTest::testFormattingCustom, Console/ConsoleOutputTest::testFormattingMissingStyleName, Console/ConsoleOutputTest::testFormattingMultipleStylesName, Console/ConsoleOutputTest::testFormattingMultipleSameTags
//
// Style tags become ANSI escape codes on a terminal; text that only looks
// like a tag is left alone.
func TestConsoleOutputFormatting(t *testing.T) {
	cases := []struct{ in, want string }{
		{"<error>Error:</error> Something bad", "\033[31mError:\033[0m Something bad"},
		{"<red> Something bad", "<red> Something bad"},
		{"<annoying>Annoy:</annoying> Something bad", "\033[35;46;5;4mAnnoy:\033[0m Something bad"},
		{"<not_there>Error:</not_there> Something bad", "<not_there>Error:</not_there> Something bad"},
		{"<error>Bad</error> <warning>Warning</warning> Regular", "\033[31mBad\033[0m \033[33mWarning\033[0m Regular"},
		{"<error>Bad</error> <error>Warning</error> Regular", "\033[31mBad\033[0m \033[31mWarning\033[0m Regular"},
		// The closing tag matches in any case, and text spans lines.
		{"<error>a\nb</ERROR>", "\033[31ma\nb\033[0m"},
		// Tags inside a styled text are not styled again.
		{"<error>x <info>y</info></error>", "\033[31mx <info>y</info>\033[0m"},
		{"<", "<"},
		{"<error>never closed", "<error>never closed"},
	}
	for _, c := range cases {
		out, buf := colorOutput()
		out.SetStyle("annoying", console.Style{Text: "magenta", Background: "cyan", Options: []string{"blink", "underline"}})
		if _, err := out.Write(c.in, 0); err != nil {
			t.Fatal(err)
		}
		if buf.String() != c.want {
			t.Errorf("Write(%q) wrote %q, want %q", c.in, buf.String(), c.want)
		}
	}
}

// Ports: Console/ConsoleOutputTest::testSetOutputAsRaw, Console/ConsoleOutputTest::testSetOutputAsPlain, Console/ConsoleOutputTest::testSetOutputAsPlainSelectiveTagRemoval
//
// Raw output keeps tags for tools that parse them; plain output removes
// only the tags of known styles, so markup a command prints survives.
func TestConsoleOutputModes(t *testing.T) {
	out, buf := colorOutput()
	out.SetOutputAs(console.Raw)
	if _, err := out.Write("<error>Bad</error> Regular", 0); err != nil || buf.String() != "<error>Bad</error> Regular" {
		t.Errorf("raw wrote %q, %v", buf.String(), err)
	}

	out, buf = colorOutput()
	out.SetOutputAs(console.Plain)
	if out.OutputAs() != console.Plain {
		t.Errorf("OutputAs = %v", out.OutputAs())
	}
	if _, err := out.Write("<error>Bad</error> Regular", 0); err != nil || buf.String() != "Bad Regular" {
		t.Errorf("plain wrote %q, %v", buf.String(), err)
	}

	buf.Reset()
	in := "<error>Bad</error> Regular <b>Left</b> <i>behind</i> <name>"
	if _, err := out.Write(in, 0); err != nil || buf.String() != "Bad Regular <b>Left</b> <i>behind</i> <name>" {
		t.Errorf("plain wrote %q, %v", buf.String(), err)
	}

	defer func() {
		if recover() == nil {
			t.Error("SetOutputAs(42) did not panic")
		}
	}()
	out.SetOutputAs(console.OutputMode(42))
}

// Ports: Console/ConsoleOutputTest::testWorkingWithStub
//
// Command tests read what a command printed, line by line.
func TestStubOutput(t *testing.T) {
	out := consoletest.NewStubOutput()
	if _, err := out.Write("Test line 1.", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Write("Test line 2.", 1); err != nil {
		t.Fatal(err)
	}
	if got := out.Messages(); !reflect.DeepEqual(got, []string{"Test line 1.", "Test line 2."}) {
		t.Errorf("Messages = %q", got)
	}
	if got := out.Output(); got != "Test line 1.\nTest line 2." {
		t.Errorf("Output = %q", got)
	}
	if _, err := out.WriteLines([]string{"a", "b"}, 3); err != nil {
		t.Fatal(err)
	}
	if got := out.Messages()[2:]; !reflect.DeepEqual(got, []string{"a", "b", "", ""}) {
		t.Errorf("Messages after WriteLines = %q", got)
	}
	out.Clear()
	if len(out.Messages()) != 0 {
		t.Error("Clear left messages")
	}
}

// Ports: Console/ConsoleOutputTest::testWriteToClosedResourceIsNoOp
//
// Writing to a closed stream must not crash a command: it reports the error
// and that nothing was written.
func TestConsoleOutputClosedWriter(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	out := console.NewConsoleOutput(f)
	if n, err := out.Write("open", 0); n == 0 || err != nil {
		t.Fatalf("Write to open file = %d, %v", n, err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	n, err := out.Write("after-close", 0)
	if n != 0 || !errors.Is(err, os.ErrClosed) {
		t.Errorf("Write after close = %d, %v; want 0 and os.ErrClosed", n, err)
	}
}

// ConsoleInput reads answers line by line; the last line may lack its line
// ending, and the end of the input is io.EOF.
func TestConsoleInputReadLine(t *testing.T) {
	in := console.NewConsoleInput(strings.NewReader("yes\nno"))
	for _, want := range []string{"yes\n", "no"} {
		if got, err := in.ReadLine(); got != want || err != nil {
			t.Errorf("ReadLine = %q, %v; want %q", got, err, want)
		}
	}
	if got, err := in.ReadLine(); got != "" || !errors.Is(err, io.EOF) {
		t.Errorf("ReadLine at end = %q, %v; want io.EOF", got, err)
	}
}
