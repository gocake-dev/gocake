package bake

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/utility"
)

var templateActions = []string{"index", "view", "add", "edit"}

// TemplateActions returns the templates bake template writes by default,
// TemplateCommand's scaffoldActions: one page per action of a baked
// controller but delete, which renders nothing.
func TemplateActions() []string { return slices.Clone(templateActions) }

// Templates is what `bake template` generates a controller's view
// templates from, TemplateCommand::_loadController's variables.
type Templates struct {
	// Name is the controller's name, plural and CamelCased ("Products").
	Name string
	// Prefix is the routing prefix ("Admin"); "" for none. Links go to
	// the controllers under it.
	Prefix string
	// Model is the controller's table, as bake model sees it.
	Model *Model
	// ModelPkg is the name of the Go package of the baked table and
	// entity ("model"), which the controller's variable names avoid.
	ModelPkg string
	// Targets are the models of the association targets, by their alias
	// (Association.Target): their key, display field and columns.
	Targets map[string]*Model
	// IndexColumns limits the number of columns of the index; 0 shows
	// them all.
	IndexColumns int
}

// Dir returns the template directory of the controller below the
// application's templates/, "<Prefix>/<Name>" ("Admin/Suppliers"). A name
// or prefix that is not made of identifiers, and so could leave
// templates/ ("../../x"), is an ErrBake error.
func (t *Templates) Dir() (string, error) {
	if err := t.checkNames(); err != nil {
		return "", err
	}
	if t.Prefix == "" {
		return t.Name, nil
	}
	return t.Prefix + "/" + t.Name, nil
}

// checkNames refuses a controller name or prefix that is not made of
// identifiers: both reach paths, URLs and the pages' markup.
func (t *Templates) checkNames() error {
	return errors.Join(checkName(t.Name), checkPrefix(t.Prefix))
}

// File returns the file name of the template of action, underscored
// ("index.html", "my_view.html"). An action that is not an identifier
// ("../x") is an ErrBake error: it becomes a path.
func (t *Templates) File(action string) (string, error) {
	if !identifier.MatchString(action) {
		return "", fmt.Errorf("%w: %q is not an action bake can name a template after: use letters, digits and underscores, starting with a letter", ErrBake, action)
	}
	return utility.Underscore(action) + ".html", nil
}

// timeLayout is how the pages write dates and times, as the scaffold
// does.
const timeLayout = "2006-01-02 15:04:05"

// Source returns the template of a page: "index", "view", "add" or
// "edit", Bake's Template/<name> with its form element.
func (t *Templates) Source(name string) ([]byte, error) {
	if !slices.Contains(templateActions, name) {
		return nil, fmt.Errorf("%w: bake has no template %q; it writes %s", ErrBake, name, strings.Join(templateActions, ", "))
	}
	if err := t.checkNames(); err != nil {
		return nil, err
	}
	data, err := t.data(name)
	if err != nil {
		return nil, err
	}
	file := name + ".html.tmpl"
	if name == "add" || name == "edit" {
		file = "form.html.tmpl"
	}
	var buf bytes.Buffer
	if err := pageTemplates.ExecuteTemplate(&buf, file, data); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrBake, file, err)
	}
	return buf.Bytes(), nil
}

var pageTemplates = template.Must(template.New("").Delims("[[", "]]").ParseFS(templateFS, "templates/template/*.tmpl"))

// pageData is what a page template is rendered with: names, URLs and the
// gocake template code of each cell and control, built here because a
// cell's code depends on its column's Go type.
type pageData struct {
	Action, Legend           string
	Plural, Singular         string // view variables: "products", "product"
	PluralHuman, SingularHum string
	URL                      string   // the controller's index
	PK                       string   // the entity's key: "$product.ID"
	Display                  string   // the display field's code (view)
	IndexHeaders             []string // index table column headers
	Columns                  []cell   // index cells and view string/belongsTo rows
	HasOne                   []cell
	Text                     []cell
	Related                  []related
	Controls                 []string
	NavLinks                 []navLink
}

// cell is one field of a page: its label, the paginator's sort key in
// the index, and the template code that writes its value.
type cell struct{ Label, Sort, Code string }

// related is a table of associated records on the view page (hasMany,
// belongsToMany).
type related struct {
	Title, Singular, Var, Property string
	URL, PK                        string
	Labels                         []string
	Cells                          []string
}

// navLink is a link to an associated controller's index or add page.
type navLink struct{ Title, URL string }

func (t *Templates) data(action string) (*pageData, error) {
	m := t.Model
	plural, singular := viewVars(t.Name, t.ModelPkg)
	singularHuman := utility.Humanize(utility.Underscore(utility.Singularize(t.Name)), "_")
	d := &pageData{
		Action: action, Legend: utility.Humanize(action, "_") + " " + singularHuman,
		Plural: plural, Singular: singular,
		PluralHuman: utility.Humanize(utility.Underscore(t.Name), "_"), SingularHum: singularHuman,
		URL: indexURL(t.Prefix, t.Name),
	}
	self := "$" + singular
	pkCol, ok := m.column(m.PrimaryKey)
	if !ok {
		return nil, fmt.Errorf("%w: cannot generate views for the model %s, its primary key %q is not a column", ErrBake, m.Alias, m.PrimaryKey)
	}
	d.PK = self + "." + pkCol.Field

	belongsTo := map[string]Association{}
	belongsToAll := map[string][]Association{}
	for _, a := range m.Associations {
		if a.Kind == BelongsTo {
			if _, exists := belongsTo[a.ForeignKey]; !exists {
				belongsTo[a.ForeignKey] = a
			}
			belongsToAll[a.ForeignKey] = append(belongsToAll[a.ForeignKey], a)
		}
	}
	// Bake leaves hidden fields out of index and view (excludeHiddenActions),
	// binary columns out of the main model's fields on every page
	// (BakeHelper::filterFields for index/form, getViewFieldsData for view;
	// related tables on view keep them), and text columns out of index.
	var fields []Column
	for _, c := range m.Columns {
		if c.Type == schema.TypeBinary || (c.Hidden && (action == "index" || action == "view")) {
			continue
		}
		if action == "index" && c.Type == schema.TypeText {
			continue
		}
		fields = append(fields, c)
	}
	if action == "index" && t.IndexColumns > 0 && len(fields) > t.IndexColumns {
		fields = fields[:t.IndexColumns]
	}

	switch action {
	case "index":
		// The rows are ranged over with the entity's variable. As in Bake's
		// index.twig, each field gets one header, while a foreign key shared
		// by multiple belongsTo associations writes one cell per association.
		for _, c := range fields {
			d.IndexHeaders = append(d.IndexHeaders, c.Name)
			if assocs := belongsToAll[c.Name]; len(assocs) > 0 {
				for _, a := range assocs {
					code, err := t.linkCode(self+"."+a.Field, a)
					if err != nil {
						return nil, err
					}
					d.Columns = append(d.Columns, cell{Sort: c.Name, Code: code})
				}
				continue
			}
			d.Columns = append(d.Columns, cell{Sort: c.Name, Code: valueCode(self+"."+c.Field, c)})
		}
	case "view":
		if err := t.viewData(d, self, fields, belongsTo); err != nil {
			return nil, err
		}
	default:
		d.Controls = t.controls(fields, singular)
	}
	d.NavLinks = t.navLinks()
	return d, nil
}

// viewData fills the view page: the display field as its heading, the
// fields grouped as BakeHelper::getViewFieldsData groups them (strings
// and belongsTo links, hasOne links, numbers, dates, booleans, then text
// blocks) and the related records' tables.
func (t *Templates) viewData(d *pageData, self string, fields []Column, belongsTo map[string]Association) error {
	m := t.Model
	display, ok := m.column(m.DisplayField)
	if !ok {
		display, _ = m.column(m.PrimaryKey)
	}
	d.Display = valueCode(self+"."+display.Field, display)
	groups := map[string][]cell{}
	for _, c := range fields {
		code, err := t.fieldCode(self, c, belongsTo)
		if err != nil {
			return err
		}
		label := utility.Humanize(c.Name, "_")
		group := "string"
		if a, ok := belongsTo[c.Name]; ok {
			label = utility.Humanize(utility.Underscore(a.Property), "_")
		} else {
			switch c.Type {
			case schema.TypeDecimal, schema.TypeBigInteger, schema.TypeInteger, schema.TypeFloat, schema.TypeSmallInteger, schema.TypeTinyInteger:
				group = "number"
			case schema.TypeDate, schema.TypeTime, schema.TypeDatetime, schema.TypeDatetimeFractional,
				schema.TypeTimestamp, schema.TypeTimestampFractional, schema.TypeTimestampTimezone:
				group = "date"
			case schema.TypeBoolean:
				group = "boolean"
			case schema.TypeText:
				group = "text"
			}
		}
		groups[group] = append(groups[group], cell{Label: label, Code: code})
	}
	d.Columns = groups["string"]
	for _, a := range m.Associations {
		if a.Kind != HasOne {
			continue
		}
		code, err := t.linkCode(self+"."+a.Field, a)
		if err != nil {
			return err
		}
		d.HasOne = append(d.HasOne, cell{Label: utility.Humanize(utility.Singularize(utility.Underscore(a.Alias)), "_"), Code: code})
	}
	d.HasOne = append(d.HasOne, slices.Concat(groups["number"], groups["date"], groups["boolean"])...)
	d.Text = groups["text"]

	// Related tables: belongsToMany, then hasMany, as Bake merges them;
	// hasMany to a belongsToMany junction is left out (AssociationFilter).
	for _, kind := range []string{BelongsToMany, HasMany} {
		for _, a := range m.Associations {
			if a.Kind != kind || m.isJunction(a) {
				continue
			}
			target, err := t.target(a)
			if err != nil {
				return err
			}
			v := utility.Variable(utility.Singularize(a.Alias))
			if "$"+v == self {
				v += "Related"
			}
			pk, _ := target.column(target.PrimaryKey)
			r := related{
				Title:    "Related " + utility.Humanize(utility.Underscore(a.Target), "_"),
				Singular: utility.Humanize(utility.Underscore(utility.Singularize(a.Target)), "_"),
				Var:      "$" + v, Property: self + "." + a.Field,
				URL: indexURL(t.Prefix, a.Target), PK: "$" + v + "." + pk.Field,
			}
			for _, c := range target.Columns {
				// AssociationFilter's fields: the target's columns but the
				// foreign key; gocake also leaves out hidden ones.
				if c.Name == a.ForeignKey || c.Hidden {
					continue
				}
				r.Labels = append(r.Labels, utility.Humanize(c.Name, "_"))
				r.Cells = append(r.Cells, valueCode(r.Var+"."+c.Field, c))
			}
			d.Related = append(d.Related, r)
		}
	}
	return nil
}

// controls returns the form's controls, Bake's form element: every
// column in fields (binary columns are already excluded by data) except
// the primary key and created/modified/updated; a belongsTo key is a
// select of its list, empty first when the column is nullable; then a
// multiple select per belongsToMany. Other controls get the input type of
// their column, as the scaffold's do.
func (t *Templates) controls(fields []Column, singular string) []string {
	m := t.Model
	lists := map[string]string{}
	for _, l := range m.formLists(singular) {
		lists[l.Association] = l.Var
	}
	var out []string
	for _, c := range fields {
		if c.Name == m.PrimaryKey || slices.Contains([]string{"created", "modified", "updated"}, c.Name) {
			continue
		}
		args := []string{strconv.Quote(c.Name)}
		_, isBelongsTo := t.belongsTo(c.Name)
		if a, ok := t.belongsTo(c.Name); ok {
			args = append(args, `"options"`, "."+lists[a.Alias])
			if c.Null != nil && *c.Null {
				args = append(args, `"empty"`, `"true"`)
			}
		} else if kind := inputType(c.Type); kind != "" {
			args = append(args, `"type"`, strconv.Quote(kind))
			if c.Type == schema.TypeFloat || c.Type == schema.TypeDecimal {
				args = append(args, `"step"`, `"any"`)
			}
		}
		if c.Null != nil && !*c.Null && c.Type != schema.TypeBoolean {
			args = append(args, `"required"`, `true`)
		}
		if !isBelongsTo && slices.Contains([]string{schema.TypeChar, schema.TypeString}, c.Type) && c.Length != nil && *c.Length > 0 {
			args = append(args, `"maxlength"`, strconv.Quote(strconv.Itoa(*c.Length)))
		}
		out = append(out, "{{(form).Control "+strings.Join(args, " ")+"}}")
	}
	for _, a := range m.Associations {
		if a.Kind == BelongsToMany {
			out = append(out, fmt.Sprintf(`{{(form).Control "%s._ids" "options" .%s}}`, a.Property, lists[a.Alias]))
		}
	}
	return out
}

// belongsTo returns the belongsTo association whose foreign key is field.
func (t *Templates) belongsTo(field string) (Association, bool) {
	for _, a := range t.Model.Associations {
		if a.Kind == BelongsTo && a.ForeignKey == field {
			return a, true
		}
	}
	return Association{}, false
}

// inputType is the control type of a column type, the scaffold's choice
// (FormHelper's _inputType reading the schema): "" leaves it to the
// FormHelper's guess from the name.
func inputType(t string) string {
	switch t {
	case schema.TypeInteger, schema.TypeBigInteger, schema.TypeSmallInteger, schema.TypeTinyInteger,
		schema.TypeFloat, schema.TypeDecimal:
		return "number"
	case schema.TypeText:
		return "textarea"
	case schema.TypeDate:
		return "date"
	case schema.TypeTime:
		return "time"
	case schema.TypeDatetime, schema.TypeDatetimeFractional, schema.TypeTimestamp,
		schema.TypeTimestampFractional, schema.TypeTimestampTimezone:
		return "datetime-local"
	}
	return ""
}

// navLinks are the links to the associated controllers, List and New
// for each target table but the controller's own, as the scaffold has
// them (Bake 3's navLink).
func (t *Templates) navLinks() []navLink {
	var out []navLink
	done := map[string]bool{t.Model.Alias: true}
	for _, a := range t.Model.Associations {
		if a.Self || done[a.Target] {
			continue
		}
		done[a.Target] = true
		u := indexURL(t.Prefix, a.Target)
		out = append(out,
			navLink{Title: "List " + utility.Humanize(utility.Underscore(a.Target), "_"), URL: u},
			navLink{Title: "New " + utility.Humanize(utility.Underscore(utility.Singularize(a.Target)), "_"), URL: u + "/add"})
	}
	return out
}

// target returns the model of an association's target table.
func (t *Templates) target(a Association) (*Model, error) {
	if a.Self {
		return t.Model, nil
	}
	if m, ok := t.Targets[a.Target]; ok {
		return m, nil
	}
	return nil, fmt.Errorf("%w: no model of the table %s, the target of %s", ErrBake, a.Target, a.Alias)
}

// fieldCode is the code of a column's value on a page of the entity
// expr: a belongsTo key links to its target's view by display field.
func (t *Templates) fieldCode(expr string, c Column, belongsTo map[string]Association) (string, error) {
	if a, ok := belongsTo[c.Name]; ok {
		return t.linkCode(expr+"."+a.Field, a)
	}
	return valueCode(expr+"."+c.Field, c), nil
}

// linkCode links to the target's view page with its display field, when
// the property expr holds a target.
func (t *Templates) linkCode(expr string, a Association) (string, error) {
	target, err := t.target(a)
	if err != nil {
		return "", err
	}
	pk, _ := target.column(target.PrimaryKey)
	display, ok := target.column(target.DisplayField)
	if !ok {
		display = pk
	}
	return fmt.Sprintf(`{{with %s}}<a href="%s/view/{{.%s}}">%s</a>{{end}}`,
		expr, indexURL(t.Prefix, a.Target), pk.Field, valueCode("."+display.Field, display)), nil
}

// valueCode is the code that writes the field expr of column c as the
// scaffold writes values: NULL as nothing, a time as "2006-01-02
// 15:04:05" (nothing when zero), anything else as Go prints it.
func valueCode(expr string, c Column) string {
	base, nullable := strings.CutPrefix(c.GoType, "*")
	var write string
	v := expr
	if nullable {
		v = "."
	}
	switch base {
	case "time.Time":
		write = fmt.Sprintf(`{{if not %s.IsZero}}{{%s.Format %q}}{{end}}`, v, v, timeLayout)
		if v == "." {
			write = fmt.Sprintf(`{{.Format %q}}`, timeLayout)
		}
	case "[]byte", "json.RawMessage":
		write = fmt.Sprintf(`{{printf "%%s" %s}}`, v)
	default:
		write = "{{" + v + "}}"
	}
	if nullable {
		return "{{with " + expr + "}}" + write + "{{end}}"
	}
	return write
}

// column returns the model's column called name.
func (m *Model) column(name string) (Column, bool) {
	for _, c := range m.Columns {
		if c.Name == name {
			return c, true
		}
	}
	return Column{}, false
}
