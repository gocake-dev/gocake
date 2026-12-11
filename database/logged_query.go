package database

import (
	"bytes"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// LoggedParam is one value bound to a logged query. Name is the
// placeholder without its colon ("c0") for a named placeholder, or "" for
// the next positional "?".
type LoggedParam struct {
	Name  string
	Value any
}

// LoggedQuery is a query that ran, as a query log sees it (CakePHP's
// LoggedQuery): its SQL, the values bound to it, how long it took, the
// number of rows it returned or changed and the error it failed with.
//
// What it exposes (String, Interpolate, Context, MarshalJSON, and the
// error text of MarshalJSON and QueryError) passes through the redactor
// set with SetLoggedQueryRedactor first, so secrets bound as values can
// be kept out of logs.
type LoggedQuery struct {
	// Driver is the driver that ran the query; it gives the connection
	// name and role. It may be nil.
	Driver Driver
	// Query is the SQL that was sent.
	Query string
	// Took is how long the query ran.
	Took time.Duration
	// Params are the bound values, in the order they were bound.
	Params []LoggedParam
	// NumRows is the number of rows returned or changed.
	NumRows int
	// Error is the error the query failed with, if it did.
	Error error
}

// LoggedQueryRedactor rewrites a logged query's SQL and bound values
// before any of them are written anywhere, replacing secrets. It receives
// copies; an error stops the exposure and is returned to the caller.
type LoggedQueryRedactor func(query string, params []LoggedParam) (string, []LoggedParam, error)

// redactor is the application's redactor, nil for none.
var redactor atomic.Pointer[LoggedQueryRedactor]

// SetLoggedQueryRedactor sets the redactor every LoggedQuery passes its SQL
// and values through before exposing them (LoggedQuery::setRedactor); nil
// removes it. Set it while the application starts.
func SetLoggedQueryRedactor(r LoggedQueryRedactor) {
	if r == nil {
		redactor.Store(nil)
		return
	}
	redactor.Store(&r)
}

// redacted returns the query and params with the redactor applied. A
// TypedValue param reaches the redactor (and the log) as the value it
// wraps, so a redactor written for plain values scrubs typed ones too.
func (q *LoggedQuery) redacted() (string, []LoggedParam, error) {
	params := plainParams(q.Params)
	r := redactor.Load()
	if r == nil {
		return q.Query, params, nil
	}
	query, params, err := (*r)(q.Query, params)
	if err != nil {
		return "", nil, fmt.Errorf("logged query redactor: %w", err)
	}
	return query, params, nil
}

// plainParams returns a copy of params with each TypedValue replaced by
// the value it wraps.
func plainParams(params []LoggedParam) []LoggedParam {
	out := make([]LoggedParam, len(params))
	for i, p := range params {
		if tv, ok := p.Value.(TypedValue); ok {
			p.Value = tv.Value
		}
		out[i] = p
	}
	return out
}

// redactText returns text, an error message about the query, with the
// redactor applied: the redactor rewrites it as it rewrites SQL, and the
// text of each value the redactor replaced is replaced by the redacted
// value's text, since drivers quote the values they refuse in their
// messages ("Duplicate entry '...'"). When the redactor changes the number
// of params, every value's text is replaced by redactedMark.
func (q *LoggedQuery) redactText(text string) (string, error) {
	r := redactor.Load()
	if r == nil {
		return text, nil
	}
	original := plainParams(q.Params)
	text, params, err := (*r)(text, plainParams(q.Params))
	if err != nil {
		return "", fmt.Errorf("logged query redactor: %w", err)
	}
	for i, p := range original {
		replacement := redactedMark
		if len(params) == len(original) {
			if reflect.DeepEqual(p.Value, params[i].Value) {
				continue
			}
			replacement = valueText(params[i].Value)
		}
		if secret := valueText(p.Value); secret != "" {
			text = strings.ReplaceAll(text, secret, replacement)
		}
	}
	return text, nil
}

// redactedMark replaces a value in error text when the redactor's params
// cannot be matched to the query's.
const redactedMark = "[redacted]"

// valueText is a bound value as a driver writes it in a message.
func valueText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case []byte:
		return string(t)
	}
	return fmt.Sprint(v)
}

// Interpolate returns the redacted SQL with each placeholder replaced by
// its value written as a literal: a named placeholder (":c0", every
// occurrence) by the value of that name, each "?" by the next unnamed
// value. Strings are quoted with ' and \ doubled; a string with control
// characters or that is not UTF-8 (binary data, a binary UUID) is written
// in hexadecimal. The query is scanned once, so a value that contains a
// placeholder is not replaced again. Placeholders inside string literals,
// quoted identifiers and comments are text and are left alone, as the
// ValueBinder leaves them (CakePHP's regex does not skip them, but its
// builder queries reach the log with named placeholders, not "?").
func (q *LoggedQuery) Interpolate() (string, error) {
	query, params, err := q.redacted()
	if err != nil {
		return "", err
	}
	if len(params) == 0 {
		return query, nil
	}
	named := map[string]string{}
	var positional []string
	for _, p := range params {
		literal := logLiteral(p.Value)
		if p.Name == "" {
			positional = append(positional, literal)
		} else {
			named[strings.TrimPrefix(p.Name, ":")] = literal
		}
	}
	var b strings.Builder
	next := 0
	quotes := "'\"`"
	if q.Driver != nil && q.Driver.Name() == "Postgres" {
		quotes = "'\""
	}
	splitSQL(query, quotes, func(code bool, part string) {
		if !code {
			b.WriteString(part)
			return
		}
		for i := 0; i < len(part); {
			switch c := part[i]; {
			case c == '?' && next < len(positional):
				b.WriteString(positional[next])
				next++
				i++
			case c == ':':
				end := i + 1
				for end < len(part) && isWordByte(part[end]) {
					end++
				}
				if literal, ok := named[part[i+1:end]]; ok && end > i+1 {
					b.WriteString(literal)
				} else {
					b.WriteString(part[i:end])
				}
				i = end
			default:
				b.WriteByte(c)
				i++
			}
		}
	}, q.Driver != nil && q.Driver.Name() == "Mysql")
	return b.String(), nil
}

// isWordByte reports whether c is a regular expression word character.
func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// logLiteral writes a bound value as a SQL literal for the log.
func logLiteral(v any) string {
	if isNil(v) {
		return "NULL"
	}
	if valuer, ok := v.(driver.Valuer); ok {
		value, err := valuer.Value()
		if err != nil {
			return "NULL"
		}
		v = value
	}
	for rv := reflect.ValueOf(v); rv.IsValid() && rv.Kind() == reflect.Pointer; rv = reflect.ValueOf(v) {
		if rv.IsNil() {
			return "NULL"
		}
		v = rv.Elem().Interface()
	}
	if scalar, ok := scalarOf(v); ok {
		v = scalar
	}
	switch t := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if t {
			return "TRUE"
		}
		return "FALSE"
	case string:
		return logString(t)
	case []byte:
		return logString(string(t))
	}
	if s, ok := phpString(v); ok {
		return s
	}
	return fmt.Sprint(v)
}

// logString quotes a string value, in hexadecimal when it looks binary.
func logString(s string) string {
	if !utf8.ValidString(s) || strings.ContainsFunc(s, isBinaryControl) {
		s = hex.EncodeToString([]byte(s))
	}
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "'", "''")
	return "'" + s + "'"
}

// isBinaryControl reports an ASCII control character other than tab, line
// feed and carriage return.
func isBinaryControl(r rune) bool {
	return r <= 0x08 || r == 0x0B || r == 0x0C || r >= 0x0E && r <= 0x1F || r == 0x7F
}

// String returns the interpolated query (fmt.Stringer, for log lines).
// When the redactor fails it returns a notice with the error instead, never
// the unredacted SQL; use Interpolate to receive the error.
func (q *LoggedQuery) String() string {
	s, err := q.Interpolate()
	if err != nil {
		return "[query not shown: " + err.Error() + "]"
	}
	return s
}

// ConnectionName is the name of the connection the driver belongs to, ""
// without a driver.
func (q *LoggedQuery) ConnectionName() string {
	if q.Driver == nil {
		return ""
	}
	return q.Driver.Config().Name
}

// Context returns the logging context of the query: "query" (the redacted
// SQL, placeholders kept), "numRows", "took" (milliseconds, float64),
// "role" (the driver's role, "" without a driver) and, when it has one,
// "connection".
func (q *LoggedQuery) Context() (map[string]any, error) {
	query, _, err := q.redacted()
	if err != nil {
		return nil, err
	}
	role := ""
	if q.Driver != nil {
		role = string(q.Driver.Config().Role)
	}
	context := map[string]any{
		"query":   query,
		"numRows": q.NumRows,
		"took":    q.tookMilliseconds(),
		"role":    role,
	}
	if name := q.ConnectionName(); name != "" {
		context["connection"] = name
	}
	return context, nil
}

// tookMilliseconds is Took in milliseconds, as CakePHP logs it.
func (q *LoggedQuery) tookMilliseconds() float64 {
	return float64(q.Took) / float64(time.Millisecond)
}

// MarshalJSON writes {"query", "numRows", "params", "took", "error"}: the
// redacted SQL and values (an object by name when they are named, else a
// list), took in milliseconds, and the error as {"class", "message"} or
// null, its message redacted as redactText describes.
func (q *LoggedQuery) MarshalJSON() ([]byte, error) {
	query, params, err := q.redacted()
	if err != nil {
		return nil, err
	}
	encodedParams, err := marshalLoggedParams(params)
	if err != nil {
		return nil, err
	}
	var loggedErr *loggedError
	if q.Error != nil {
		message, err := q.redactText(q.Error.Error())
		if err != nil {
			return nil, err
		}
		loggedErr = &loggedError{Class: fmt.Sprintf("%T", q.Error), Message: message}
	}
	return json.Marshal(struct {
		Query   string          `json:"query"`
		NumRows int             `json:"numRows"`
		Params  json.RawMessage `json:"params"`
		Took    float64         `json:"took"`
		Error   *loggedError    `json:"error"`
	}{query, q.NumRows, encodedParams, q.tookMilliseconds(), loggedErr})
}

// loggedError is an error as a logged query's JSON writes it.
type loggedError struct {
	Class   string `json:"class"`
	Message string `json:"message"`
}

// marshalLoggedParams writes params as a JSON object in their order when
// any of them is named, otherwise as a list.
func marshalLoggedParams(params []LoggedParam) (json.RawMessage, error) {
	named := false
	for _, p := range params {
		if p.Name != "" {
			named = true
			break
		}
	}
	if !named {
		values := make([]any, len(params))
		for i, p := range params {
			values[i] = p.Value
		}
		return json.Marshal(values)
	}
	used := make(map[string]bool)
	for _, p := range params {
		if p.Name != "" {
			used[strings.TrimPrefix(p.Name, ":")] = true
		}
	}
	unnamed := 0
	var b bytes.Buffer
	b.WriteByte('{')
	for i, p := range params {
		if i > 0 {
			b.WriteByte(',')
		}
		name := strings.TrimPrefix(p.Name, ":")
		if name == "" {
			for {
				name = strconv.Itoa(unnamed)
				unnamed++
				if !used[name] {
					break
				}
			}
		}
		key, err := json.Marshal(name)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(p.Value)
		if err != nil {
			return nil, err
		}
		b.Write(key)
		b.WriteByte(':')
		b.Write(value)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// LogValue exposes only the redacted representation to structured log handlers.
func (q *LoggedQuery) LogValue() slog.Value {
	if q == nil {
		return slog.AnyValue(nil)
	}
	data, err := q.MarshalJSON()
	if err != nil {
		return slog.GroupValue(slog.String("error", "query redaction failed"))
	}
	var safe map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&safe); err != nil {
		return slog.GroupValue(slog.String("error", "query encoding failed"))
	}
	return slog.GroupValue(slog.Any("query", safe["query"]), slog.Any("params", safe["params"]), slog.Any("error", safe["error"]), slog.Int("numRows", q.NumRows), slog.Float64("took", q.tookMilliseconds()))
}
