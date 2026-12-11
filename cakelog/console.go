package cakelog

import (
	"context"
	"io"
	"log/slog"
	"os"
	"sync"
)

// ConsoleLog serializes writes of complete records to a stream.
type ConsoleLog struct {
	mu        sync.Mutex
	formatter Formatter
	writeLine func(string) error
}

// NewConsoleLog writes plain records to w. A nil writer selects standard error.
func NewConsoleLog(w io.Writer, f Formatter) *ConsoleLog {
	if w == nil {
		w = os.Stderr
	}
	return &ConsoleLog{formatter: f, writeLine: func(s string) error {
		line := s + "\n"
		n, err := io.WriteString(w, line)
		if err == nil && n != len(line) {
			return io.ErrShortWrite
		}
		return err
	}}
}

// NewConsoleOutputLog writes to a console.Output (such as *console.ConsoleOutput)
// or another output with the same methods. A supplied output mode is applied at
// construction, and the default formatter wraps the line in a severity tag for
// console styling.
func NewConsoleOutputLog[M ~int](output interface {
	WriteLines([]string, int) (int, error)
	SetOutputAs(M)
}, f Formatter, mode ...M) *ConsoleLog {
	if len(mode) > 0 {
		output.SetOutputAs(mode[0])
	}
	if f == nil {
		f = DefaultFormatter{IncludeTags: true}
	}
	return &ConsoleLog{formatter: f, writeLine: func(s string) error { _, err := output.WriteLines([]string{s}, 1); return err }}
}

// Enabled accepts every severity. The facade applies configured level and scope filters.
func (*ConsoleLog) Enabled(context.Context, slog.Level) bool { return true }

// Handle writes a formatted record with a final newline.
func (c *ConsoleLog) Handle(ctx context.Context, r slog.Record) error {
	s, err := formatRecord(ctx, c.formatter, r)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writeLine(s)
}
