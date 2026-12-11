package database

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// ErrUnboundPlaceholder is returned by ValueBinder.Positional for a named
// placeholder in a statement that has no bound value.
var ErrUnboundPlaceholder = errors.New("unbound placeholder")

// Binding is a value bound to a named placeholder of a statement.
type Binding struct {
	// Param is the placeholder as it is written in the SQL, ":c0".
	Param string
	// Value is the value sent for it.
	Value any
	// Type names the database type the value is converted with ("" for
	// none), as TypeFactory names them ("integer", "datetime", ...).
	Type string
	// Placeholder is Param without its colon, "c0".
	Placeholder string
}

// ValueBinder collects the values bound while an expression tree compiles to
// SQL and generates the unique placeholders they are bound to (CakePHP's
// ValueBinder). The zero value is ready to use. Compiled SQL carries named
// placeholders (":c0"); Positional turns them into what database/sql sends.
type ValueBinder struct {
	bindings []Binding
	index    map[string]int
	count    int
}

// Bind binds value to param (":name"). Binding a param again replaces the
// value and type and keeps its place in Bindings, as PHP's array key does.
// Bind("?", ...) appends a positional binding instead of replacing one.
func (b *ValueBinder) Bind(param string, value any, typ string) {
	if param == "?" {
		b.bindings = append(b.bindings, Binding{Param: param, Value: value, Type: typ, Placeholder: param})
		return
	}
	binding := Binding{Param: param, Value: value, Type: typ, Placeholder: strings.TrimPrefix(param, ":")}
	if i, ok := b.index[param]; ok {
		b.bindings[i] = binding
		return
	}
	if b.index == nil {
		b.index = map[string]int{}
	}
	b.index[param] = len(b.bindings)
	b.bindings = append(b.bindings, binding)
}

// Placeholder returns a unique placeholder ":<token><n>" for a token, or the
// token itself when it already is a placeholder (starts with ":" or is "?").
// Either way the counter advances.
func (b *ValueBinder) Placeholder(token string) string {
	for {
		n := b.count
		b.count++
		if strings.HasPrefix(token, ":") || token == "?" {
			return token
		}
		param := ":" + token + strconv.Itoa(n)
		if _, exists := b.index[param]; !exists {
			return param
		}
	}
}

// GenerateManyNamed binds each value to a new ":c<n>" placeholder with the
// given type and returns the placeholders in the order of the values.
func (b *ValueBinder) GenerateManyNamed(values []any, typ string) []string {
	placeholders := make([]string, len(values))
	for i, value := range values {
		param := b.Placeholder("c")
		b.Bind(param, value, typ)
		placeholders[i] = param
	}
	return placeholders
}

// Bindings returns the bound values in the order they were first bound.
func (b *ValueBinder) Bindings() []Binding {
	return append([]Binding(nil), b.bindings...)
}

// clone returns a copy whose bindings can change without changing b's.
func (b *ValueBinder) clone() ValueBinder {
	c := ValueBinder{bindings: slices.Clone(b.bindings), count: b.count}
	if b.index != nil {
		c.index = maps.Clone(b.index)
	}
	return c
}

// Reset clears the bindings and restarts the placeholder counter.
func (b *ValueBinder) Reset() {
	b.bindings = nil
	b.index = nil
	b.count = 0
}

// ResetCount restarts the placeholder counter and keeps the bindings.
func (b *ValueBinder) ResetCount() {
	b.count = 0
}

// Positional is CakePHP's attachTo: it rewrites each named placeholder of
// query as "?" and returns the bound values in the order the placeholders
// appear (a placeholder written twice sends its value twice), ready for
// Connection.Execute or Query, whose driver turns "?" into its own form.
// A value bound with a type is converted for driver by that type's
// ToDatabase (BuildType), as CakePHP's statement casts it; a value bound
// without one ("") is sent as it is, for database/sql to bind by its Go
// type. driver may be nil when no bound type needs it. A conversion that
// fails is returned with the placeholder and type named.
// Placeholders are ":" and a name of letters, digits and "_" outside string
// literals, quoted identifiers and comments; "::" (a PostgreSQL cast) and
// ":=" are not placeholders. A placeholder without a binding is
// ErrUnboundPlaceholder.
func (b *ValueBinder) Positional(query string, driver Driver) (string, []any, error) {
	return b.positional(query, driver, BuildType)
}

// positional is Positional with the types built by build, a query's
// TypeBuilder.
func (b *ValueBinder) positional(query string, driver Driver, build func(string) Type) (string, []any, error) {
	var out strings.Builder
	var args []any
	var err error
	pos := 0
	var positional []Binding
	for _, bd := range b.bindings {
		if bd.Param == "?" {
			positional = append(positional, bd)
		}
	}
	quotes := "'\"`"
	if driver != nil && driver.Name() == "Postgres" {
		quotes = "'\""
	}
	splitSQL(query, quotes, func(code bool, part string) {
		if !code || err != nil {
			out.WriteString(part)
			return
		}
		for i := 0; i < len(part); i++ {
			c := part[i]
			if c == '?' && pos < len(positional) {
				v, e := positional[pos].databaseValue(driver, build)
				if e != nil {
					err = e
					return
				}
				args = append(args, v)
				pos++
				out.WriteByte(c)
				continue
			}
			if c != ':' || (i > 0 && part[i-1] == ':') {
				out.WriteByte(c)
				continue
			}
			end := i + 1
			for end < len(part) && isNameByte(part[end]) {
				end++
			}
			if end == i+1 || (part[i+1] >= '0' && part[i+1] <= '9') {
				out.WriteByte(c)
				continue
			}
			param := part[i:end]
			k, ok := b.index[param]
			if !ok {
				err = fmt.Errorf("%w %s; query was: %s", ErrUnboundPlaceholder, param, query)
				return
			}
			value, cerr := b.bindings[k].databaseValue(driver, build)
			if cerr != nil {
				err = cerr
				return
			}
			out.WriteByte('?')
			args = append(args, value)
			i = end - 1
		}
	}, driver != nil && driver.Name() == "Mysql")
	if err != nil {
		return "", nil, err
	}
	return out.String(), args, nil
}

// databaseValue is the value sent for the binding: converted by the
// BoundValue of its type, as build builds it, or as it is when it has no
// type.
func (bd Binding) databaseValue(driver Driver, build func(string) Type) (any, error) {
	if bd.Type == "" {
		return bd.Value, nil
	}
	value, err := BoundValue(build(bd.Type), bd.Value, driver)
	if err != nil {
		return nil, fmt.Errorf("binding %s as %s: %w", bd.Param, bd.Type, err)
	}
	return value, nil
}

func isNameByte(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// splitSQL calls fn with the consecutive parts of query: code (code true),
// and literals quoted with one of quotes, "--" comments and "/* */"
// comments (code false). Joined, the parts are query.
func splitSQL(query, quotes string, fn func(code bool, part string), backslashEscapes ...bool) {
	start := 0
	flush := func(i int) {
		if i > start {
			fn(true, query[start:i])
		}
	}
	for i := 0; i < len(query); i++ {
		c := query[i]
		end := -1
		switch {
		case strings.IndexByte(quotes, c) >= 0:
			escape := len(backslashEscapes) > 0 && backslashEscapes[0] && c != '`' || c == '\'' && i > 0 && (query[i-1] == 'E' || query[i-1] == 'e')
			end = closingSQL(query, i+1, c, escape)
		case c == '$':
			j := i + 1
			for j < len(query) && (query[j] == '_' || query[j] >= 'a' && query[j] <= 'z' || query[j] >= 'A' && query[j] <= 'Z' || j > i+1 && query[j] >= '0' && query[j] <= '9') {
				j++
			}
			if j < len(query) && query[j] == '$' {
				tag := query[i : j+1]
				end = len(query)
				if stop := strings.Index(query[j+1:], tag); stop >= 0 {
					end = j + 1 + stop + len(tag)
				}
			}
		case c == '-' && i+1 < len(query) && query[i+1] == '-':
			end = len(query)
			if nl := strings.IndexByte(query[i:], '\n'); nl >= 0 {
				end = i + nl
			}
		case c == '/' && i+1 < len(query) && query[i+1] == '*':
			end = len(query)
			if stop := strings.Index(query[i+2:], "*/"); stop >= 0 {
				end = i + 2 + stop + 2
			}
		}
		if end < 0 {
			continue
		}
		flush(i)
		fn(false, query[i:end])
		start = end
		i = end - 1
	}
	flush(len(query))
}

func closingSQL(query string, start int, quote byte, escape bool) int {
	for i := start; i < len(query); i++ {
		if escape && query[i] == '\\' {
			i++
			continue
		}
		if query[i] == quote {
			if i+1 < len(query) && query[i+1] == quote {
				i++
				continue
			}
			return i + 1
		}
	}
	return len(query)
}
