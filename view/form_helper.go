package view

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/form"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/validation"
)

// ErrOddOptions is returned by a FormHelper method given an option name
// without a value.
var ErrOddOptions = errors.New("form options come in name, value pairs")

// FormHelper builds HTML forms, CakePHP's FormHelper. A template reaches
// the view's helper with the `form` function:
//
//	{{(form).Create .user}}
//	{{(form).Control "email"}}
//	{{(form).Control "password"}}
//	{{(form).Button "Register"}}
//	{{(form).End}}
//
// Options are name, value pairs of strings, as CakePHP's options arrays:
// {{(form).Create .user "url" "/users/login"}}. Every value written into
// the HTML is escaped. The helper of a view keeps the context of the open
// form between Create and End, so a View renders forms one at a time.
// With "escape" false, controls disable escaping of every attribute value,
// including names, ids and values; use it only with trusted content.
//
// The markup comes from the templates of the application's template set
// (see TemplateSet and Templates.UseTemplateSet): CakePHP's by default.
type FormHelper struct {
	view        *View
	request     *cakehttp.ServerRequest
	context     any
	formContext FormContextInterface
	// vars looks up the view's variables, for the options of selects.
	vars func(name string) (any, bool)
	// templater holds the set's compiled templates. It is shared by every
	// view of the application unless ownTemplater is true.
	templater              *StringTemplate
	ownTemplater           bool
	savedTemplater         *StringTemplate
	savedOwnTemplater      bool
	hasSavedTemplates      bool
	contextFactory         *ContextFactory
	widgetLocator          *WidgetLocator
	valueSources           []string
	savedValueSources      []string
	hasSavedValueSources   bool
	idPrefix               string
	nestedCheckboxAndRadio *bool
	formProtector          *form.FormProtector
	formAction             string
	unlockedFields         []string
}

// newFormHelper returns the helper of a view rendering for req (nil when
// the view has no request) with the view variables vars and the templates
// of templater.
func newFormHelper(req *cakehttp.ServerRequest, vars func(string) (any, bool), templater *StringTemplate) *FormHelper {
	return &FormHelper{request: req, vars: vars, templater: templater}
}

// format fills the template name. Every name the helper formats is one of
// DefaultFormTemplates, which every set extends and protects from removal
// at registration (including helper clones), so Format cannot fail.
func (f *FormHelper) format(name string, data map[string]any) string {
	out, _ := f.templates().Format(name, data)
	return out
}

// templates is the helper's templates; a zero FormHelper has the default
// set's.
func (f *FormHelper) templates() *StringTemplate {
	if f.templater == nil {
		return defaultSet().form
	}
	return f.templater
}

// class returns the class entry name of the template set ("" when the set
// has none).
func (f *FormHelper) class(name string) string {
	c, _ := f.templates().Get(name)
	return c
}

// controlClass is the class entry for a control of type kind.
func controlClass(kind string) string {
	switch kind {
	case "hidden":
		return ""
	case "select", "textarea", "checkbox", "radio", "range", "file":
		return kind + "Class"
	}
	return "inputClass"
}

// options turns name, value pairs into an ordered list.
func options(pairs []string) ([][2]string, error) {
	if len(pairs)%2 != 0 {
		return nil, fmt.Errorf("%w: %q", ErrOddOptions, pairs)
	}
	out := make([][2]string, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, [2]string{pairs[i], pairs[i+1]})
	}
	return out, nil
}

// ErrControlType is returned by Control for options it cannot write with
// the control type asked for (checkbox lists are not ported yet).
var ErrControlType = errors.New("form control type not supported")

// parsedOptions are the options of Control, Checkbox and Radio.
type parsedOptions struct {
	// list holds the string options in their order; a boolean value is
	// "true" or "false".
	list [][2]string
	// choices is the "options" option, of any type Select takes.
	choices    any
	hasChoices bool
	// noLabel is a "label" option of false (a bool): no label at all.
	noLabel bool
	// noRequired is a "required" option of false (a bool): suppress validator-inferred required.
	noRequired bool
}

// controlOptions splits Control's options: name, value pairs whose values
// are strings, ints (written in decimal, as PHP's 'checked' => 1) or
// booleans (PHP's true and false; "label" false means no label), except "options", whose value is a select's options of any type.
func controlOptions(pairs []any) (parsedOptions, error) {
	var out parsedOptions
	if len(pairs)%2 != 0 {
		return out, fmt.Errorf("%w: %q", ErrOddOptions, pairs)
	}
	for i := 0; i < len(pairs); i += 2 {
		name, ok := pairs[i].(string)
		if !ok {
			return out, fmt.Errorf("%w: option name %v is a %T, not a string", ErrOddOptions, pairs[i], pairs[i])
		}
		if name == "options" {
			out.choices, out.hasChoices = pairs[i+1], true
			continue
		}
		switch value := pairs[i+1].(type) {
		case string:
			setOption(&out.list, name, value)
		case int:
			setOption(&out.list, name, strconv.Itoa(value))
		case bool:
			if name == "label" && !value {
				out.noLabel = true
				continue
			}
			if name == "required" {
				if value {
					setOption(&out.list, name, "required")
					out.noRequired = false
				} else {
					take(&out.list, name)
					out.noRequired = true
				}
				continue
			}
			setOption(&out.list, name, strconv.FormatBool(value))
		default:
			return out, fmt.Errorf("%w: the value of %q is a %T, not a string or bool", ErrOddOptions, name, pairs[i+1])
		}
	}
	return out, nil
}

// setOption updates an existing option of the same name in place (so later
// values override earlier defaults without emitting duplicate HTML
// attributes) or appends it when not present.
func setOption(opts *[][2]string, name, value string) {
	for i := range *opts {
		if (*opts)[i][0] == name {
			if name == "class" && (*opts)[i][1] != "" && value != "" {
				(*opts)[i][1] += " " + value
			} else {
				(*opts)[i][1] = value
			}
			return
		}
	}
	*opts = append(*opts, [2]string{name, value})
}

// take removes the option name and returns its value.
func take(opts *[][2]string, name string) (string, bool) {
	for i, o := range *opts {
		if o[0] == name {
			*opts = append((*opts)[:i], (*opts)[i+1:]...)
			return o[1], true
		}
	}
	return "", false
}

// Create opens a form for context, FormHelper::create: an entity (a
// struct of the ORM, or a pointer to one) whose fields fill the controls,
// or nil. Options:
//   - "type": post, get, put, patch, delete or file; post for a new
//     entity, put for one with a primary key. A file form is multipart
//     and posts as a new or an existing entity would (with a hidden
//     _method of POST or PUT).
//   - "method": an alias of "type" that wins over it.
//   - "enctype": the form's encoding type.
//   - "encoding": the accept-charset attribute (utf-8 by default; empty
//     leaves it out).
//   - "url": the action; the current request target by default.
//
// Any other option is an attribute of the form tag. Forms that are not
// GET carry the request's CSRF token in a hidden _csrfToken field, and
// every form but a plain POST or GET a hidden _method field.
func (f *FormHelper) Create(context any, opts ...string) (template.HTML, error) {
	list, err := options(opts)
	if err != nil {
		return "", err
	}
	f.context = context
	f.formContext = f.resolveFormContext(context)
	f.formProtector = f.formProtectorFromRequest()
	f.unlockedFields = nil
	if prefix, ok := take(&list, "idPrefix"); ok {
		f.idPrefix = prefix
	}
	kind, ok := take(&list, "type")
	if method, hasMethod := take(&list, "method"); hasMethod {
		kind, ok = method, true
	}
	if !ok {
		kind = "put"
		if f.formContext.IsCreate() {
			kind = "post"
		}
	}
	kind = strings.ToLower(kind)
	action, ok := take(&list, "url")
	if !ok && f.request != nil {
		action = f.request.RequestTarget()
	}
	f.formAction = action
	encoding, ok := take(&list, "encoding")
	if !ok {
		encoding = "utf-8"
	}
	enctype, hasEnctype := take(&list, "enctype")
	var tag [][2]string
	method, isFile := "post", kind == "file"
	switch kind {
	case "get":
		method = "get"
	case "file":
		tag = append(tag, [2]string{"enctype", "multipart/form-data"})
		kind = "put"
		if f.formContext.IsCreate() {
			kind = "post"
		}
		if !hasEnctype {
			break
		}
		tag[0][1] = strings.ToLower(enctype)
		hasEnctype = false
	case "post", "put", "patch", "delete":
	default:
		return "", fmt.Errorf("form type %q: want post, get, put, patch, delete or file", kind)
	}
	tag = append(tag, [2]string{"method", method})
	if hasEnctype {
		tag = append(tag, [2]string{"enctype", strings.ToLower(enctype)})
	}
	if encoding != "" {
		tag = append(tag, [2]string{"accept-charset", encoding})
	}
	tag = append(tag, list...)
	tag = append(tag, [2]string{"action", action})

	var hidden strings.Builder
	if isFile || kind != "post" && kind != "get" {
		hidden.WriteString(f.hiddenInput("_method", strings.ToUpper(kind)))
	}
	if method != "get" {
		hidden.WriteString(f.csrfField())
	}
	out := f.format("formStart", map[string]any{"attrs": FormatAttributes(tag)})
	if hidden.Len() > 0 {
		block := [][2]string{{"hidden", "hidden"}}
		if c := f.class("hiddenClass"); c != "" {
			block = [][2]string{{"class", c}}
		}
		out += f.format("hiddenBlock", map[string]any{"attrs": FormatAttributes(block), "content": hidden.String()})
	}
	return template.HTML(out), nil //nolint:gosec // every value is escaped by FormatAttributes
}

// hiddenInput is a hidden input with an escaped name and value.
func (f *FormHelper) hiddenInput(name, value string) string {
	return f.format("input", map[string]any{
		"type": "hidden", "name": html.EscapeString(name),
		"attrs": FormatAttributes([][2]string{{"value", value}}),
	})
}

// csrfField is _csrfField: the request's salted CSRF token, if it has one.
func (f *FormHelper) csrfField() string {
	if f.request == nil {
		return ""
	}
	token, _ := f.request.Attribute(cakehttp.CsrfAttribute)
	s, _ := token.(string)
	if s == "" {
		return ""
	}
	return f.hiddenInput("_csrfToken", s)
}

// End closes the form, FormHelper::end, writing any FormProtector token
// fields and resetting its context.
func (f *FormHelper) End() template.HTML {
	var tokenHTML string
	if f.formProtector != nil {
		if s, err := f.Secure(nil); err == nil {
			tokenHTML = string(s)
		}
	}
	f.context = nil
	f.formContext = nil
	f.formProtector = nil
	f.unlockedFields = nil
	if f.hasSavedTemplates {
		f.templater = f.savedTemplater
		f.ownTemplater = f.savedOwnTemplater
		f.savedTemplater = nil
		f.hasSavedTemplates = false
	}
	if f.hasSavedValueSources {
		f.valueSources = f.savedValueSources
		f.savedValueSources = nil
		f.hasSavedValueSources = false
	}
	return template.HTML(tokenHTML + f.format("formEnd", nil)) //nolint:gosec // a template of the application's set
}

// Control returns a labelled input for field inside its container div,
// FormHelper::control. Unless the "type" option gives it, the input type
// is guessed as _inputType does: hidden for the primary key of the form's
// entity, select for a field ending in "_id", then checkbox when the
// "checked" option is given, select when "options" is, password, tel or
// email by the field's name, textarea when "rows" or "cols" is given,
// checkbox for a bool property of the entity, text otherwise. Options are
// strings or booleans: "type", "label" (the label text; the humanized
// field name by default; false for no label), "id", "value"; any other
// option is an attribute of the input. The value comes from the request
// data first, then from the form's entity. The template set may give the
// control a class for its kind (inputClass, selectClass, ...) and its
// label one (labelClass); a field with errors gets the set's errorClass.
// A set may have templates for one type: <type>Container,
// <type>ContainerError and <type>FormGroup (checkboxFormGroup).
//
// A checkbox (see Checkbox for its options) is nested in its label, the
// nestingLabel template, with its hidden input before the label. A radio
// set (type "radio", see Radio) takes its choices from "options" or the
// view variable a select would read; the control's label names the group
// and has no for attribute.
//
// A select is made as _magicOptions does: when the type is not given or
// is "select", and the view has a variable named after the field
// (supplier_id reads "suppliers", tags._ids reads "tags") that holds
// select options, the control is a select of those options; a field
// ending in "._ids" without a type is a multiple select. See Select for
// the options a select takes ("empty", "multiple").
//
// The "options" option gives a select's options themselves (any type
// Select takes, often a view variable: {{(form).Control "parent_id"
// "options" .parentCategories}}), as CakePHP's 'options' key does: the
// control is a select whatever its name (a radio set with type "radio"),
// and no view variable is read. It is the one option whose value is
// neither a string nor a bool.
func (f *FormHelper) Control(field string, opts ...any) (template.HTML, error) {
	co, err := controlOptions(opts)
	if err != nil {
		return "", err
	}
	list, choices, hasChoices := co.list, co.choices, co.hasChoices
	kind, explicit := take(&list, "type")
	if !explicit {
		kind = f.inputType(field, list, hasChoices)
	}
	if kind == "datetime" {
		kind = "datetime-local"
	}
	isSelect := hasChoices && kind == "select"
	switch {
	case hasChoices && explicit && kind != "select" && kind != "radio":
		return "", fmt.Errorf("%w: options for a control of type %q", ErrControlType, kind)
	case !hasChoices:
		choices, isSelect = f.magicOptions(field, kind, explicit)
	}
	if isSelect {
		kind = "select"
		if !explicit && strings.HasSuffix(field, "._ids") {
			if m, ok := take(&list, "multiple"); !ok || isTrue(m) {
				list = append(list, [2]string{"multiple", "true"})
			}
		}
	}
	label, hasLabel := take(&list, "label")
	if !hasLabel {
		label = labelText(field)
	}
	id := f.DomId(field)
	if given, ok := take(&list, "id"); ok {
		id = given
	}
	isReq := false
	if _, hasReq := lookup(list, "required"); hasReq {
		if r, _ := lookup(list, "required"); isTrue(r) {
			isReq = true
		}
	} else if !co.noRequired && kind != "hidden" && f.formContext != nil {
		if req := f.formContext.IsRequired(field); req != nil && *req {
			isReq = true
			list = append(list, [2]string{"required", "required"})
		}
	}
	if _, hasMaxLen := lookup(list, "maxlength"); !hasMaxLen {
		if ml := f.maxLengthForControl(field, kind); ml > 0 {
			list = append(list, [2]string{"maxlength", strconv.Itoa(ml)})
		}
	}
	fieldError := kind != "hidden" && f.IsFieldError(field)
	if kind != "select" {
		addClass(&list, f.class(controlClass(kind)))
	}
	if fieldError {
		addClass(&list, f.class("errorClass"))
		list = append(list, [2]string{"aria-invalid", "true"})
		// aria-describedby only when the error message will carry that id
		// and the error container shows it.
		if f.templateHas("error", "{{id}}") && f.templateHas("inputContainerError", "{{error}}") {
			list = append(list, [2]string{"aria-describedby", errorID(field)})
		}
	}
	if placeholder, ok := lookup(list, "placeholder"); ok && co.noLabel && kind != "hidden" {
		// Without a label the placeholder is the control's accessible name.
		if _, given := lookup(list, "aria-label"); !given {
			list = append(list, [2]string{"aria-label", placeholder})
		}
	}
	attrs := append([][2]string{{"id", id}}, list...)
	var input, labelHTML string
	switch kind {
	case "select":
		// maxlength is not a valid HTML attribute on <select> or checkbox groups.
		take(&attrs, "maxlength")
		if mult, ok := lookup(attrs, "multiple"); ok && mult == "checkbox" {
			take(&attrs, "multiple")
			mOpts := map[string]any{}
			for _, a := range attrs {
				mOpts[a[0]] = a[1]
			}
			input = string(f.MultiCheckbox(field, choices, mOpts))
			if f.formProtector != nil {
				f.formProtector.AddField(field, true, nil)
			}
		} else {
			if input, err = f.selectHTML(field, choices, attrs); err != nil {
				return "", err
			}
			if f.formProtector != nil {
				if dis, ok := lookup(attrs, "disabled"); !ok || !isTrue(dis) {
					f.formProtector.AddField(field, true, nil)
				}
			}
		}
	case "year":
		yOpts := map[string]any{}
		for _, a := range attrs {
			yOpts[a[0]] = a[1]
		}
		yr, err := f.Year(field, yOpts)
		if err != nil {
			return "", err
		}
		input = string(yr)
		if f.formProtector != nil {
			f.formProtector.AddField(field, true, nil)
		}
	case "radio":
		// The buttons have their own labels; the control's label names
		// the group and points at no input.
		if input, err = f.radioHTML(field, choices, attrs, false); err != nil {
			return "", err
		}
		if f.formProtector != nil {
			if dis, ok := lookup(attrs, "disabled"); !ok || !isTrue(dis) {
				f.formProtector.AddField(field, true, nil)
			}
		}
	case "checkbox":
		// The box is nested in its label (nestedCheckboxAndRadio), with the
		// hidden input before the label unless hiddenField was given.
		_, splitHidden := lookup(attrs, "hiddenField")
		hidden, box := f.checkboxParts(field, attrs)
		if f.formProtector != nil {
			if dis, ok := lookup(attrs, "disabled"); !ok || !isTrue(dis) {
				f.formProtector.AddField(field, true, nil)
			}
		}
		if co.noLabel {
			labelHTML = hidden + box
		} else if !f.isNestedCheckboxAndRadio() {
			input = hidden + box
			var labelAttrs [][2]string
			labelAttrs = append(labelAttrs, [2]string{"for", id})
			if c := f.class("labelClass"); c != "" {
				labelAttrs = append(labelAttrs, [2]string{"class", c})
			}
			labelHTML = f.format("label", map[string]any{"attrs": FormatAttributes(labelAttrs), "text": html.EscapeString(label)})
		} else {
			if splitHidden {
				hidden, box = "", hidden+box
			}
			labelHTML = f.nestingLabel(id, hidden, box, html.EscapeString(label))
		}
	case "file":
		if f.formProtector != nil {
			f.formProtector.AddField(field, true, nil)
		}
		name := fieldName(field)
		if m, ok := lookup(attrs, "multiple"); ok && isTrue(m) && !strings.HasSuffix(name, "[]") {
			name += "[]"
		}
		input = f.format("file", map[string]any{"name": html.EscapeString(name), "attrs": FormatAttributes(attrs)})
	default:
		value, hasValue := take(&attrs, "value")
		if !hasValue && kind != "password" {
			// A password is never written back into the page.
			value, hasValue = f.sourceValue(field, kind)
		}
		if hasValue && kind != "textarea" {
			attrs = append(attrs, [2]string{"value", value})
		}
		data := map[string]any{"type": html.EscapeString(kind), "name": html.EscapeString(fieldName(field)), "attrs": FormatAttributes(attrs)}
		if f.formProtector != nil {
			if dis, ok := lookup(attrs, "disabled"); !ok || !isTrue(dis) {
				if kind == "hidden" {
					f.formProtector.AddField(field, true, value)
				} else {
					f.formProtector.AddField(field, true, nil)
				}
			}
		}
		switch kind {
		case "textarea":
			data["value"] = html.EscapeString(value)
			input = f.format("textarea", data)
		case "hidden":
			return template.HTML(f.format("input", data)), nil //nolint:gosec // escaped
		default:
			input = f.format("input", data)
		}
	}
	if kind != "checkbox" && !co.noLabel {
		var labelAttrs [][2]string
		if kind != "radio" {
			labelAttrs = [][2]string{{"for", id}}
		}
		if c := f.class("labelClass"); c != "" {
			labelAttrs = append(labelAttrs, [2]string{"class", c})
		}
		labelHTML = f.format("label", map[string]any{"attrs": FormatAttributes(labelAttrs), "text": html.EscapeString(label)})
	}
	var errorHTML string
	if fieldError {
		errorHTML = string(f.Error(field))
	}
	content := f.format(f.typedTemplate(kind+"FormGroup", "formGroup"), map[string]any{"label": labelHTML, "input": input, "error": errorHTML})
	reqClass := ""
	if isReq {
		if rc := f.class("requiredClass"); rc != "" {
			reqClass = " " + html.EscapeString(rc)
		}
	}
	data := map[string]any{"containerClass": html.EscapeString(f.class("containerClass")), "type": html.EscapeString(kind), "required": reqClass, "content": content, "inputId": html.EscapeString(id)}
	suffix := ""
	if fieldError {
		suffix = "Error"
		data["error"] = errorHTML
	}
	container := f.typedTemplate(kind+"Container"+suffix, "inputContainer"+suffix)
	return template.HTML(f.format(container, data)), nil //nolint:gosec // every value is escaped
}

// templateHas reports whether the set's template name contains text.
func (f *FormHelper) templateHas(name, text string) bool {
	t, _ := f.templates().Get(name)
	return strings.Contains(t, text)
}

// typedTemplate is the template name when the set has it (a template for
// one control type, such as checkboxContainer), else fallback.
func (f *FormHelper) typedTemplate(name, fallback string) string {
	if t, ok := f.templates().Get(name); ok && t != "" {
		return name
	}
	return fallback
}

// magicOptions is _magicOptions with _optionsOptions: the options of a
// select taken from the view variable named after field, and whether the
// control is a select. A type given as anything but "select" is kept; a
// guessed text or number control with such a variable becomes a select;
// a select (a field ending in "_id") stays one even without options, and
// so does a field ending in "._ids" whose type was not given. A radio
// control reads the variable too and stays a radio set.
func (f *FormHelper) magicOptions(field, kind string, explicit bool) (any, bool) {
	isSelect := kind == "select" || !explicit && strings.HasSuffix(field, "._ids")
	if kind != "radio" && (explicit && kind != "select" || kind != "select" && kind != "text" && kind != "number") {
		return nil, isSelect
	}
	name, pluralize := field, true
	if before, ok := strings.CutSuffix(name, "._ids"); ok {
		name, pluralize = before, false
	} else {
		name = strings.TrimSuffix(name, "_id")
	}
	name = name[strings.LastIndexByte(name, '.')+1:]
	if pluralize {
		name = utility.Pluralize(name)
	}
	if f.vars != nil {
		if v, ok := f.vars(utility.Variable(name)); ok && v != nil {
			if _, err := selectOptions(v); err == nil {
				return v, kind != "radio"
			}
		}
	}
	return nil, isSelect
}

// Option is one option of a select: the value sent and the text shown.
type Option struct {
	Value, Text string
}

// ErrSelectOptions is returned for select options of a type the helper
// does not take.
var ErrSelectOptions = errors.New("select options must be []view.Option, []orm.ListEntry, []string or map[string]string")

// selectOptions turns the options of a select into a list: []Option as
// given, []orm.ListEntry (Table.FindList) as key and value, []string with
// their indexes as values (a PHP list), map[string]string sorted by key.
func selectOptions(choices any) ([]Option, error) {
	switch c := choices.(type) {
	case nil:
		return nil, nil
	case []Option:
		return c, nil
	case []orm.ListEntry:
		out := make([]Option, len(c))
		for i, e := range c {
			out[i] = Option{Value: text(e.Key), Text: text(e.Value)}
		}
		return out, nil
	case []string:
		out := make([]Option, len(c))
		for i, t := range c {
			out[i] = Option{Value: fmt.Sprint(i), Text: t}
		}
		return out, nil
	case map[string]string:
		keys := slices.Sorted(maps.Keys(c))
		out := make([]Option, len(keys))
		for i, k := range keys {
			out[i] = Option{Value: k, Text: c[k]}
		}
		return out, nil
	}
	return nil, fmt.Errorf("%w, not %T", ErrSelectOptions, choices)
}

// text writes a value as a form shows it: nil as "".
func text(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case json.RawMessage:
		return string(v)
	case *json.RawMessage:
		if v == nil {
			return ""
		}
		return string(*v)
	case []byte:
		return string(v)
	}
	return fmt.Sprint(v)
}

// isTrue reads a boolean option as PHP would read "true", "1" or the
// attribute's own name.
func isTrue(v string) bool {
	return v != "" && v != "false" && v != "0"
}

// Select returns a select element for field, FormHelper::select, with
// choices as its options (see Option for the types it takes). Options:
// "empty" (an empty first option: "true" for one without text, or its
// text), "multiple" ("true" or "multiple": the name gets "[]" and a hidden
// empty input before it sends an empty list when nothing is chosen),
// "value" (the selected value; by default the request data, then the
// form's entity, as for Control); any other option is an attribute of
// the select. Option texts and values are escaped. The template set may
// give selects a class (selectClass).
func (f *FormHelper) Select(field string, choices any, opts ...string) (template.HTML, error) {
	list, err := options(opts)
	if err != nil {
		return "", err
	}
	out, err := f.selectHTML(field, choices, list)
	return template.HTML(out), err //nolint:gosec // every value is escaped
}

// selectHTML is Select with parsed options.
func (f *FormHelper) selectHTML(field string, choices any, list [][2]string) (string, error) {
	opts, err := selectOptions(choices)
	if err != nil {
		return "", err
	}
	multiple := false
	if m, ok := take(&list, "multiple"); ok {
		multiple = isTrue(m)
	}
	empty, hasEmpty := take(&list, "empty")
	if hasEmpty && empty == "false" {
		hasEmpty = false
	} else if empty == "true" {
		empty = ""
	}
	var selected []string
	if v, ok := take(&list, "value"); ok {
		selected = []string{v}
	} else {
		selected = f.sourceValues(field)
	}
	addClass(&list, f.class("selectClass"))
	name := html.EscapeString(fieldName(field))
	// A multiple select sends an empty list through a hidden input unless
	// hiddenField is false.
	writeHidden := multiple
	if h, ok := take(&list, "hiddenField"); ok && !isTrue(h) {
		writeHidden = false
	}
	var b strings.Builder
	if writeHidden {
		hidden := [][2]string{{"value", ""}}
		for _, a := range list {
			if a[0] == "form" {
				hidden = append(hidden, a)
			}
		}
		b.WriteString(f.format("input", map[string]any{"type": "hidden", "name": name, "attrs": FormatAttributes(hidden)}))
	}
	var content strings.Builder
	if hasEmpty {
		content.WriteString(f.format("option", map[string]any{"value": "", "text": html.EscapeString(empty)}))
	}
	for _, o := range opts {
		var optAttrs [][2]string
		if slices.Contains(selected, o.Value) {
			optAttrs = [][2]string{{"selected", "selected"}}
		}
		content.WriteString(f.format("option", map[string]any{
			"value": html.EscapeString(o.Value), "attrs": FormatAttributes(optAttrs), "text": html.EscapeString(o.Text),
		}))
	}
	tmpl := "select"
	if multiple {
		tmpl = "selectMultiple"
	}
	b.WriteString(f.format(tmpl, map[string]any{"name": name, "attrs": FormatAttributes(list), "content": content.String()}))
	return b.String(), nil
}

// fieldErrorer is a form context that has validation errors: an ORM
// entity that embeds orm.Entity.
type fieldErrorer interface {
	FieldErrors(field string) validation.FieldErrors
}

// fieldErrors returns the messages of the context's errors for field,
// EntityContext::error: a dotted field's are read from the entity at its
// path (contextErrors); a "._ids" field's are the association's.
func (f *FormHelper) fieldErrors(field string) []string {
	clean := strings.TrimSuffix(field, "._ids")
	if f.formContext != nil {
		return f.formContext.Error(clean)
	}
	return contextErrors(f.context, clean).Messages()
}

// errorID is the id of field's error element, which a control's
// aria-describedby names: a "._ids" field's is its association's
// (tags._ids -> tags-error), as FormHelper::error strips the suffix.
func errorID(field string) string {
	return domID(strings.TrimSuffix(field, "._ids")) + "-error"
}

// IsFieldError reports whether the form's context has an error for
// field, FormHelper::isFieldError.
func (f *FormHelper) IsFieldError(field string) bool {
	return len(f.fieldErrors(field)) > 0
}

// Error returns the error messages of field, FormHelper::error: "" when
// it has none, else the "error" template with the id "<field id>-error"
// (which Control points aria-describedby at) around one message, or
// several as an errorList of errorItems. Messages are escaped.
func (f *FormHelper) Error(field string) template.HTML {
	messages := f.fieldErrors(field)
	if len(messages) == 0 {
		return ""
	}
	content := html.EscapeString(messages[0])
	if len(messages) > 1 {
		var items strings.Builder
		for _, m := range messages {
			items.WriteString(f.format("errorItem", map[string]any{"text": html.EscapeString(m)}))
		}
		content = f.format("errorList", map[string]any{"content": items.String()})
	}
	return template.HTML(f.format("error", map[string]any{"id": html.EscapeString(errorID(field)), "inputId": html.EscapeString(f.DomId(field)), "content": content})) //nolint:gosec // every value is escaped
}

// addClass appends class to the "class" option, FormHelper::addClass.
func addClass(opts *[][2]string, class string) {
	if class == "" {
		return
	}
	for i, o := range *opts {
		if o[0] == "class" {
			(*opts)[i][1] = AddClassNames(o[1], class)
			return
		}
	}
	*opts = append(*opts, [2]string{"class", class})
}

// Button returns a submit button, FormHelper::button. Options are
// attributes; "type" defaults to submit and is written first. A button
// given no class has the template set's buttonClass. Option "confirm" is
// a question the reader must confirm before the button acts: it is kept
// in data-confirm-message, with the confirmJs template as the onclick
// handler (none in the bootstrap set, whose pages load ConfirmScript).
func (f *FormHelper) Button(title string, opts ...string) (template.HTML, error) {
	list, err := options(opts)
	if err != nil {
		return "", err
	}
	kind, ok := take(&list, "type")
	if !ok {
		kind = "submit"
	}
	confirm, _ := take(&list, "confirm")
	list = append([][2]string{{"type", kind}}, list...)
	if _, hasClass := lookup(list, "class"); !hasClass {
		if c := f.class("buttonClass"); c != "" {
			list = append(list, [2]string{"class", c})
		}
	}
	if confirm != "" {
		list = append(list, [2]string{"data-confirm-message", confirm})
		if onClick := f.confirmJS(confirm, "", confirmCode("return true;", "return false;")); onClick != "" {
			list = append(list, [2]string{"onclick", onClick})
		}
	}
	return template.HTML(f.format("button", map[string]any{"attrs": FormatAttributes(list), "text": html.EscapeString(title)})), nil //nolint:gosec // escaped
}

// lookup returns the value of the option name.
func lookup(opts [][2]string, name string) (string, bool) {
	for _, o := range opts {
		if o[0] == name {
			return o[1], true
		}
	}
	return "", false
}

// PostButton returns a form of its own holding one button that sends a
// POST request to url, FormHelper::postButton. Unlike PostLink it needs
// no script, so it works under a Content-Security-Policy that forbids
// inline handlers; pages use it for actions that change data (delete).
// Options: "method" (the form's type, as Create's "type": post by
// default, put, patch or delete add a hidden _method field), options
// named "form.<attribute>" (attributes of the form tag, CakePHP's 'form'
// array: "form.class" "d-inline"), options named "data.<field>" (a hidden
// field; the field is in dot notation, "data.one.two" is one[two], as
// postButton flattens its 'data' array); any other option goes to Button.
// The form carries the request's CSRF token. The form's context is reset,
// so do not call PostButton inside another form.
func (f *FormHelper) PostButton(title, url string, opts ...string) (template.HTML, error) {
	list, err := options(opts)
	if err != nil {
		return "", err
	}
	formOpts := []string{"type", "post"}
	if m, ok := take(&list, "method"); ok {
		formOpts[1] = m
	}
	var hidden strings.Builder
	var dataFields [][2]string
	var button []string
	action := url
	for _, o := range list {
		if attr, ok := strings.CutPrefix(o[0], "form."); ok {
			if attr == "url" {
				action = o[1]
			} else {
				formOpts = append(formOpts, attr, o[1])
			}
			continue
		}
		if field, ok := strings.CutPrefix(o[0], "data."); ok {
			dataFields = append(dataFields, [2]string{field, o[1]})
			hidden.WriteString(f.hiddenInput(fieldName(field), o[1]))
			continue
		}
		button = append(button, o[0], o[1])
	}
	start, err := f.Create(nil, append(formOpts, "url", action)...)
	if err != nil {
		return "", err
	}
	if f.formProtector != nil {
		for _, df := range dataFields {
			f.formProtector.AddField(df[0], true, df[1])
		}
	}
	b, err := f.Button(title, button...)
	if err != nil {
		return "", err
	}
	return start + template.HTML(hidden.String()) + b + f.End(), nil //nolint:gosec // every value is escaped by hiddenInput
}

// DeleteLink returns a link that sends a DELETE request via a hidden form,
// FormHelper::deleteLink.
func (f *FormHelper) DeleteLink(title, url string, opts ...string) (template.HTML, error) {
	return f.PostLink(title, url, append([]string{"method", "DELETE"}, opts...)...)
}

// PostLink returns a link that sends a POST request, FormHelper::postLink.
func (f *FormHelper) PostLink(title, url string, opts ...string) (template.HTML, error) {
	list, err := options(opts)
	if err != nil {
		return "", err
	}
	method := "POST"
	if m, ok := take(&list, "method"); ok && m != "" {
		method = strings.ToUpper(m)
	}
	confirm, _ := take(&list, "confirm")
	blockOpt, _ := take(&list, "block")
	escapeTitle := true
	if et, ok := take(&list, "escapeTitle"); ok {
		escapeTitle = isTrue(et)
	}
	name, err := postFormName()
	if err != nil {
		return "", err
	}
	formAttrs := [][2]string{{"name", name}, {"method", "post"}, {"hidden", "hidden"}}
	if target, ok := take(&list, "target"); ok {
		formAttrs = append(formAttrs, [2]string{"target", target})
	}
	formAttrs = append(formAttrs, [2]string{"action", url})

	var dataHidden strings.Builder
	var dataFields [][2]string
	var linkAttrs [][2]string
	for _, o := range list {
		if field, ok := strings.CutPrefix(o[0], "data."); ok {
			dataFields = append(dataFields, [2]string{field, o[1]})
			dataHidden.WriteString(f.hiddenInput(fieldName(field), o[1]))
			continue
		}
		linkAttrs = append(linkAttrs, o)
	}

	var tokenHTML string
	if fp := f.formProtectorFromRequest(); fp != nil {
		// Build a fresh protector for the standalone postLink form without mutating an outer form.
		linkFP := form.NewFormProtector(f.isDebugSecurity())
		linkFP.AddField("_method", true, method)
		for _, df := range dataFields {
			linkFP.AddField(df[0], true, df[1])
		}
		sessionID := ""
		if f.request != nil && f.request.Session() != nil {
			sessionID = f.request.Session().ID()
		}
		if td, terr := linkFP.BuildTokenData(url, sessionID); terr == nil {
			var tb strings.Builder
			keys := []string{"fields", "unlocked"}
			if f.isDebugSecurity() {
				keys = append(keys, "debug")
			}
			for _, key := range keys {
				if val, ok := td[key]; ok {
					tb.WriteString(f.hiddenInput("_Token["+key+"]", fmt.Sprint(val)))
				}
			}
			if tb.Len() > 0 {
				tokenHTML = tb.String()
			}
		}
	}

	formHTML := f.format("formStart", map[string]any{"attrs": FormatAttributes(formAttrs)}) +
		f.hiddenInput("_method", method) + f.csrfField() + dataHidden.String() + tokenHTML + f.format("formEnd", nil)

	out := formHTML
	if blockOpt != "" && blockOpt != "false" {
		blockName := blockOpt
		if blockName == "true" {
			blockName = "postLink"
		}
		if f.view != nil {
			_ = f.view.Append(blockName, formHTML)
			out = ""
		}
	}

	var cspNonce string
	if f.request != nil {
		if raw, ok := f.request.Attribute("cspScriptNonce"); ok {
			cspNonce, _ = raw.(string)
		}
	}

	submit := "document." + name + ".requestSubmit();"
	onClick := submit + " event.returnValue = false; return false;"
	if confirm != "" {
		linkAttrs = append(linkAttrs, [2]string{"data-confirm-message", confirm})
		// A set whose confirmJs is empty leaves the question to
		// ConfirmScript; the link still needs its handler to submit.
		if js := f.confirmJS(confirm, name, confirmCode(submit, "")+"event.returnValue = false; return false;"); js != "" {
			onClick = js
		}
	}

	linkTitle := title
	if escapeTitle {
		linkTitle = html.EscapeString(title)
	}
	link := append([][2]string{{"href", "#"}}, linkAttrs...)
	if cspNonce != "" {
		link = append(link, [2]string{"data-postlink-id", name})
		out += "<a" + FormatAttributes(link) + ">" + linkTitle + "</a>"
		script := fmt.Sprintf(`<script nonce="%s">document.querySelector('[data-postlink-id="%s"]').addEventListener('click',function(event){%s});</script>`,
			html.EscapeString(cspNonce), html.EscapeString(name), onClick)
		out += script
	} else {
		link = append(link, [2]string{"onclick", onClick})
		out += "<a" + FormatAttributes(link) + ">" + linkTitle + "</a>"
	}
	return template.HTML(out), nil //nolint:gosec // every value is escaped by attrs
}

// confirmCode is Helper::_confirm: script that runs okCode when the
// reader confirms the element's data-confirm-message, then cancelCode.
func confirmCode(okCode, cancelCode string) string {
	return "if (confirm(this.dataset.confirmMessage)) { " + okCode + " } " + cancelCode
}

// confirmJS formats the confirmJs template, the onclick handler of an
// element that asks before it acts. CakePHP's default is the confirm code
// itself; the bootstrap set's is empty, so its pages carry no inline
// handler and ConfirmScript asks instead.
func (f *FormHelper) confirmJS(message, formName, code string) string {
	return f.format("confirmJs", map[string]any{
		"confirmMessage": message,
		"formName":       formName,
		"confirm":        code,
	})
}

// postFormName is a unique form name, as postLink's uniqid('post_').
func postFormName() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("form name: %w", err)
	}
	return "post_" + hex.EncodeToString(b), nil
}

// Submit returns a submit input in its container, FormHelper::submit,
// with the template set's submitClass.
func (f *FormHelper) Submit(caption string) template.HTML {
	list := [][2]string{{"value", caption}}
	if c := f.class("submitClass"); c != "" {
		list = append(list, [2]string{"class", c})
	}
	input := f.format("inputSubmit", map[string]any{"type": "submit", "attrs": FormatAttributes(list)})
	return template.HTML(f.format("submitContainer", map[string]any{"content": input})) //nolint:gosec // escaped
}

// sourceValue is getSourceValue with the default sources (request data,
// then the form's context), formatted for an HTML input of kind ("date",
// "time", "datetime-local", ...). Request data strings are kept verbatim
// so invalid user input survives validation redisplay; entity values of
// temporal types are formatted for the browser control.
func (f *FormHelper) sourceValue(field, kind string) (string, bool) {
	v, ok := f.GetSourceValue(field)
	if !ok || isList(v) {
		return "", false
	}
	if _, invalid := v.(map[string]any); invalid {
		return "", false
	}
	return formatInputValue(kind, v), true
}

// formatInputValue formats a context value for an HTML control of kind.
func formatInputValue(kind string, v any) string {
	switch x := v.(type) {
	case time.Time:
		return formatTimeInput(kind, x)
	case *time.Time:
		if x == nil {
			return ""
		}
		return formatTimeInput(kind, *x)
	case database.Date:
		if x.IsZero() {
			return ""
		}
		return x.String()
	case *database.Date:
		if x == nil || x.IsZero() {
			return ""
		}
		return x.String()
	case database.TimeOfDay:
		return x.String()
	case *database.TimeOfDay:
		if x == nil {
			return ""
		}
		return x.String()
	}
	return text(v)
}

func formatTimeInput(kind string, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	switch kind {
	case "date":
		return t.Format(time.DateOnly)
	case "time":
		return t.Format(time.TimeOnly)
	case "datetime-local":
		return t.Format("2006-01-02T15:04:05")
	}
	return t.String()
}

// sourceValues is the selected values of a select: the request data
// (a value or a list), else the form's context: a list value gives its
// elements, so "tags._ids" selects the id of each entity in tags.
func (f *FormHelper) sourceValues(field string) []string {
	v, ok := f.GetSourceValue(field)
	if !ok {
		return nil
	}
	if values, ok := v.(map[string]any); ok {
		out := make([]string, 0, len(values))
		for _, k := range slices.Sorted(maps.Keys(values)) {
			out = append(out, text(values[k]))
		}
		return out
	}
	if isList(v) {
		rv := reflect.Indirect(reflect.ValueOf(v))
		out := make([]string, rv.Len())
		for i := range rv.Len() {
			out[i] = text(rv.Index(i).Interface())
		}
		return out
	}
	return []string{text(v)}
}

// inputType is _inputType without a schema: the primary key is hidden, a
// field ending in "_id" a select, then the options and the last segment of
// the field name decide; otherwise a bool property of the entity is a
// checkbox (the column type map, read from the Go type) and the rest text.
func (f *FormHelper) inputType(field string, opts [][2]string, hasChoices bool) string {
	if f.isPrimaryKey(field) {
		return "hidden"
	}
	if strings.HasSuffix(field, "_id") {
		return "select"
	}
	has := func(name string) bool {
		return slices.ContainsFunc(opts, func(o [2]string) bool { return o[0] == name })
	}
	last := field[strings.LastIndexByte(field, '.')+1:]
	switch {
	case has("checked"):
		return "checkbox"
	case hasChoices:
		return "select"
	case last == "passwd" || last == "password":
		return "password"
	case last == "tel" || last == "telephone" || last == "phone":
		return "tel"
	case last == "email":
		return "email"
	case has("rows") || has("cols"):
		return "textarea"
	}
	if st := f.schemaInputType(field); st != "" {
		if st == "datetime" {
			return "datetime-local"
		}
		return st
	}
	if f.isBoolField(field) {
		// The typeMap's boolean => checkbox, from the entity's Go type.
		return "checkbox"
	}
	return "text"
}

// isBoolField is EntityContext::type($field) === 'boolean' without a
// schema: the form's entity has field as a bool (or *bool) column.
func (f *FormHelper) isBoolField(field string) bool {
	if isNil(f.context) {
		return false
	}
	parts := strings.Split(field, ".")
	holder, ok := pathEntity(f.context, parts)
	if !ok {
		return false
	}
	t, ok := orm.ColumnType(holder, parts[len(parts)-1])
	if !ok {
		return false
	}
	return t.Kind() == reflect.Bool
}

// isPrimaryKey is the context's isPrimaryKey: with an entity, a field
// whose last segment is "id" (Table's default primary key; an entity does
// not know its table here); without one (NullContext), no field.
func (f *FormHelper) isPrimaryKey(field string) bool {
	if f.formContext != nil {
		return f.formContext.IsPrimaryKey(field)
	}
	if f.context == nil {
		return false
	}
	v := reflect.ValueOf(f.context)
	for v.Kind() == reflect.Pointer && !v.IsNil() {
		v = v.Elem()
	}
	return v.Kind() == reflect.Struct && field[strings.LastIndexByte(field, '.')+1:] == "id"
}

// labelText is the default label: the last segment humanized, without a
// trailing "_id".
func labelText(field string) string {
	field = strings.TrimSuffix(field, "._ids")
	last := field[strings.LastIndexByte(field, '.')+1:]
	last = strings.TrimSuffix(utility.Underscore(last), "_id")
	return utility.Humanize(last, "_")
}

// fieldName turns a dotted field ("Contact.email") into a form name
// ("Contact[email]").
func fieldName(field string) string {
	parts := strings.Split(field, ".")
	if len(parts) == 1 {
		return field
	}
	return parts[0] + "[" + strings.Join(parts[1:], "][") + "]"
}

// domID is _domId: the field name slugged with "-" and lower-cased.
func domID(field string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(field) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
			continue
		}
		dash = true
	}
	return b.String()
}
