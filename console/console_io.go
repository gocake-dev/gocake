package console

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gocake-dev/gocake/cakelog"
)

// Exit codes of a command (CakePHP's CommandInterface constants).
const (
	CodeSuccess = 0
	CodeError   = 1
)

// Level is how much a ConsoleIo prints: a message is written when its level
// is at most the ConsoleIo's level.
type Level int

// The output levels, from least to most output.
const (
	Quiet Level = iota
	Normal
	Verbose
)

// StopError stops a command with an exit code. ConsoleIo.Abort returns one;
// the command runner turns it into the process's exit code. It is CakePHP's
// StopException and wraps ErrConsole.
type StopError struct {
	Message string
	Code    int
}

func (e *StopError) Error() string { return e.Message }

// Unwrap makes errors.Is(err, ErrConsole) hold.
func (e *StopError) Unwrap() error { return ErrConsole }

// ConsoleIo is a command's conversation with the person at the terminal:
// output on two streams filtered by level, questions read from the input,
// and files created with confirmation. It ports CakePHP's ConsoleIo and
// implements Prompter. A ConsoleIo is used by one command at a time and is
// not safe for concurrent use.
type ConsoleIo struct {
	out            Output
	err            Output
	in             Input
	helpers        *HelperRegistry
	level          Level
	lastWritten    int
	forceOverwrite bool
	interactive    bool
	writeErr       error
}

var _ Prompter = (*ConsoleIo)(nil)

// NewConsoleIo returns a ConsoleIo on out, err and in; a nil argument means
// standard output, standard error or standard input.
func NewConsoleIo(out, err Output, in Input) *ConsoleIo {
	if out == nil {
		out = NewConsoleOutput(os.Stdout)
	}
	if err == nil {
		err = NewConsoleOutput(os.Stderr)
	}
	if in == nil {
		in = NewConsoleInput(os.Stdin)
	}
	c := &ConsoleIo{out: out, err: err, in: in, level: Normal, interactive: true}
	c.helpers = NewHelperRegistry(c)
	return c
}

// Helpers returns the ConsoleIo's HelperRegistry, creating one with the
// built-in helpers if needed.
func (c *ConsoleIo) Helpers() *HelperRegistry {
	if c.helpers == nil {
		c.helpers = NewHelperRegistry(c)
	}
	return c.helpers
}

// Helper loads and returns the named console helper from the ConsoleIo's
// HelperRegistry, upper-casing the first character as CakePHP's ucfirst does.
func (c *ConsoleIo) Helper(name string, config ...map[string]any) (any, error) {
	if name != "" {
		r, size := utf8.DecodeRuneInString(name)
		name = string(unicode.ToUpper(r)) + name[size:]
	}
	return c.Helpers().Load(name, config...)
}

// SetLoggers connects or disconnects the default "stdout" and "stderr" console
// loggers on cakelog. When enable is false both loggers are dropped. When
// enable is true, if the application has not already configured a
// *cakelog.ConsoleLog engine, "stdout" (notice, info, debug) and "stderr"
// (emergency, alert, critical, error, warning) are registered.
func (c *ConsoleIo) SetLoggers(enable bool) {
	if !enable {
		cakelog.Drop("stdout")
		cakelog.Drop("stderr")
		return
	}
	c.SetLoggersForLevel(Verbose)
}

// SetLoggersForLevel connects the default "stdout" and "stderr" console loggers
// on cakelog according to verbosity level: Quiet skips "stdout", Normal logs
// notice and info to "stdout", and Verbose adds debug to "stdout". If any
// *cakelog.ConsoleLog engine is already configured, no default loggers are
// added.
func (c *ConsoleIo) SetLoggersForLevel(level Level) {
	cakelog.Drop("stdout")
	cakelog.Drop("stderr")
	for _, name := range cakelog.Configured() {
		if engine, err := cakelog.GetEngine(name); err == nil {
			if _, ok := engine.(*cakelog.ConsoleLog); ok {
				return
			}
		}
	}

	outLevels := []slog.Level{cakelog.LevelNotice, cakelog.LevelInfo}
	if level == Verbose {
		outLevels = append(outLevels, cakelog.LevelDebug)
	}
	if level != Quiet {
		stdout := cakelog.NewConsoleOutputLog(c.out, nil)
		_ = cakelog.SetConfig("stdout", cakelog.Config{
			Engine: stdout,
			Levels: outLevels,
		})
	}
	stderr := cakelog.NewConsoleOutputLog(c.err, nil)
	_ = cakelog.SetConfig("stderr", cakelog.Config{
		Engine: stderr,
		Levels: []slog.Level{
			cakelog.LevelEmergency,
			cakelog.LevelAlert,
			cakelog.LevelCritical,
			cakelog.LevelError,
			cakelog.LevelWarning,
		},
	})
}

// SetInteractive turns questions on or off. A ConsoleIo that is not
// interactive answers every question with its default.
func (c *ConsoleIo) SetInteractive(interactive bool) { c.interactive = interactive }

// Level returns the output level.
func (c *ConsoleIo) Level() Level { return c.level }

// SetLevel sets the output level.
func (c *ConsoleIo) SetLevel(level Level) { c.level = level }

// OutputError returns the first error met while writing to either stream.
// The output methods do not return write errors, like fmt.Println in a
// command-line program; a command that must know checks here.
func (c *ConsoleIo) OutputError() error { return c.writeErr }

func (c *ConsoleIo) write(o Output, lines []string, newlines int) int {
	if len(lines) == 0 {
		lines = []string{""}
	}
	n, err := o.WriteLines(lines, newlines)
	if err != nil && c.writeErr == nil {
		c.writeErr = err
	}
	return n
}

// Print writes lines, joined by line endings and followed by newlines line
// endings, to standard output when level is at most the ConsoleIo's level.
// It returns the number of bytes written, 0 when the level filtered it out.
func (c *ConsoleIo) Print(level Level, newlines int, lines ...string) int {
	if level > c.level {
		return 0
	}
	c.lastWritten = c.write(c.out, lines, newlines)
	return c.lastWritten
}

// Out writes lines at the normal level, followed by one line ending. With no
// lines it writes an empty line.
func (c *ConsoleIo) Out(lines ...string) int { return c.Print(Normal, 1, lines...) }

// Verbose writes lines only at the verbose level.
func (c *ConsoleIo) Verbose(lines ...string) int { return c.Print(Verbose, 1, lines...) }

// Quiet writes lines at every level, even quiet.
func (c *ConsoleIo) Quiet(lines ...string) int { return c.Print(Quiet, 1, lines...) }

// Info writes lines in the info style.
func (c *ConsoleIo) Info(lines ...string) int { return c.Print(Normal, 1, Tag("info", lines...)...) }

// Comment writes lines in the comment style.
func (c *ConsoleIo) Comment(lines ...string) int {
	return c.Print(Normal, 1, Tag("comment", lines...)...)
}

// Success writes lines in the success style.
func (c *ConsoleIo) Success(lines ...string) int {
	return c.Print(Normal, 1, Tag("success", lines...)...)
}

// PrintErr writes lines to standard error, followed by newlines line
// endings, whatever the level.
func (c *ConsoleIo) PrintErr(newlines int, lines ...string) int {
	return c.write(c.err, lines, newlines)
}

// Err writes lines to standard error, followed by one line ending.
func (c *ConsoleIo) Err(lines ...string) int { return c.PrintErr(1, lines...) }

// Warning writes lines to standard error in the warning style.
func (c *ConsoleIo) Warning(lines ...string) int { return c.PrintErr(1, Tag("warning", lines...)...) }

// Error writes lines to standard error in the error style.
func (c *ConsoleIo) Error(lines ...string) int { return c.PrintErr(1, Tag("error", lines...)...) }

// Abort writes message as an error and returns a *StopError with code, for
// the command to return: `return io.Abort("no such file", console.CodeError)`.
func (c *ConsoleIo) Abort(message string, code int) error {
	c.Error(message)
	return &StopError{Message: message, Code: code}
}

// Tag wraps each line in the style tag <style>line</style>.
func Tag(style string, lines ...string) []string {
	if len(lines) == 0 {
		lines = []string{""}
	}
	tagged := make([]string, len(lines))
	for i, line := range lines {
		tagged[i] = "<" + style + ">" + line + "</" + style + ">"
	}
	return tagged
}

// Overwrite replaces the last output on the current line with lines, by
// writing backspaces over size bytes (0: as many as were last written) and
// padding with spaces when the new text is shorter. It is meant for progress
// bars and other output that changes in place.
func (c *ConsoleIo) Overwrite(newlines, size int, lines ...string) {
	if size == 0 {
		size = c.lastWritten
	}
	if size < 0 {
		size = 0
	}
	c.Print(Normal, 0, strings.Repeat("\x08", size))
	newBytes := c.Print(Normal, 0, lines...)
	fill := size - newBytes
	if fill > 0 {
		c.Print(Normal, 0, strings.Repeat(" ", fill))
	}
	if newlines > 0 {
		c.Print(Normal, 0, c.Nl(newlines))
	}
	if fill > 0 {
		c.lastWritten = newBytes + fill
	}
}

// Nl returns n line endings.
func (c *ConsoleIo) Nl(n int) string { return strings.Repeat(LF, max(n, 0)) }

// Hr writes a horizontal rule of width dashes (79 when width is 0), with
// newlines empty line endings before and after it.
func (c *ConsoleIo) Hr(newlines, width int) {
	if width <= 0 {
		width = 79
	}
	c.Print(Normal, newlines, "")
	c.Print(Normal, 1, strings.Repeat("-", width))
	c.Print(Normal, newlines, "")
}

// Ask asks a question and returns the answer without surrounding white
// space. An empty answer, or the end of the input, gives def ("" for no
// default). When the ConsoleIo is not interactive, it returns def at once.
func (c *ConsoleIo) Ask(prompt, def string) (string, error) {
	answer, _, err := c.input(prompt, "", def)
	return answer, err
}

// AskChoice asks a question until the answer is one of choices, compared as
// typed, lower-cased or upper-cased, and returns the answer as typed. An
// empty answer gives def when def is not "". When no valid answer can come
// (the input has ended or the ConsoleIo is not interactive and def is not a
// choice), it returns an error.
func (c *ConsoleIo) AskChoice(prompt string, choices []string, def string) (string, error) {
	printOptions := "(" + strings.Join(choices, "/") + ")"
	valid := make([]string, 0, 3*len(choices))
	for _, choice := range choices {
		valid = append(valid, asciiLower(choice), asciiUpper(choice), choice)
	}
	for {
		answer, ended, err := c.input(prompt, printOptions, def)
		if err != nil {
			return "", err
		}
		if answer != "" && slices.Contains(valid, answer) {
			return answer, nil
		}
		if ended || !c.interactive {
			return "", fmt.Errorf("%w: no valid answer to %q among %s: %w", ErrConsole, prompt, printOptions, io.EOF)
		}
	}
}

// input asks prompt and reads one answer; ended reports the end of input.
func (c *ConsoleIo) input(prompt, options, def string) (answer string, ended bool, err error) {
	if !c.interactive {
		return def, false, nil
	}
	optionsText := ""
	if options != "" {
		optionsText = " " + options + " "
	}
	defaultText := ""
	if def != "" {
		defaultText = "[" + def + "] "
	}
	c.write(c.out, []string{"<question>" + prompt + "</question>" + optionsText + "\n" + defaultText + "> "}, 0)
	line, err := c.in.ReadLine()
	if errors.Is(err, io.EOF) {
		ended, err = true, nil
	}
	if err != nil {
		return "", false, err
	}
	answer = strings.Trim(line, " \t\n\r\x00\v")
	if def != "" && answer == "" {
		return def, ended, nil
	}
	return answer, ended, nil
}

// SetOutputAs sets the output mode of standard output.
func (c *ConsoleIo) SetOutputAs(mode OutputMode) { c.out.SetOutputAs(mode) }

// Styles returns the styles of standard output.
func (c *ConsoleIo) Styles() map[string]Style { return c.out.Styles() }

// Style returns a style of standard output.
func (c *ConsoleIo) Style(name string) Style { return c.out.Style(name) }

// SetStyle defines a style on both streams (in CakePHP styles are shared by
// all outputs); the zero Style removes it.
func (c *ConsoleIo) SetStyle(name string, style Style) {
	c.out.SetStyle(name, style)
	c.err.SetStyle(name, style)
}

// CreateFile writes contents to path, creating its directory. When the file
// exists and neither forceOverwrite nor an earlier "a" (overwrite all) answer
// allows it, it asks whether to overwrite: "n" skips the file, "q" stops the
// command with a *StopError. It reports whether the file was written; a file
// that cannot be written is an error (wrapping ErrConsole and the cause),
// so the command fails instead of carrying on with a file missing.
func (c *ConsoleIo) CreateFile(path, contents string, forceOverwrite bool) (bool, error) {
	c.Out()
	forceOverwrite = forceOverwrite || c.forceOverwrite
	if _, statErr := os.Stat(path); statErr == nil && !forceOverwrite {
		c.Warning("File `" + path + "` exists")
		key, err := c.AskChoice("Do you want to overwrite?", []string{"y", "n", "a", "q"}, "n")
		if err != nil {
			return false, err
		}
		key = asciiLower(key)
		if key == "q" {
			c.PrintErr(2, Tag("error", "Quitting.")...)
			return false, &StopError{Message: "Not creating file. Quitting.", Code: CodeError}
		}
		if key == "a" {
			c.forceOverwrite = true
			key = "y"
		}
		if key != "y" {
			c.Print(Normal, 2, "Skip `"+path+"`")
			return false, nil
		}
	} else {
		c.Out("Creating file " + path)
	}
	if err := writeFile(path, contents); err != nil {
		return false, fmt.Errorf("%w: could not write to `%s`: %w", ErrConsole, path, err)
	}
	c.Out("<success>Wrote</success> `" + path + "`")
	return true, nil
}

// writeFile creates path's directory and writes the file. Generated files
// get the permissions the user's umask allows, as CakePHP's do.
func writeFile(path, contents string) error {
	dir := filepath.Dir(path)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o777); err != nil { //nolint:gosec // generated code directories follow the user's umask, like CakePHP's mkdir(0777 ^ umask())
			return fmt.Errorf("create directory: %w", err)
		}
	}
	if err := os.WriteFile(path, []byte(contents), 0o666); err != nil { //nolint:gosec // generated files follow the user's umask, like CakePHP's
		return fmt.Errorf("write file: %w", err)
	}
	return nil
}

// asciiLower is PHP 8's strtolower: ASCII letters only.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// asciiUpper is PHP 8's strtoupper: ASCII letters only.
func asciiUpper(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r - 'a' + 'A'
		}
		return r
	}, s)
}
