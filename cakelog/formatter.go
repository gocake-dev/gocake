package cakelog

import (
	"bytes"
	"context"
	"encoding"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/internal/phpfmt"
)

// Formatter renders one record without a terminating line break.
type Formatter interface {
	Format(context.Context, slog.Record) (string, error)
}

// FormatterFunc adapts an application formatting function to Formatter.
type FormatterFunc func(context.Context, slog.Record) (string, error)

// Format calls the underlying function.
func (f FormatterFunc) Format(ctx context.Context, r slog.Record) (string, error) {
	return f(ctx, r)
}

func formatRecord(ctx context.Context, f Formatter, r slog.Record) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if f == nil {
		f = DefaultFormatter{}
	}
	return f.Format(ctx, r)
}

// DefaultFormatter writes Cake's human-readable timestamp, severity and message.
// DateFormat is a Go time layout, defaulting to time.DateTime. IncludeAttrs
// appends structured context in slog.TextHandler's key=value notation.
type DefaultFormatter struct {
	DateFormat   string
	OmitDate     bool
	IncludeTags  bool
	IncludeAttrs bool
}

// Format renders a human-readable record, optionally wrapped in console style tags.
func (f DefaultFormatter) Format(ctx context.Context, r slog.Record) (string, error) {
	level := LevelName(r.Level)
	line := level + ": " + r.Message
	if !f.OmitDate {
		layout := f.DateFormat
		if layout == "" {
			layout = time.DateTime
		}
		ts := r.Time
		if ts.IsZero() {
			ts = time.Now()
		}
		line = ts.Format(layout) + " " + line
	}
	if f.IncludeAttrs && r.NumAttrs() > 0 {
		var attrs strings.Builder
		// Put user fields inside a group so application keys named "msg" or
		// "time" survive removal of the standard handler's built-in fields.
		h := slog.NewTextHandler(&attrs, &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 {
				return slog.Attr{}
			}
			return a
		}}).WithGroup("context")
		if err := h.Handle(ctx, r); err != nil {
			return "", err
		}
		if suffix := strings.TrimSuffix(attrs.String(), "\n"); suffix != "" {
			line += " " + suffix
		}
	}
	if f.IncludeTags {
		line = "<" + level + ">" + line + "</" + level + ">"
	}
	return line, nil
}

// JsonFormatter emits Cake's date, level and message fields through slog.JSONHandler.
// DateFormat is a Go time layout and defaults to time.RFC3339.
type JsonFormatter struct{ DateFormat string }

// Format returns one JSON object. The engine supplies any record terminator.
func (f JsonFormatter) Format(ctx context.Context, r slog.Record) (string, error) {
	layout := f.DateFormat
	if layout == "" {
		layout = time.RFC3339
	}
	var b strings.Builder
	h := slog.NewJSONHandler(&b, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		switch a.Key {
		case slog.TimeKey:
			return slog.String("date", a.Value.Time().Format(layout))
		case slog.LevelKey:
			return slog.String("level", LevelName(r.Level))
		case slog.MessageKey:
			a.Key = "message"
		}
		return a
	}})
	ts := r.Time
	if ts.IsZero() {
		ts = time.Now()
	}
	if err := h.Handle(ctx, slog.NewRecord(ts, r.Level, r.Message, r.PC)); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

var placeholder = regexp.MustCompile(`\{[a-zA-Z0-9_-]+\}`)

func interpolate(message string, fields map[string]any) (string, error) {
	if len(fields) == 0 || !strings.Contains(message, "{") {
		return message, nil
	}
	var b strings.Builder
	start := 0
	for _, span := range placeholder.FindAllStringIndex(message, -1) {
		i, j := span[0], span[1]
		key := message[i+1 : j-1]
		value, ok := fields[key]
		if !ok || (i > 0 && message[i-1] == '\\') {
			continue
		}
		s, err := placeholderValue(value)
		if err != nil {
			return "", fmt.Errorf("log placeholder %q: %w", key, err)
		}
		b.WriteString(message[start:i])
		b.WriteString(s)
		start = j
	}
	if start == 0 {
		return message, nil
	}
	b.WriteString(message[start:])
	return b.String(), nil
}

func placeholderValue(value any) (string, error) {
	value = phpfmt.Value(value)
	switch v := value.(type) {
	case json.Marshaler:
		return jsonValue(v)
	case encoding.TextMarshaler:
		b, err := v.MarshalText()
		return string(b), err
	case fmt.Stringer:
		return v.String(), nil
	case error:
		return v.Error(), nil
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Bool:
		if rv.Bool() {
			return "1", nil
		}
		return "", nil
	case reflect.Float32, reflect.Float64:
		return phpfmt.FloatString(rv.Float()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr, reflect.String:
		return fmt.Sprint(value), nil
	case reflect.Map, reflect.Slice, reflect.Array:
		return jsonValue(value)
	}
	if result, ok := callZeroArgMethod(rv, "ToArray"); ok {
		return jsonValue(result)
	}
	if result, ok := callZeroArgMethod(rv, "DebugInfo"); ok {
		return jsonValue(result)
	}
	return fmt.Sprintf("[unhandled value of type %T]", value), nil
}

func callZeroArgMethod(rv reflect.Value, name string) (any, bool) {
	if !rv.IsValid() || (rv.Kind() == reflect.Pointer && rv.IsNil()) {
		return nil, false
	}
	m := rv.MethodByName(name)
	if !m.IsValid() || m.Type().NumIn() != 0 || m.Type().NumOut() != 1 {
		return nil, false
	}
	return m.Call(nil)[0].Interface(), true
}

func jsonValue(value any) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}
