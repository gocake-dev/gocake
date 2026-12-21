package scaffold

import (
	"context"
	"html/template"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/view"
)

// Input is one control of the scaffold form: the column, the input type
// its column type asks for ("" lets the FormHelper guess from the name),
// schema-derived HTML5 constraints (Required, MaxLength), and any extra
// FormHelper.Control options from Scaffold.FieldOptions.
type Input struct {
	Field, Type string
	// Required emits the HTML5 required attribute for NOT NULL non-boolean
	// columns unless overridden in Options.
	Required bool
	// MaxLength emits HTML5 maxlength for bounded string/char columns
	// unless overridden in Options.
	MaxLength int
	// Options are extra name/value options passed to FormHelper.Control.
	Options []any
	// step is set for decimal and float columns.
	step bool
	// formattedValue carries a scale-formatted decimal value for GET forms.
	formattedValue string
}

// Control writes the input with the form helper, FormHelper::control
// with the type, any step for numbers that are not integers, HTML5
// constraints, and any per-field Options:
//
//	{{range .scaffoldInputs}}{{.Control (form)}}{{end}}
func (in Input) Control(form *view.FormHelper) (template.HTML, error) {
	var opts []any
	hasType, hasOptions := hasInputOpt(in.Options, "type"), hasInputOpt(in.Options, "options")
	hasStep := hasInputOpt(in.Options, "step")
	if !hasType && !hasOptions && in.Type != "" {
		opts = append(opts, "type", in.Type)
	}
	if !hasType && !hasOptions && !hasStep && in.Type == "number" && in.step {
		opts = append(opts, "step", "any")
	}
	if in.formattedValue != "" && !hasOptions && !hasInputOpt(in.Options, "value") {
		opts = append(opts, "value", in.formattedValue)
	}
	if in.Required && !hasInputOpt(in.Options, "required") {
		opts = append(opts, "required", true)
	}
	if in.MaxLength > 0 && !hasOptions && !hasInputOpt(in.Options, "maxlength") {
		effType := in.Type
		if t, ok := inputOptString(in.Options, "type"); ok {
			effType = t
		}
		if allowsMaxLength(effType) {
			opts = append(opts, "maxlength", strconv.Itoa(in.MaxLength))
		}
	}
	opts = append(opts, in.Options...)
	return form.Control(in.Field, opts...)
}

func hasInputOpt(opts []any, name string) bool {
	for i := 0; i+1 < len(opts); i += 2 {
		if k, ok := opts[i].(string); ok && k == name {
			return true
		}
	}
	return false
}

func inputOptString(opts []any, name string) (string, bool) {
	for i := 0; i+1 < len(opts); i += 2 {
		if k, ok := opts[i].(string); ok && k == name {
			s, ok := opts[i+1].(string)
			return s, ok
		}
	}
	return "", false
}

func allowsMaxLength(kind string) bool {
	switch kind {
	case "", "text", "search", "email", "url", "tel", "password", "textarea":
		return true
	default:
		return false
	}
}

// applyColumnDefaults pre-populates literal schema DEFAULT values onto a
// newly created entity for GET /<resource>/add, skipping the primary key,
// timestamps, hidden fields, and SQL function expressions.
func (s *Scaffold[E]) applyColumnDefaults(ctx context.Context, r *request, entity *E) {
	data := map[string]any{}
	var fields []string
	for _, col := range r.columns {
		if col.Name == s.primaryKey || slices.Contains(formExcluded, col.Name) || slices.Contains(r.hidden, col.Name) {
			continue
		}
		if col.Default == nil {
			continue
		}
		if str, ok := col.Default.(string); ok {
			upper := strings.ToUpper(strings.TrimSpace(str))
			if strings.Contains(str, "(") || upper == "CURRENT_TIMESTAMP" || upper == "CURRENT_DATE" || upper == "CURRENT_TIME" {
				continue
			}
		}
		data[col.Name] = col.Default
		fields = append(fields, col.Name)
	}
	if len(data) == 0 {
		return
	}
	_ = s.table.PatchEntity(ctx, entity, data, orm.SkipValidation(), orm.Fields(fields...))
}

// prefillForeignKeys sets belongsTo foreign key fields on entity from
// matching query parameters (e.g. GET /contacts/add?company_id=1). When
// AssociationOptions scopes the association, only values present in the scoped
// options are prefilled.
func (s *Scaffold[E]) prefillForeignKeys(ctx context.Context, r *request, entity *E) {
	data := map[string]any{}
	var fields []string
	for _, a := range r.assocs {
		if a.Type() != orm.ManyToOne {
			continue
		}
		fk := a.info.ForeignKey
		if v := r.c.Request().Query().Get(fk); v != "" {
			if opts, scoped, err := s.associationOptions(ctx, r, a.Name()); err == nil && scoped && !optionContains(opts, v) {
				continue
			}
			data[fk] = v
			fields = append(fields, fk)
		}
	}
	if len(data) == 0 {
		return
	}
	_ = s.table.PatchEntity(ctx, entity, data, orm.SkipValidation(), orm.Fields(fields...))
}

// form is Scaffold::_scaffoldForm: the add and edit pages share the
// form template, with a control for every selected column but the primary
// key and timestamps. A belongsTo key is a select of the related records,
// and a selected belongsToMany property is a multiple select ("tags._ids").
// Their options come from AssociationOptions when scoped, otherwise the
// targets' FindList, set as the view variables FormHelper.Control reads
// ("suppliers" for supplier_id, "tags" for tags._ids).
func (s *Scaffold[E]) form(ctx context.Context, r *request, entity *E) error {
	for _, a := range r.assocs {
		switch a.Type() {
		case orm.ManyToOne:
			if !slices.Contains(r.fieldNames, a.info.ForeignKey) {
				continue
			}
			varName := utility.Variable(utility.Pluralize(strings.TrimSuffix(a.info.ForeignKey, "_id")))
			if opts, scoped, err := s.associationOptions(ctx, r, a.Name()); err != nil {
				return err
			} else if scoped {
				r.c.Set(varName, opts)
				continue
			}
			list, err := a.TargetTable().FindList(ctx)
			if err != nil {
				return err
			}
			r.c.Set(varName, list)
		case orm.ManyToMany:
			if !slices.Contains(r.fieldNames, a.Property()) {
				continue
			}
			varName := utility.Variable(a.Property())
			if opts, scoped, err := s.associationOptions(ctx, r, a.Name()); err != nil {
				return err
			} else if scoped {
				r.c.Set(varName, opts)
				continue
			}
			list, err := a.TargetTable().FindList(ctx)
			if err != nil {
				return err
			}
			r.c.Set(varName, list)
		}
	}
	if err := s.setEntity(r, entity); err != nil {
		return err
	}
	r.c.Set("scaffoldInputs", s.inputs(r, entity))
	if len(r.customDefs) > 0 {
		r.c.Set("scaffoldCustomInputs", s.customInputs(r, entity))
	}
	r.c.Set("scaffoldEntity", entity)
	return s.render(ctx, r, "form")
}

// inputs are the form's controls: one for each shown column but the
// primary key and the timestamps, a belongsTo key left to the
// FormHelper's select, then one "<property>._ids" per belongsToMany.
func (s *Scaffold[E]) inputs(r *request, entity *E) []Input {
	keys := map[string]bool{}
	for _, a := range r.assocs {
		if a.Type() == orm.ManyToOne {
			keys[a.info.ForeignKey] = true
		}
	}
	formatScale := entity != nil && r.c != nil && r.c.Request() != nil && r.c.Request().Method() == "GET"
	var inputs []Input
	sdField := s.softDeleteField()
	explicitFormFields := len(s.FormFields) > 0 || (r.action == "add" && len(s.AddFields) > 0) || (r.action == "edit" && len(s.EditFields) > 0)
	for _, col := range r.fields {
		if col.Name == s.primaryKey || slices.Contains(formExcluded, col.Name) {
			continue
		}
		if sdField != "" && !explicitFormFields && col.Name == sdField {
			continue
		}
		if len(r.customDefs) > 0 && col.Name == r.customCol {
			continue
		}
		required := col.Null != nil && !*col.Null && col.Type != schema.TypeBoolean
		maxLength := 0
		if slices.Contains([]string{schema.TypeChar, schema.TypeString}, col.Type) && col.Length != nil && *col.Length > 0 {
			maxLength = *col.Length
		}
		var formattedValue string
		if formatScale && col.Type == schema.TypeDecimal && col.Precision != nil && *col.Precision > 0 {
			if raw, ok := orm.ColumnValue(entity, col.Name); ok && raw != nil {
				if formatted, ok := formatDecimalScale(raw, *col.Precision); ok && formatted != "" {
					formattedValue = formatted
				}
			}
		}
		in := Input{
			Field: col.Name, Type: inputType(col),
			Required: required, MaxLength: maxLength,
			step:           col.Type == schema.TypeFloat || col.Type == schema.TypeDecimal,
			formattedValue: formattedValue,
		}
		if keys[col.Name] {
			in = Input{Field: col.Name, Required: required}
		}
		if opts, ok := s.FieldOptions[col.Name]; ok && len(opts) > 0 {
			in.Options = slices.Clone(opts)
		}
		inputs = append(inputs, in)
	}
	for _, a := range r.assocs {
		if a.Type() == orm.ManyToMany && slices.Contains(r.fieldNames, a.Property()) {
			inputs = append(inputs, Input{Field: a.Property() + "._ids"})
		}
	}
	return inputs
}

// inputType chooses the form control for a column's type, as
// FormHelper's _inputType reads the schema: numbers, booleans, dates and
// long text get their own controls; anything else is left to the name-based guess
// (email, password, ...).
func inputType(col schema.Column) string {
	switch col.Type {
	case schema.TypeInteger, schema.TypeBigInteger, schema.TypeSmallInteger, schema.TypeTinyInteger,
		schema.TypeFloat, schema.TypeDecimal:
		return "number"
	case schema.TypeText:
		return "textarea"
	case schema.TypeBoolean:
		return "checkbox"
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
