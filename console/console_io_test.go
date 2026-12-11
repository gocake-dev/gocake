package console_test

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// call is one WriteLines call seen by a recorder.
type call struct {
	Lines    []string
	Newlines int
}

// recorder is an Output that records each call, like the mocks of
// CakePHP's ConsoleIoTest. It reports as written the length of the text
// without its tags and line endings, which is what those mocks return.
type recorder struct {
	*console.ConsoleOutput
	calls []call
}

func newRecorder() *recorder {
	out := console.NewConsoleOutput(io.Discard)
	out.SetOutputAs(console.Plain)
	return &recorder{ConsoleOutput: out}
}

func (r *recorder) WriteLines(lines []string, newlines int) (int, error) {
	r.calls = append(r.calls, call{Lines: append([]string(nil), lines...), Newlines: newlines})
	text := ""
	for i, line := range lines {
		if i > 0 {
			text += console.LF
		}
		text += line
	}
	return len(r.StyleText(text)), nil
}

func newIo(replies ...string) (*console.ConsoleIo, *recorder, *recorder) {
	out, errOut := newRecorder(), newRecorder()
	return console.NewConsoleIo(out, errOut, consoletest.NewStubInput(replies...)), out, errOut
}

func wantCalls(t *testing.T, name string, got []call, want ...call) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: calls = %+v, want %+v", name, got, want)
	}
}

// Ports: Console/ConsoleIoTest::testAskChoices, Console/ConsoleIoTest::testAskChoicesInsensitive
//
// A choice is accepted as typed, lower-cased or upper-cased, and returned as
// typed.
func TestAskChoice(t *testing.T) {
	for _, choices := range [][]string{{"y", "n"}, {"y"}} {
		for _, reply := range []string{"y", "Y"} {
			c, _, _ := newIo(reply)
			got, err := c.AskChoice("Just a test?", choices, "")
			if err != nil || got != reply {
				t.Errorf("AskChoice(%q) answering %q = %q, %v", choices, reply, got, err)
			}
		}
	}

	// An invalid answer asks again.
	c, out, _ := newIo("purple", " red \n")
	got, err := c.AskChoice("Colour?", []string{"red", "blue"}, "")
	if err != nil || got != "red" {
		t.Errorf("AskChoice after an invalid answer = %q, %v", got, err)
	}
	prompt := call{Lines: []string{"<question>Colour?</question> (red/blue) \n> "}}
	wantCalls(t, "AskChoice", out.calls, prompt, prompt)

	// When the input ends without a valid answer, asking again cannot help.
	c = console.NewConsoleIo(newRecorder(), newRecorder(), console.NewConsoleInput(eofReader{}))
	if _, err := c.AskChoice("Colour?", []string{"red"}, ""); !errors.Is(err, io.EOF) || !errors.Is(err, console.ErrConsole) {
		t.Errorf("AskChoice at end of input: err = %v, want io.EOF and ErrConsole", err)
	}
	// Neither can a ConsoleIo that is not interactive and has no valid default.
	c.SetInteractive(false)
	if _, err := c.AskChoice("Colour?", []string{"red"}, "green"); !errors.Is(err, console.ErrConsole) {
		t.Errorf("AskChoice not interactive with an invalid default: err = %v", err)
	}
	if got, err := c.AskChoice("Colour?", []string{"red"}, "red"); got != "red" || err != nil {
		t.Errorf("AskChoice not interactive = %q, %v; want the default", got, err)
	}
}

type eofReader struct{}

func (eofReader) Read([]byte) (int, error) { return 0, io.EOF }

// Ports: Console/ConsoleIoTest::testAsk, Console/ConsoleIoTest::testAskDefaultValue
//
// A question shows its default; an empty answer takes it.
func TestAsk(t *testing.T) {
	c, out, _ := newIo("y")
	if got, err := c.Ask("Just a test?", ""); got != "y" || err != nil {
		t.Errorf("Ask = %q, %v", got, err)
	}
	wantCalls(t, "Ask", out.calls, call{Lines: []string{"<question>Just a test?</question>\n> "}})

	c, out, _ = newIo("")
	if got, err := c.Ask("Just a test?", "n"); got != "n" || err != nil {
		t.Errorf("Ask with default = %q, %v", got, err)
	}
	wantCalls(t, "Ask with default", out.calls, call{Lines: []string{"<question>Just a test?</question>\n[n] > "}})

	// Running out of stub replies is an error, not an empty answer.
	c, _, _ = newIo()
	if _, err := c.Ask("Again?", ""); !errors.Is(err, consoletest.ErrMissingInput) {
		t.Errorf("Ask without replies: err = %v", err)
	}
	// The end of real input is an empty answer.
	c = console.NewConsoleIo(newRecorder(), newRecorder(), console.NewConsoleInput(eofReader{}))
	if got, err := c.Ask("Name?", "anon"); got != "anon" || err != nil {
		t.Errorf("Ask at end of input = %q, %v", got, err)
	}
	// Not interactive: the default, without asking.
	c, out, _ = newIo()
	c.SetInteractive(false)
	if got, err := c.Ask("Name?", "anon"); got != "anon" || err != nil || len(out.calls) != 0 {
		t.Errorf("Ask not interactive = %q, %v, %d writes", got, err, len(out.calls))
	}
}

// Ports: Console/ConsoleIoTest::testOut, Console/ConsoleIoTest::testErr
//
// Out and Err write to their own streams with the given line endings.
func TestOutAndErr(t *testing.T) {
	c, out, errOut := newIo()
	c.Out("Just a test")
	c.Out("Just", "a", "test")
	c.Print(console.Normal, 2, "Just", "a", "test")
	c.Out()
	wantCalls(t, "Out", out.calls,
		call{[]string{"Just a test"}, 1},
		call{[]string{"Just", "a", "test"}, 1},
		call{[]string{"Just", "a", "test"}, 2},
		call{[]string{""}, 1})

	c.Err("Just a test")
	c.Err("Just", "a", "test")
	c.PrintErr(2, "Just", "a", "test")
	c.Err("")
	wantCalls(t, "Err", errOut.calls,
		call{[]string{"Just a test"}, 1},
		call{[]string{"Just", "a", "test"}, 1},
		call{[]string{"Just", "a", "test"}, 2},
		call{[]string{""}, 1})
	if len(out.calls) != 4 {
		t.Errorf("Err wrote to standard output")
	}
}

// Ports: Console/ConsoleIoTest::testVerboseOut, Console/ConsoleIoTest::testVerboseOutput, Console/ConsoleIoTest::testQuietOutput
//
// --verbose and --quiet decide which messages a user sees.
func TestOutputLevels(t *testing.T) {
	c, out, _ := newIo()
	c.SetLevel(console.Verbose)
	c.Print(console.Verbose, 1, "Verbose")
	c.Print(console.Normal, 1, "Normal")
	c.Print(console.Quiet, 1, "Quiet")
	c.Verbose("Verbose")
	c.Out("Out")
	c.Quiet("Quiet")
	wantCalls(t, "verbose level", out.calls,
		call{[]string{"Verbose"}, 1}, call{[]string{"Normal"}, 1}, call{[]string{"Quiet"}, 1},
		call{[]string{"Verbose"}, 1}, call{[]string{"Out"}, 1}, call{[]string{"Quiet"}, 1})

	c, out, _ = newIo()
	c.SetLevel(console.Quiet)
	if c.Level() != console.Quiet {
		t.Errorf("Level = %v", c.Level())
	}
	if n := c.Print(console.Verbose, 1, "Verbose"); n != 0 {
		t.Errorf("filtered Print = %d", n)
	}
	c.Print(console.Normal, 1, "Normal")
	c.Print(console.Quiet, 1, "Quiet")
	c.Verbose("Verbose")
	c.Quiet("Quiet")
	wantCalls(t, "quiet level", out.calls, call{[]string{"Quiet"}, 1}, call{[]string{"Quiet"}, 1})
}

// Ports: Console/ConsoleIoTest::testAbort, Console/ConsoleIoTest::testAbortCustomCode
//
// Abort prints the reason and stops the command with an exit code.
func TestAbort(t *testing.T) {
	for _, code := range []int{console.CodeError, 99} {
		c, _, errOut := newIo()
		err := c.Abort("Some error", code)
		var stop *console.StopError
		if !errors.As(err, &stop) || stop.Code != code || err.Error() != "Some error" || !errors.Is(err, console.ErrConsole) {
			t.Errorf("Abort(%d) = %#v", code, err)
		}
		wantCalls(t, "Abort", errOut.calls, call{[]string{"<error>Some error</error>"}, 1})
	}
}

// Ports: Console/ConsoleIoTest::testNl, Console/ConsoleIoTest::testHr
//
// Commands lay out their output with blank lines and rules.
func TestNlAndHr(t *testing.T) {
	c, out, _ := newIo()
	if c.Nl(1) != "\n" || c.Nl(2) != "\n\n" {
		t.Errorf("Nl = %q, %q", c.Nl(1), c.Nl(2))
	}
	bar := "-------------------------------------------------------------------------------"
	for _, newlines := range []int{0, 2} {
		out.calls = nil
		c.Hr(newlines, 0)
		wantCalls(t, "Hr", out.calls, call{[]string{""}, newlines}, call{[]string{bar}, 1}, call{[]string{""}, newlines})
	}
}

// Ports: Console/ConsoleIoTest::testOverwrite, Console/ConsoleIoTest::testOverwriteWithShorterContent, Console/ConsoleIoTest::testOverwriteWithLongerContent
//
// Progress output replaces itself in place; shorter text is padded so no
// trace of the longer one remains.
func TestOverwrite(t *testing.T) {
	c, out, _ := newIo()
	c.Print(console.Normal, 0, "Some <info>text</info> I want to overwrite")
	c.Overwrite(1, 0, "Less text")
	n := len("Some text I want to overwrite")
	wantCalls(t, "Overwrite", out.calls,
		call{[]string{"Some <info>text</info> I want to overwrite"}, 0},
		call{[]string{repeat("\x08", n)}, 0},
		call{[]string{"Less text"}, 0},
		call{[]string{repeat(" ", n-9)}, 0},
		call{[]string{"\n"}, 0})

	c, out, _ = newIo()
	c.Out("12345")
	c.Overwrite(0, 0, "123")
	c.Overwrite(0, 0, "12")
	wantCalls(t, "shorter", out.calls,
		call{[]string{"12345"}, 1},
		call{[]string{repeat("\x08", 5)}, 0}, call{[]string{"123"}, 0}, call{[]string{"  "}, 0},
		call{[]string{repeat("\x08", 5)}, 0}, call{[]string{"12"}, 0}, call{[]string{"   "}, 0})

	c, out, _ = newIo()
	c.Out("1")
	c.Overwrite(0, 0, "123")
	c.Overwrite(0, 0, "12345")
	wantCalls(t, "longer", out.calls,
		call{[]string{"1"}, 1},
		call{[]string{"\x08"}, 0}, call{[]string{"123"}, 0},
		call{[]string{"\x08\x08\x08"}, 0}, call{[]string{"12345"}, 0})
}

func repeat(s string, n int) string {
	out := ""
	for range n {
		out += s
	}
	return out
}

// Ports: Console/ConsoleIoTest::testSetStyle, Console/ConsoleIoTest::testGetStyle, Console/ConsoleIoTest::testStyles
//
// A command's styles apply to what it prints on both streams.
func TestConsoleIoStyles(t *testing.T) {
	c, out, errOut := newIo()
	style := console.Style{Text: "green", Options: []string{"bold"}}
	c.SetStyle("name", style)
	if !reflect.DeepEqual(c.Style("name"), style) || !reflect.DeepEqual(out.Style("name"), style) || !reflect.DeepEqual(errOut.Style("name"), style) {
		t.Errorf("SetStyle did not reach both streams")
	}
	if !reflect.DeepEqual(c.Styles(), out.Styles()) {
		t.Errorf("Styles differ from the output's")
	}
	c.SetOutputAs(console.Raw)
	if out.OutputAs() != console.Raw {
		t.Errorf("SetOutputAs did not reach standard output")
	}
}

// Ports: Console/ConsoleIoTest::testOutHelpers, Console/ConsoleIoTest::testErrHelpers
//
// The styled helpers wrap every line in their style's tag, on the right
// stream.
func TestStyledHelpers(t *testing.T) {
	c, out, errOut := newIo()
	outHelpers := map[string]func(...string) int{"info": c.Info, "success": c.Success, "comment": c.Comment}
	for style, helper := range outHelpers {
		out.calls = nil
		helper("Just a test")
		helper("Just", "a test")
		wantCalls(t, style, out.calls,
			call{[]string{"<" + style + ">Just a test</" + style + ">"}, 1},
			call{[]string{"<" + style + ">Just</" + style + ">", "<" + style + ">a test</" + style + ">"}, 1})
	}
	errHelpers := map[string]func(...string) int{"warning": c.Warning, "error": c.Error}
	for style, helper := range errHelpers {
		errOut.calls = nil
		helper("Just a test")
		helper("Just", "a test")
		wantCalls(t, style, errOut.calls,
			call{[]string{"<" + style + ">Just a test</" + style + ">"}, 1},
			call{[]string{"<" + style + ">Just</" + style + ">", "<" + style + ">a test</" + style + ">"}, 1})
	}
}

// Ports: Console/ConsoleIoTest::testCreateFileSuccess, Console/ConsoleIoTest::testCreateFileEmptySuccess, Console/ConsoleIoTest::testCreateFileDirectoryCreation
//
// Code generators write files, creating directories as needed.
func TestCreateFile(t *testing.T) {
	dir := t.TempDir()
	cases := []struct{ path, contents string }{
		{filepath.Join(dir, "file1.go"), "some content"},
		{filepath.Join(dir, "file_empty.go"), ""},
		{filepath.Join(dir, "shell_test", "deeper", "create.txt"), "some content"},
	}
	for _, tc := range cases {
		c, _, errOut := newIo()
		ok, err := c.CreateFile(tc.path, tc.contents, false)
		if !ok || err != nil {
			t.Errorf("CreateFile(%s) = %v, %v", tc.path, ok, err)
		}
		assertFile(t, tc.path, tc.contents)
		if len(errOut.calls) != 0 {
			t.Errorf("CreateFile wrote to standard error: %+v", errOut.calls)
		}
	}
}

func assertFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Errorf("%s = %q, %v; want %q", path, got, err, want)
	}
}

// Ports: Console/ConsoleIoTest::testCreateFilePermissionsError
//
// A file that cannot be written is an error carrying its real cause (CakePHP
// prints "Permission denied" whatever the cause and returns false; gocake
// returns the error so the command fails, see specs/console.md).
func TestCreateFilePermissionsError(t *testing.T) {
	// A file where the directory should be.
	dir := filepath.Join(t.TempDir(), "shell_test")
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "no_perms")
	c, _, errOut := newIo()
	ok, err := c.CreateFile(file, "testing", false)
	if ok || !errors.Is(err, console.ErrConsole) || !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("CreateFile = %v, %v; want false and ENOTDIR", ok, err)
	}
	if err != nil && (!strings.Contains(err.Error(), "could not write to `"+file+"`") || strings.Contains(err.Error(), "Permission denied")) {
		t.Errorf("error %q", err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("file was created")
	}
	if len(errOut.calls) != 0 {
		t.Errorf("CreateFile printed the error as well: %+v", errOut.calls)
	}

	// A read-only directory, as in CakePHP's test.
	ro := filepath.Join(t.TempDir(), "ro")
	if err := os.Mkdir(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	if os.Geteuid() != 0 {
		file = filepath.Join(ro, "no_perms")
		if ok, err := c.CreateFile(file, "testing", false); ok || !errors.Is(err, fs.ErrPermission) {
			t.Errorf("CreateFile in a read-only directory = %v, %v; want false and a permission error", ok, err)
		}
		if _, err := os.Stat(file); err == nil {
			t.Error("file was created in a read-only directory")
		}
	}
}

// Ports: Console/ConsoleIoTest::testCreateFileOverwriteQuit, Console/ConsoleIoTest::testCreateFileOverwriteNo, Console/ConsoleIoTest::testCreateFileOverwriteParam, Console/ConsoleIoTest::testCreateFileOverwriteAll
//
// An existing file is overwritten only when the user agrees, or the command
// forces it; "a" agrees for the rest of the command, "q" stops it.
func TestCreateFileOverwrite(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file1.go")
	reset := func() {
		if err := os.WriteFile(file, []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	reset()
	c, _, _ := newIo("q")
	ok, err := c.CreateFile(file, "some content", false)
	var stop *console.StopError
	if ok || !errors.As(err, &stop) || stop.Message != "Not creating file. Quitting." {
		t.Errorf("answering q = %v, %v", ok, err)
	}
	assertFile(t, file, "original")

	c, out, _ := newIo("n")
	if ok, err := c.CreateFile(file, "new content", false); ok || err != nil {
		t.Errorf("answering n = %v, %v", ok, err)
	}
	assertFile(t, file, "original")
	wantCalls(t, "n", out.calls,
		call{[]string{""}, 1},
		call{[]string{"<question>Do you want to overwrite?</question> (y/n/a/q) \n[n] > "}, 0},
		call{[]string{"Skip `" + file + "`"}, 2})

	c, _, _ = newIo()
	if ok, err := c.CreateFile(file, "new content", true); !ok || err != nil {
		t.Errorf("forced = %v, %v", ok, err)
	}
	assertFile(t, file, "new content")

	reset()
	c, _, _ = newIo("a")
	for _, contents := range []string{"new content", "newer content", "newest content"} {
		if ok, err := c.CreateFile(file, contents, false); !ok || err != nil {
			t.Errorf("after a: %v, %v", ok, err)
		}
		assertFile(t, file, contents)
	}
}
