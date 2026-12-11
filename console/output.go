package console

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strconv"
	"strings"
)

// LF is the line ending ConsoleOutput writes (PHP_EOL on Unix).
const LF = "\n"

// OutputMode says how ConsoleOutput treats the style tags in a message.
type OutputMode int

const (
	// Raw writes messages as they are, tags included.
	Raw OutputMode = iota
	// Plain removes the tags of known styles.
	Plain
	// Color turns the tags of known styles into ANSI escape sequences.
	Color
)

// Style is a named text style, used in messages as <name>text</name>.
// Text and Background are colour names (black, red, green, yellow, blue,
// magenta, cyan, white); Options are bold, underline, blink and reverse, in
// the order their escape codes are written. The zero Style is no style.
type Style struct {
	Text       string
	Background string
	Options    []string
}

// IsZero reports whether s defines nothing.
func (s Style) IsZero() bool {
	return s.Text == "" && s.Background == "" && len(s.Options) == 0
}

var foregroundColors = map[string]int{
	"black": 30, "red": 31, "green": 32, "yellow": 33,
	"blue": 34, "magenta": 35, "cyan": 36, "white": 37,
}

var backgroundColors = map[string]int{
	"black": 40, "red": 41, "green": 42, "yellow": 43,
	"blue": 44, "magenta": 45, "cyan": 46, "white": 47,
}

var styleOptions = map[string]int{"bold": 1, "underline": 4, "blink": 5, "reverse": 7}

// DefaultStyles returns the styles every ConsoleOutput starts with.
func DefaultStyles() map[string]Style {
	return map[string]Style{
		"emergency":  {Text: "red"},
		"alert":      {Text: "red"},
		"critical":   {Text: "red"},
		"error":      {Text: "red"},
		"error.bg":   {Background: "red", Text: "black"},
		"warning":    {Text: "yellow"},
		"warning.bg": {Background: "yellow", Text: "black"},
		"info":       {Text: "cyan"},
		"info.bg":    {Background: "white", Text: "cyan"},
		"debug":      {Text: "yellow"},
		"success":    {Text: "green"},
		"success.bg": {Background: "green", Text: "black"},
		"notice":     {Text: "cyan"},
		"notice.bg":  {Background: "cyan", Text: "black"},
		"comment":    {Text: "blue"},
		"question":   {Text: "magenta"},
	}
}

// Output is where a ConsoleIo writes: a *ConsoleOutput, or the stub of
// package consoletest that records messages.
type Output interface {
	// WriteLines writes lines joined by LF, followed by newlines line
	// endings, and returns the number of bytes written.
	WriteLines(lines []string, newlines int) (int, error)
	Style(name string) Style
	SetStyle(name string, style Style)
	Styles() map[string]Style
	OutputAs() OutputMode
	SetOutputAs(mode OutputMode)
}

// ConsoleOutput writes messages to a stream, styling the tags in them. It
// ports CakePHP's ConsoleOutput. Unlike CakePHP, whose styles are shared by
// every instance, each ConsoleOutput has its own styles.
type ConsoleOutput struct {
	w      io.Writer
	mode   OutputMode
	styles map[string]Style
}

// NewConsoleOutput writes to w. Output is in colour when w is a terminal and
// the NO_COLOR environment variable is not set, and plain otherwise.
func NewConsoleOutput(w io.Writer) *ConsoleOutput {
	mode := Plain
	if _, noColor := os.LookupEnv("NO_COLOR"); !noColor && isTerminal(w) {
		mode = Color
	}
	return &ConsoleOutput{w: w, mode: mode, styles: DefaultStyles()}
}

// isTerminal reports whether w is a character device such as a terminal.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// Write writes message followed by newlines line endings, styled according
// to the output mode, and returns the number of bytes written.
func (o *ConsoleOutput) Write(message string, newlines int) (int, error) {
	return o.write(o.StyleText(message + strings.Repeat(LF, max(newlines, 0))))
}

// WriteLines writes lines joined by LF, like Write.
func (o *ConsoleOutput) WriteLines(lines []string, newlines int) (int, error) {
	return o.Write(strings.Join(lines, LF), newlines)
}

func (o *ConsoleOutput) write(s string) (int, error) {
	if o.w == nil {
		return 0, nil
	}
	n, err := io.WriteString(o.w, s)
	if err != nil {
		return n, fmt.Errorf("console output: %w", err)
	}
	return n, nil
}

// StyleText applies the output mode to text: in colour mode the tags of
// known styles become escape sequences, in plain mode they are removed, in
// raw mode the text is unchanged. Unknown tags are left as they are.
func (o *ConsoleOutput) StyleText(text string) string {
	switch o.mode {
	case Raw:
		return text
	case Color:
		return o.colorize(text)
	}
	return o.stripTags(text)
}

// colorize replaces each <tag>text</tag> with the escape sequence of the
// tag's style. It follows CakePHP's pattern
// /<(?P<tag>[a-z0-9-_.]+)>(?P<text>.*?)<\/(\1)>/ims: the closing tag is the
// nearest one with the same name in any case, and the text in between is
// not styled again.
func (o *ConsoleOutput) colorize(text string) string {
	if !strings.Contains(text, "</") {
		return text
	}
	// Pre-index all closing tags </tag> in one linear pass so unclosed opening
	// tags never rescan the rest of text (O(n) total).
	closers := indexClosingTags(text)
	if len(closers) == 0 {
		return text
	}
	var b strings.Builder
	i := 0
	for i < len(text) {
		lt := strings.IndexByte(text[i:], '<')
		if lt < 0 {
			break
		}
		start := i + lt
		tag, inner, end, ok := matchTagIndexed(text, start, closers)
		if !ok {
			b.WriteString(text[i : start+1])
			i = start + 1
			continue
		}
		b.WriteString(text[i:start])
		b.WriteString(o.replaceTag(tag, inner, text[start:end]))
		i = end
	}
	b.WriteString(text[i:])
	return b.String()
}

// indexClosingTags scans text once and maps each lowercased closing tag name
// to its sorted byte offsets of "</tag>".
func indexClosingTags(text string) map[string][]int {
	var closers map[string][]int
	for pos := 0; pos < len(text); {
		rel := strings.Index(text[pos:], "</")
		if rel < 0 {
			break
		}
		at := pos + rel
		j := at + 2
		for j < len(text) && isTagByte(text[j]) {
			j++
		}
		if j > at+2 && j < len(text) && text[j] == '>' {
			key := asciiLower(text[at+2 : j])
			if closers == nil {
				closers = map[string][]int{}
			}
			closers[key] = append(closers[key], at)
			pos = j + 1
		} else {
			pos = at + 2
		}
	}
	return closers
}

// matchTagIndexed matches <tag>inner</tag> at text[start:] using the
// pre-indexed closing tag positions, advancing each tag's slice monotonically.
func matchTagIndexed(text string, start int, closers map[string][]int) (tag, inner string, end int, ok bool) {
	j := start + 1
	for j < len(text) && isTagByte(text[j]) {
		j++
	}
	if j == start+1 || j >= len(text) || text[j] != '>' {
		return "", "", 0, false
	}
	tag = text[start+1 : j]
	body := j + 1
	key := asciiLower(tag)
	positions := closers[key]
	for len(positions) > 0 && positions[0] < body {
		positions = positions[1:]
	}
	closers[key] = positions
	if len(positions) == 0 {
		return "", "", 0, false
	}
	k := positions[0]
	return tag, text[body:k], k + len(tag) + 3, true
}

func isTagByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		c == '-' || c == '_' || c == '.'
}

func (o *ConsoleOutput) replaceTag(tag, inner, whole string) string {
	style := o.Style(tag)
	if style.IsZero() {
		return whole
	}
	var codes []string
	if c, ok := foregroundColors[style.Text]; ok {
		codes = append(codes, strconv.Itoa(c))
	}
	if c, ok := backgroundColors[style.Background]; ok {
		codes = append(codes, strconv.Itoa(c))
	}
	for _, opt := range style.Options {
		if c, ok := styleOptions[opt]; ok {
			codes = append(codes, strconv.Itoa(c))
		}
	}
	return "\033[" + strings.Join(codes, ";") + "m" + inner + "\033[0m"
}

// stripTags removes the opening and closing tags of known styles.
func (o *ConsoleOutput) stripTags(text string) string {
	var b strings.Builder
	i := 0
	for i < len(text) {
		lt := strings.IndexByte(text[i:], '<')
		if lt < 0 {
			break
		}
		start := i + lt
		b.WriteString(text[i:start])
		name := start + 1
		if name < len(text) && text[name] == '/' {
			name++
		}
		gt := strings.IndexByte(text[name:], '>')
		if gt >= 0 {
			if _, known := o.styles[text[name:name+gt]]; known {
				i = name + gt + 1
				continue
			}
		}
		b.WriteByte('<')
		i = start + 1
	}
	b.WriteString(text[i:])
	return b.String()
}

// Style returns the named style, or the zero Style when there is none.
func (o *ConsoleOutput) Style(name string) Style {
	return o.styles[name]
}

// SetStyle defines the named style; the zero Style removes it.
func (o *ConsoleOutput) SetStyle(name string, style Style) {
	if style.IsZero() {
		delete(o.styles, name)
		return
	}
	o.styles[name] = style
}

// Styles returns a copy of the defined styles.
func (o *ConsoleOutput) Styles() map[string]Style {
	return maps.Clone(o.styles)
}

// OutputAs returns the output mode.
func (o *ConsoleOutput) OutputAs() OutputMode { return o.mode }

// SetOutputAs sets the output mode. A mode other than Raw, Plain or Color is
// a programming error and panics.
func (o *ConsoleOutput) SetOutputAs(mode OutputMode) {
	if mode != Raw && mode != Plain && mode != Color {
		panic(fmt.Errorf("%w: invalid output type `%d`", ErrInvalidDefinition, mode))
	}
	o.mode = mode
}

// Input is where a ConsoleIo reads answers from: a *ConsoleInput, or the stub
// of package consoletest that replays answers.
type Input interface {
	// ReadLine returns the next line, with its line ending, or io.EOF when
	// the input has ended.
	ReadLine() (string, error)
}

// ConsoleInput reads lines from a stream. It ports CakePHP's ConsoleInput
// without readline support.
type ConsoleInput struct {
	r     *bufio.Reader
	ahead *readAhead
}

// NewConsoleInput reads from r.
func NewConsoleInput(r io.Reader) *ConsoleInput {
	ahead := &readAhead{src: r}
	return &ConsoleInput{r: bufio.NewReader(ahead), ahead: ahead}
}

// MaxLineLength is the maximum length of a line ReadLine will read before
// returning an error wrapping ErrConsole (REV-142).
const MaxLineLength = 1 << 20

// ReadLine returns the next line with its line ending. The last line of the
// stream may have none; after it, ReadLine returns io.EOF. A line longer
// than MaxLineLength bytes returns an error wrapping ErrConsole.
func (in *ConsoleInput) ReadLine() (string, error) {
	var buf []byte
	for {
		chunk, err := in.r.ReadSlice('\n')
		if len(buf)+len(chunk) > MaxLineLength {
			return "", consoleError("input line exceeds maximum length of %d bytes", MaxLineLength)
		}
		buf = append(buf, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(buf) > 0 {
			return string(buf), nil
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return string(buf), fmt.Errorf("console input: %w", err)
		}
		return string(buf), err
	}
}
