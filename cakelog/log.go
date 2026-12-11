package cakelog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"
)

// PSR-3 severities preserve their order and use slog's four standard levels.
const (
	LevelDebug                = slog.LevelDebug
	LevelInfo                 = slog.LevelInfo
	LevelNotice    slog.Level = 2
	LevelWarning              = slog.LevelWarn
	LevelError                = slog.LevelError
	LevelCritical  slog.Level = 12
	LevelAlert     slog.Level = 16
	LevelEmergency slog.Level = 20
)

var levelNames = map[slog.Level]string{
	LevelDebug: "debug", LevelInfo: "info", LevelNotice: "notice", LevelWarning: "warning",
	LevelError: "error", LevelCritical: "critical", LevelAlert: "alert", LevelEmergency: "emergency",
}

// LevelName returns the CakePHP name or slog's representation of a custom level.
func LevelName(level slog.Level) string {
	if name, ok := levelNames[level]; ok {
		return name
	}
	return level.String()
}

// ErrInvalidLevel indicates a severity outside the eight PSR-3 levels.
var ErrInvalidLevel = errors.New("invalid log level")

// ParseLevel looks up a lower-case PSR-3 name.
func ParseLevel(name string) (slog.Level, error) {
	for level, n := range levelNames {
		if name == n {
			return level, nil
		}
	}
	return 0, fmt.Errorf("%w: %q", ErrInvalidLevel, name)
}

// Scope constructs the routing field for one or more scopes.
func Scope(names ...string) map[string]any { return map[string]any{"scope": slices.Clone(names)} }

func logFields(fields []map[string]any) (map[string]any, []string, error) {
	values := make(map[string]any)
	for _, m := range fields {
		maps.Copy(values, m)
	}
	var scopes []string
	switch s := values["scope"].(type) {
	case nil:
		values["scope"] = []string{}
	case string:
		scopes = []string{s}
		values["scope"] = scopes
	case []string:
		scopes = slices.Clone(s)
		values["scope"] = scopes
	default:
		return nil, nil, fmt.Errorf("log scope must be a string or []string, got %T", s)
	}
	return values, scopes, nil
}

// Write delivers a record to matching, enabled engines in registration order.
// It reports whether any delivery succeeded and joins errors from individual engines.
func (l *Log) Write(ctx context.Context, level slog.Level, message any, fields ...map[string]any) (bool, error) {
	if _, ok := levelNames[level]; !ok {
		return false, fmt.Errorf("%w: %v", ErrInvalidLevel, level)
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	values, scopes, err := logFields(fields)
	if err != nil {
		return false, err
	}
	l.mu.RLock()
	destinations := slices.Clone(l.destinations)
	l.mu.RUnlock()

	var record slog.Record
	ready, handled := false, false
	var failures []error
	for _, d := range destinations {
		if d.disabled.Load() || !d.config.accepts(level, scopes) {
			continue
		}
		engine, err := d.load()
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if !engine.Enabled(ctx, level) {
			continue
		}
		if !ready {
			text, err := interpolate(fmt.Sprint(message), values)
			if err != nil {
				return false, err
			}
			record = slog.NewRecord(time.Now(), level, text, 0)
			for _, key := range slices.Sorted(maps.Keys(values)) {
				record.AddAttrs(slog.Any(key, values[key]))
			}
			ready = true
		}
		if err := engine.Handle(ctx, record.Clone()); err != nil {
			failures = append(failures, fmt.Errorf("log engine %q: %w", d.name, err))
			continue
		}
		handled = true
	}
	return handled, errors.Join(failures...)
}

// LogTrait supplies Log to an embedding type. Its zero value uses the package facade.
type LogTrait struct{}

// Log writes at error severity by default, or at the supplied level.
func (LogTrait) Log(ctx context.Context, message any, level ...slog.Level) (bool, error) {
	if len(level) > 1 {
		return false, fmt.Errorf("expected at most one log level, got %d", len(level))
	}
	if len(level) == 0 {
		return Error(ctx, message)
	}
	return Write(ctx, level[0], message)
}

// LogContext writes a message with an explicit severity and structured fields.
func (LogTrait) LogContext(ctx context.Context, message any, level slog.Level, fields ...map[string]any) (bool, error) {
	return Write(ctx, level, message, fields...)
}

// Emergency writes a message at emergency severity.
func (l *Log) Emergency(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return l.Write(ctx, LevelEmergency, message, fields...)
}

// Alert writes a message at alert severity.
func (l *Log) Alert(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return l.Write(ctx, LevelAlert, message, fields...)
}

// Critical writes a message at critical severity.
func (l *Log) Critical(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return l.Write(ctx, LevelCritical, message, fields...)
}

// Error writes a message at error severity.
func (l *Log) Error(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return l.Write(ctx, LevelError, message, fields...)
}

// Warning writes a message at warning severity.
func (l *Log) Warning(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return l.Write(ctx, LevelWarning, message, fields...)
}

// Notice writes a message at notice severity.
func (l *Log) Notice(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return l.Write(ctx, LevelNotice, message, fields...)
}

// Info writes a message at info severity.
func (l *Log) Info(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return l.Write(ctx, LevelInfo, message, fields...)
}

// Debug writes a message at debug severity.
func (l *Log) Debug(ctx context.Context, message any, fields ...map[string]any) (bool, error) {
	return l.Write(ctx, LevelDebug, message, fields...)
}
