package bake

import (
	"bytes"
	"embed"
	"fmt"
	"go/format"
	"strconv"
	"strings"
	"text/template"

	"github.com/gocake-dev/gocake/utility"
)

//go:embed templates
var templateFS embed.FS

var templates = template.Must(template.ParseFS(templateFS, "templates/model/*.tmpl"))

// Target says where generated code goes: the Go package name and the
// connection the tables use.
type Target struct {
	// Package is the Go package of the generated files ("model").
	Package string
	// Connection is the datasource connection the tables use; "" is
	// "default".
	Connection string
}

// TableFile returns the name of the table's file, "<table>_table.go".
func (m *Model) TableFile() string { return m.Table + "_table.go" }

// EntityFile returns the name of the entity's file, "<entity>_entity.go"
// ("stock_movement_entity.go").
func (m *Model) EntityFile() string { return utility.Underscore(m.Entity) + "_entity.go" }

// TableSource returns the formatted Go source of the table's file:
// ModelCommand::bakeTable with the Model/table template.
func (m *Model) TableSource(target Target) ([]byte, error) {
	if err := checkPackage(target.Package); err != nil {
		return nil, err
	}
	data := map[string]any{
		"Package":         target.Package,
		"Connection":      connection(target),
		"Table":           m.Table,
		"Alias":           m.Alias,
		"Entity":          m.Entity,
		"PrimaryKey":      m.PrimaryKey,
		"DisplayField":    m.DisplayField,
		"Behaviors":       m.Behaviors,
		"Associations":    m.Associations,
		"Validation":      len(m.Validation) > 0,
		"Rules":           len(m.Rules) > 0,
		"ValidationCalls": m.validationCalls(),
		"RuleCalls":       m.ruleCalls(),
	}
	doc := fmt.Sprintf("New%sTable returns the %s table on the %q connection", m.Alias, m.Table, connection(target))
	var parts []string
	if len(m.Validation) > 0 {
		parts = append(parts, "its default validation")
	}
	if len(m.Rules) > 0 {
		parts = append(parts, "its application rules")
	}
	for _, b := range m.Behaviors {
		parts = append(parts, "the "+b+" behavior")
	}
	if len(parts) > 0 {
		doc += ", with " + joinAnd(parts)
	}
	doc += "."
	if len(m.Associations) > 0 {
		doc += " Associate adds its associations, once every table they need is made."
	}
	data["ConstructorDoc"] = comment(doc)
	params, calls := m.associateCode()
	data["Params"], data["Calls"] = params, calls
	return render("table.go.tmpl", data)
}

// EntitySource returns the formatted Go source of the entity's file:
// ModelCommand::bakeEntity with the Model/entity template.
func (m *Model) EntitySource(target Target) ([]byte, error) {
	if err := checkPackage(target.Package); err != nil {
		return nil, err
	}
	var columns, hidden []string
	needsJSON := false
	needsTime := false
	for _, c := range m.Columns {
		name := c.Name
		if c.Hidden {
			name = "-"
			hidden = append(hidden, c.Field)
		}
		columns = append(columns, fmt.Sprintf("%s %s `json:%q orm:%q`", c.Field, c.GoType, name, c.Name))
		needsJSON = needsJSON || strings.HasSuffix(c.GoType, "json.RawMessage")
		needsTime = needsTime || strings.HasSuffix(c.GoType, "time.Time")
	}
	type property struct{ Comment, Code string }
	var props []property
	for _, a := range m.Associations {
		what, omit := "entity", "omitempty"
		if strings.HasPrefix(a.GoType, "[]") {
			what, omit = "entities", "omitzero"
		}
		props = append(props, property{
			Comment: fmt.Sprintf("%s holds the %s association's %s, when a query contains it.", a.Field, a.Alias, what),
			Code:    fmt.Sprintf("%s %s `json:%q orm:%q`", a.Field, a.GoType, a.Property+","+omit, a.Property),
		})
	}
	doc := m.Entity + " is a row of the " + m.Table + " table."
	switch len(hidden) {
	case 0:
	case 1:
		doc += " " + hidden[0] + " is left out of JSON."
	default:
		doc += " " + joinAnd(hidden) + " are left out of JSON."
	}
	return render("entity.go.tmpl", map[string]any{
		"Package":        target.Package,
		"Table":          m.Table,
		"Entity":         m.Entity,
		"NeedsJSON":      needsJSON,
		"NeedsTime":      needsTime,
		"ColumnFields":   columns,
		"PropertyFields": props,
		"Doc":            comment(doc),
		"Accessible":     m.Accessible,
	})
}

// joinAnd joins items as "a, b and c".
func joinAnd(items []string) string {
	if len(items) == 1 {
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// comment writes text as a Go line comment wrapped at 72 columns.
func comment(text string) string {
	return "// " + strings.ReplaceAll(utility.WordWrap(text, 72, "\n", false), "\n", "\n// ")
}

// connection is the target's connection name, "default" when unset.
func connection(t Target) string {
	if t.Connection == "" {
		return "default"
	}
	return t.Connection
}

// render executes a template and formats its output with go/format; a
// template that gives invalid Go is an error.
func render(name string, data any) ([]byte, error) {
	return renderWith(templates, name, data)
}

// renderWith renders the template name of set and formats the result.
func renderWith(set *template.Template, name string, data any) ([]byte, error) {
	var buf bytes.Buffer
	if err := set.ExecuteTemplate(&buf, name, data); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrBake, name, err)
	}
	src, err := format.Source(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("%w: %s gave invalid Go: %w\n%s", ErrBake, name, err, buf.Bytes())
	}
	return src, nil
}

// associateCode returns the parameters and the statements of the table's
// Associate method: one parameter per association with another table,
// named after the association ("suppliers *SuppliersTable").
func (m *Model) associateCode() (string, []string) {
	var params, calls []string
	for _, a := range m.Associations {
		target := "t.Table"
		if !a.Self {
			// The receiver and the packages the table file imports are
			// taken: a table named orm must not hide the orm package.
			name := ident(utility.Variable(a.Alias), "Table", "t", "orm", "validation")
			params = append(params, fmt.Sprintf("%s *%sTable", name, a.Target))
			target = name + ".Table"
		}
		var call string
		switch a.Kind {
		case BelongsTo:
			call = fmt.Sprintf("orm.AddBelongsTo(t.Table, %q, %s, orm.BelongsToConfig{ForeignKey: []string{%q}})", a.Alias, target, a.ForeignKey)
		case HasOne:
			call = fmt.Sprintf("orm.AddHasOne(t.Table, %q, %s, orm.HasOneConfig{ForeignKey: []string{%q}})", a.Alias, target, a.ForeignKey)
		case HasMany:
			call = fmt.Sprintf("orm.AddHasMany(t.Table, %q, %s, orm.HasManyConfig{ForeignKey: []string{%q}})", a.Alias, target, a.ForeignKey)
		case BelongsToMany:
			call = fmt.Sprintf("orm.AddBelongsToMany(t.Table, %q, %s, orm.BelongsToManyConfig{\n\t\tJoinTable: %q, ForeignKey: %q, TargetForeignKey: %q,\n\t})",
				a.Alias, target, a.JoinTable, a.ForeignKey, a.TargetForeignKey)
		}
		calls = append(calls, call)
	}
	return strings.Join(params, ", "), calls
}

// validationCalls returns one chained statement per validated column:
// `v.Integer("quantity").NotEmptyString("quantity")`.
func (m *Model) validationCalls() []string {
	var out []string
	for _, fv := range m.Validation {
		var b strings.Builder
		b.WriteString("v.")
		for i, r := range fv.Rules {
			if i > 0 {
				b.WriteString(".\n\t\t")
			}
			b.WriteString(r.Method + "(" + strconv.Quote(fv.Field))
			for _, arg := range r.Args {
				b.WriteString(", " + arg)
			}
			b.WriteString(")")
		}
		out = append(out, b.String())
	}
	return out
}

// ruleCalls returns the statements adding the application rules.
func (m *Model) ruleCalls() []string {
	var out []string
	for _, r := range m.Rules {
		fields := quoteList(r.Fields)
		if r.Name == "existsIn" {
			out = append(out, fmt.Sprintf("rules.Add(rules.ExistsIn(%s, %q, %q))", fields, r.Association, r.Message))
			continue
		}
		out = append(out, fmt.Sprintf("rules.Add(rules.IsUnique(%s, %q))", fields, r.Message))
	}
	return out
}

// quoteList writes a []string literal.
func quoteList(items []string) string {
	q := make([]string, len(items))
	for i, s := range items {
		q[i] = strconv.Quote(s)
	}
	return "[]string{" + strings.Join(q, ", ") + "}"
}
