// Package consoletest has stand-ins for a terminal, for testing commands: an
// output that records what is written and an input that replays answers.
// It ports CakePHP's StubConsoleOutput and StubConsoleInput.
package consoletest

import (
	"fmt"
	"io"
	"strings"

	"github.com/gocake-dev/gocake/console"
)

// StubOutput records the lines written to it instead of printing them. It
// starts in plain mode; its styles are those of a console.ConsoleOutput.
type StubOutput struct {
	*console.ConsoleOutput
	lines []string
}

// NewStubOutput returns an empty StubOutput.
func NewStubOutput() *StubOutput {
	out := console.NewConsoleOutput(io.Discard)
	out.SetOutputAs(console.Plain)
	return &StubOutput{ConsoleOutput: out}
}

// WriteLines records each line, and an empty line for each line ending
// after the first. It reports 0 bytes written, as CakePHP's stub does.
func (s *StubOutput) WriteLines(lines []string, newlines int) (int, error) {
	s.lines = append(s.lines, lines...)
	for ; newlines > 1; newlines-- {
		s.lines = append(s.lines, "")
	}
	return 0, nil
}

// Write records message as one line, like WriteLines.
func (s *StubOutput) Write(message string, newlines int) (int, error) {
	return s.WriteLines([]string{message}, newlines)
}

// Messages returns the recorded lines.
func (s *StubOutput) Messages() []string { return s.lines }

// Clear forgets the recorded lines.
func (s *StubOutput) Clear() { s.lines = nil }

// Output returns the recorded lines joined by newlines.
func (s *StubOutput) Output() string { return strings.Join(s.lines, "\n") }

// ErrMissingInput is wrapped by the error of a StubInput that has no more
// replies.
var ErrMissingInput = fmt.Errorf("%w: missing console input", console.ErrConsole)

// StubInput replays a fixed list of replies, one per read.
type StubInput struct {
	replies []string
	next    int
}

// NewStubInput returns a StubInput that answers with replies in order.
func NewStubInput(replies ...string) *StubInput {
	return &StubInput{replies: replies}
}

// ReadLine returns the next reply. Reading past the last reply is an error
// that wraps ErrMissingInput and says which read failed.
func (s *StubInput) ReadLine() (string, error) {
	n := s.next
	s.next++
	if n >= len(s.replies) {
		return "", fmt.Errorf("%w: there are no more input replies available. This is the %s read operation, "+
			"only %d replies were set.\nThe provided replies are: %s",
			ErrMissingInput, ordinal(n+1), len(s.replies), strings.Join(s.replies, ", "))
	}
	return s.replies[n], nil
}

// ordinal formats n as an English ordinal: 1st, 2nd, 3rd, 4th, 11th, 21st.
func ordinal(n int) string {
	suffix := "th"
	switch {
	case n%100 >= 11 && n%100 <= 13:
	case n%10 == 1:
		suffix = "st"
	case n%10 == 2:
		suffix = "nd"
	case n%10 == 3:
		suffix = "rd"
	}
	return fmt.Sprintf("%d%s", n, suffix)
}
