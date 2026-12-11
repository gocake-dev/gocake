//go:build !windows && !plan9

package cakelog

import (
	"context"
	"fmt"
	"log/slog"
	"log/syslog"
	"strings"
	"sync"
)

// SyslogWriter writes one formatted line with its severity and owns its connection.
type SyslogWriter interface {
	WriteLine(priority syslog.Priority, message string) error
	Close() error
}

// SyslogDialer opens a writer for the configured facility and application prefix.
type SyslogDialer func(ctx context.Context, facility syslog.Priority, prefix string) (SyslogWriter, error)

// SyslogOptions selects the local syslog destination and message format.
type SyslogOptions struct {
	Prefix    string           // Ident passed to syslog.
	Facility  *syslog.Priority // Nil defaults to LOG_USER, allowing explicit LOG_KERN (zero).
	Dial      SyslogDialer     // Nil opens a local system logger.
	Formatter Formatter        // Nil prefixes each line with its severity and omits the date.
}

// SyslogLog sends each line of a record as a separate syslog message.
type SyslogLog struct {
	mu        sync.Mutex
	prefix    string
	facility  syslog.Priority
	dial      SyslogDialer
	writer    SyslogWriter
	formatter Formatter
}

// NewSyslogLog sets up a logger that opens its connection on the first write.
func NewSyslogLog(o SyslogOptions) *SyslogLog {
	facility := syslog.LOG_USER
	if o.Facility != nil {
		facility = *o.Facility
	}
	if o.Dial == nil {
		o.Dial = openLocalSyslog
	}
	if o.Formatter == nil {
		o.Formatter = DefaultFormatter{OmitDate: true}
	}
	return &SyslogLog{prefix: o.Prefix, facility: facility, dial: o.Dial, formatter: o.Formatter}
}

type localSyslog struct{ *syslog.Writer }

func openLocalSyslog(ctx context.Context, facility syslog.Priority, prefix string) (SyslogWriter, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w, err := syslog.New(facility, prefix)
	if err != nil {
		return nil, err
	}
	return localSyslog{w}, nil
}

func (w localSyslog) WriteLine(priority syslog.Priority, message string) error {
	switch priority {
	case syslog.LOG_EMERG:
		return w.Emerg(message)
	case syslog.LOG_ALERT:
		return w.Alert(message)
	case syslog.LOG_CRIT:
		return w.Crit(message)
	case syslog.LOG_ERR:
		return w.Err(message)
	case syslog.LOG_WARNING:
		return w.Warning(message)
	case syslog.LOG_NOTICE:
		return w.Notice(message)
	case syslog.LOG_INFO:
		return w.Info(message)
	default:
		return w.Debug(message)
	}
}

var priorities = map[slog.Level]syslog.Priority{
	LevelEmergency: syslog.LOG_EMERG, LevelAlert: syslog.LOG_ALERT,
	LevelCritical: syslog.LOG_CRIT, LevelError: syslog.LOG_ERR,
	LevelWarning: syslog.LOG_WARNING, LevelNotice: syslog.LOG_NOTICE,
	LevelInfo: syslog.LOG_INFO, LevelDebug: syslog.LOG_DEBUG,
}

// Enabled accepts every severity; custom severity values use LOG_DEBUG.
func (*SyslogLog) Enabled(context.Context, slog.Level) bool { return true }

// Handle splits interpolated messages on newlines, preserving empty lines and severity.
func (s *SyslogLog) Handle(ctx context.Context, r slog.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.writer == nil {
		writer, err := s.dial(ctx, s.facility, s.prefix)
		if err != nil {
			return err
		}
		if writer == nil {
			return fmt.Errorf("syslog dialer returned a nil writer")
		}
		s.writer = writer
	}
	priority, ok := priorities[r.Level]
	if !ok {
		priority = syslog.LOG_DEBUG
	}
	for line := range strings.SplitSeq(r.Message, "\n") {
		if err := ctx.Err(); err != nil {
			return err
		}
		r.Message = line
		msg, err := formatRecord(ctx, s.formatter, r)
		if err != nil {
			return err
		}
		if err = s.writer.WriteLine(priority, msg); err != nil {
			return err
		}
	}
	return nil
}

// Close releases the connection; a subsequent Handle opens a new connection.
func (s *SyslogLog) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.writer == nil {
		return nil
	}
	err := s.writer.Close()
	s.writer = nil
	return err
}
