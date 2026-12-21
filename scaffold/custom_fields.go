package scaffold

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// CustomInput is one rendered custom field control on Scaffolds/form.html.
type CustomInput struct {
	Key  string
	HTML template.HTML
}

func (s *Scaffold[E]) findCustomFieldsBehavior() *orm.CustomFieldsBehavior {
	if s == nil || s.table == nil {
		return nil
	}
	for _, name := range s.table.Behaviors().Loaded() {
		b, ok := s.table.Behaviors().Get(name)
		if !ok {
			continue
		}
		if cfb, ok := b.(*orm.CustomFieldsBehavior); ok {
			return cfb
		}
	}
	return nil
}

// resolveCustomFields determines the active custom field column and
// definitions for r, checking CustomFieldsFunc, CustomFields, and any attached
// *orm.CustomFieldsBehavior on the scaffold's table.
func (s *Scaffold[E]) resolveCustomFields(ctx context.Context, r *request) (string, []orm.CustomFieldDef, *orm.CustomFieldsBehavior, error) {
	beh := s.findCustomFieldsBehavior()
	col := s.CustomFieldsColumn
	if col == "" && beh != nil {
		col = beh.ColumnName()
	}
	if col == "" {
		col = orm.DefaultCustomFieldsColumn
	}
	if !hasColumnNamed(r.columns, col) || slices.Contains(r.hidden, col) {
		return "", nil, beh, nil
	}

	if s.CustomFieldsFunc != nil {
		defs, err := s.CustomFieldsFunc(ctx, r.ctrl)
		if err != nil {
			return "", nil, beh, err
		}
		return col, defs, beh, nil
	}
	if len(s.CustomFields) > 0 {
		return col, s.CustomFields, beh, nil
	}
	if beh != nil {
		defs, err := beh.Definitions(ctx)
		if err != nil {
			return "", nil, beh, err
		}
		return col, defs, beh, nil
	}
	return "", nil, nil, nil
}

// customWritable reports whether the request may write the custom-fields
// column: custom fields are active and the column is in the request's
// field allowlist (the write allowlist of add and edit, without excluded
// fields, as BeforeScaffold narrowed it). Without it the form shows no
// custom field controls and submitted custom field values are ignored,
// like those of any other field the allowlist leaves out.
func (r *request) customWritable() bool {
	if len(r.customDefs) == 0 || r.customCol == "" {
		return false
	}
	return slices.ContainsFunc(r.fields, func(col schema.Column) bool { return col.Name == r.customCol })
}

// validateCustomFieldsIfManual runs custom field validation/normalization when
// Scaffold.CustomFields or Scaffold.CustomFieldsFunc is configured on a table
// that does not already have an orm.CustomFieldsBehavior attached.
func (s *Scaffold[E]) validateCustomFieldsIfManual(ctx context.Context, r *request, entity *E, isNew bool) (validation.Errors, error) {
	if len(r.customDefs) == 0 || r.customBehavior != nil {
		return nil, nil
	}
	beh := &orm.CustomFieldsBehavior{
		Column: r.customCol,
		Fields: r.customDefs,
	}
	return beh.ValidateAndNormalize(ctx, entity, isNew)
}

// customInputs builds typed Bootstrap HTML form controls for each active
// custom field definition, preserving submitted/current values and surfacing
// field-level validation errors attached to entity under "<col>.<key>".
func (s *Scaffold[E]) customInputs(r *request, entity *E) []CustomInput {
	if !r.customWritable() {
		return nil
	}
	values := map[string]any{}
	if entity != nil {
		if raw, ok := orm.ColumnValue(entity, r.customCol); ok {
			if parsed, err := orm.ParseCustomFields(raw); err == nil {
				values = parsed
			}
		}
	}
	isGetAdd := r.action == "add" && r.c != nil && r.c.Request() != nil && r.c.Request().Method() == "GET"

	var errs validation.Errors
	if h, ok := any(entity).(orm.ErrorHolder); ok {
		errs = h.Errors()
	}

	out := make([]CustomInput, 0, len(r.customDefs))
	for _, def := range r.customDefs {
		val, present := values[def.Key]
		if !present && isGetAdd && def.Default != nil {
			val = def.Default
		}
		fieldErrs := errs[r.customCol+"."+def.Key]
		out = append(out, CustomInput{
			Key:  def.Key,
			HTML: renderCustomFieldControl(r.customCol, def, val, fieldErrs),
		})
	}
	return out
}

func renderCustomFieldControl(col string, def orm.CustomFieldDef, val any, fieldErrs validation.FieldErrors) template.HTML {
	id := html.EscapeString(col + "_" + def.Key)
	name := html.EscapeString(col + "[" + def.Key + "]")
	label := html.EscapeString(def.DisplayLabel())
	invalidClass := ""
	if len(fieldErrs) > 0 {
		invalidClass = " is-invalid"
	}
	reqAttr := ""
	if def.Required {
		reqAttr = " required"
	}
	maxAttr := ""
	if def.MaxLength > 0 {
		maxAttr = fmt.Sprintf(` maxlength="%d"`, def.MaxLength)
	}
	strVal := customFieldDisplayValue(val)

	var b strings.Builder
	switch def.EffectiveType() {
	case orm.CustomFieldBool:
		checked := ""
		if customBoolTrue(val) {
			checked = " checked"
		}
		fmt.Fprintf(&b, `<div class="mb-3 form-check">`)
		fmt.Fprintf(&b, `<input type="hidden" name="%s" value="0">`, name)
		fmt.Fprintf(&b, `<input type="checkbox" class="form-check-input%s" name="%s" id="%s" value="1"%s>`, invalidClass, name, id, checked)
		fmt.Fprintf(&b, `<label class="form-check-label" for="%s">%s</label>`, id, label)
		writeCustomFieldErrors(&b, fieldErrs)
		b.WriteString(`</div>`)

	case orm.CustomFieldText:
		fmt.Fprintf(&b, `<div class="mb-3">`)
		fmt.Fprintf(&b, `<label class="form-label" for="%s">%s</label>`, id, label)
		fmt.Fprintf(&b, `<textarea class="form-control%s" name="%s" id="%s"%s%s>%s</textarea>`, invalidClass, name, id, reqAttr, maxAttr, html.EscapeString(strVal))
		writeCustomFieldErrors(&b, fieldErrs)
		b.WriteString(`</div>`)

	case orm.CustomFieldSelect:
		fmt.Fprintf(&b, `<div class="mb-3">`)
		fmt.Fprintf(&b, `<label class="form-label" for="%s">%s</label>`, id, label)
		fmt.Fprintf(&b, `<select class="form-select%s" name="%s" id="%s"%s>`, invalidClass, name, id, reqAttr)
		if !def.Required {
			b.WriteString(`<option value=""></option>`)
		}
		for _, opt := range def.Options {
			sel := ""
			if opt == strVal {
				sel = " selected"
			}
			escOpt := html.EscapeString(opt)
			fmt.Fprintf(&b, `<option value="%s"%s>%s</option>`, escOpt, sel, escOpt)
		}
		b.WriteString(`</select>`)
		writeCustomFieldErrors(&b, fieldErrs)
		b.WriteString(`</div>`)

	case orm.CustomFieldInt:
		fmt.Fprintf(&b, `<div class="mb-3">`)
		fmt.Fprintf(&b, `<label class="form-label" for="%s">%s</label>`, id, label)
		fmt.Fprintf(&b, `<input type="number" step="1" class="form-control%s" name="%s" id="%s" value="%s"%s>`, invalidClass, name, id, html.EscapeString(strVal), reqAttr)
		writeCustomFieldErrors(&b, fieldErrs)
		b.WriteString(`</div>`)

	case orm.CustomFieldDecimal:
		fmt.Fprintf(&b, `<div class="mb-3">`)
		fmt.Fprintf(&b, `<label class="form-label" for="%s">%s</label>`, id, label)
		fmt.Fprintf(&b, `<input type="number" step="any" class="form-control%s" name="%s" id="%s" value="%s"%s>`, invalidClass, name, id, html.EscapeString(strVal), reqAttr)
		writeCustomFieldErrors(&b, fieldErrs)
		b.WriteString(`</div>`)

	case orm.CustomFieldDate:
		fmt.Fprintf(&b, `<div class="mb-3">`)
		fmt.Fprintf(&b, `<label class="form-label" for="%s">%s</label>`, id, label)
		fmt.Fprintf(&b, `<input type="date" class="form-control%s" name="%s" id="%s" value="%s"%s>`, invalidClass, name, id, html.EscapeString(strVal), reqAttr)
		writeCustomFieldErrors(&b, fieldErrs)
		b.WriteString(`</div>`)

	default:
		fmt.Fprintf(&b, `<div class="mb-3">`)
		fmt.Fprintf(&b, `<label class="form-label" for="%s">%s</label>`, id, label)
		fmt.Fprintf(&b, `<input type="text" class="form-control%s" name="%s" id="%s" value="%s"%s%s>`, invalidClass, name, id, html.EscapeString(strVal), reqAttr, maxAttr)
		writeCustomFieldErrors(&b, fieldErrs)
		b.WriteString(`</div>`)
	}
	return template.HTML(b.String()) //nolint:gosec // all dynamic attributes and text are escaped via html.EscapeString
}

func writeCustomFieldErrors(b *strings.Builder, fieldErrs validation.FieldErrors) {
	for _, fe := range fieldErrs {
		fmt.Fprintf(b, `<div class="invalid-feedback">%s</div>`, html.EscapeString(fe.Message))
	}
}

func customFieldDisplayValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

func customBoolTrue(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	case json.Number:
		return strings.TrimSpace(x.String()) == "1"
	case int:
		return x == 1
	case int64:
		return x == 1
	case float64:
		return x == 1
	default:
		return false
	}
}

// expandCustomFieldsOnView replaces the raw JSON custom_fields column in rec
// with individual labeled Field entries for each registered CustomFieldDef.
func expandCustomFieldsOnView(rec *Record, col string, defs []orm.CustomFieldDef, entity any) {
	if len(defs) == 0 || col == "" {
		return
	}
	values := map[string]any{}
	if raw, ok := orm.ColumnValue(entity, col); ok {
		if parsed, err := orm.ParseCustomFields(raw); err == nil {
			values = parsed
		}
	}
	customFields := make([]Field, 0, len(defs))
	for _, def := range defs {
		val := customFieldDisplayValue(values[def.Key])
		customFields = append(customFields, Field{
			Name:  col + "." + def.Key,
			Label: def.DisplayLabel(),
			Value: val,
		})
	}
	replaced := false
	out := make([]Field, 0, len(rec.Fields)+len(customFields))
	for _, f := range rec.Fields {
		if f.Name == col {
			out = append(out, customFields...)
			replaced = true
			continue
		}
		out = append(out, f)
	}
	if !replaced {
		out = append(out, customFields...)
	}
	rec.Fields = out
}

func mergeValidationErrors(a, b validation.Errors) validation.Errors {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	out := validation.Errors{}
	for k, v := range a {
		out[k] = append(out[k], v...)
	}
	for k, v := range b {
		out[k] = append(out[k], v...)
	}
	return out
}
