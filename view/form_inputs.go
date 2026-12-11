package view

import (
	"fmt"
	"html"
	"html/template"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/form"
	"github.com/gocake-dev/gocake/validation"
)

// defaultFormTypeMap maps abstract schema column types to HTML input types,
// matching CakePHP's FormHelper::$_defaultConfig['typeMap'].
var defaultFormTypeMap = map[string]string{
	"datetime":            "datetime",
	"datetimefractional":  "datetime",
	"timestamp":           "datetime",
	"timestampfractional": "datetime",
	"timestamptimezone":   "datetime",
	"date":                "date",
	"time":                "time",
	"year":                "year",
	"boolean":             "checkbox",
	"float":               "number",
	"integer":             "number",
	"tinyinteger":         "number",
	"smallinteger":        "number",
	"biginteger":          "number",
	"decimal":             "number",
	"binary":              "file",
	"string":              "text",
	"char":                "text",
	"uuid":                "text",
	"text":                "textarea",
	"json":                "textarea",
}

// Context returns the active FormContextInterface (NullContext if none).
func (f *FormHelper) Context() FormContextInterface {
	if f.formContext == nil {
		return NewNullContext()
	}
	return f.formContext
}

// SetContext explicitly sets the form's FormContextInterface.
func (f *FormHelper) SetContext(ctx FormContextInterface) *FormHelper {
	f.formContext = ctx
	return f
}

func (f *FormHelper) getContextFactory() *ContextFactory {
	if f.contextFactory == nil {
		f.contextFactory = NewDefaultContextFactory()
	}
	return f.contextFactory
}

// AddContextProvider registers a custom context provider on this FormHelper,
// FormHelper::addContextProvider.
func (f *FormHelper) AddContextProvider(typ string, check ContextProviderFunc) *FormHelper {
	f.getContextFactory().AddProvider(typ, check)
	return f
}

// Templater returns the helper's StringTemplate, cloning the shared set on
// first mutable access.
func (f *FormHelper) Templater() *StringTemplate {
	if !f.ownTemplater {
		f.templater = f.templates().Clone()
		f.ownTemplater = true
	}
	return f.templater
}

// SetTemplates updates templates on this FormHelper only (without modifying
// the shared TemplateSet), FormHelper::setTemplates.
func (f *FormHelper) SetTemplates(templates map[string]string) *FormHelper {
	f.Templater().Add(templates)
	return f
}

// Template returns the named template string, FormHelper::getTemplate.
func (f *FormHelper) Template(name string) string {
	t, _ := f.templates().Get(name)
	return t
}

// ResetTemplates resets FormHelper's templates back to the view's default set,
// FormHelper::resetTemplates.
func (f *FormHelper) ResetTemplates() *FormHelper {
	if f.view != nil && f.view.templates != nil {
		f.templater = f.view.templates.templateSet().form
	} else {
		f.templater = defaultSet().form
	}
	f.ownTemplater = false
	return f
}

// SetWidgets replaces the FormHelper's WidgetLocator, FormHelper::setWidgetLocator.
func (f *FormHelper) SetWidgets(wl *WidgetLocator) *FormHelper {
	f.widgetLocator = wl
	return f
}

// SetValueSourcesChecked validates and sets the value sources ("data", "query",
// "context"), returning an error on an unknown source.
func (f *FormHelper) SetValueSourcesChecked(sources []string) error {
	for _, s := range sources {
		switch s {
		case "data", "query", "context":
		default:
			return fmt.Errorf("invalid value source `%s`. Valid sources are: data, query, context", s)
		}
	}
	f.valueSources = slices.Clone(sources)
	return nil
}

// CreateWithOptions opens a form with rich CakePHP options (such as "templates",
// "valueSources", "url" as string or route map, "idPrefix", "type", "method"),
// saving per-form template and valueSources overrides to be restored by End().
func (f *FormHelper) CreateWithOptions(ctx any, opts map[string]any) (template.HTML, error) {
	o := maps.Clone(opts)
	if o == nil {
		o = map[string]any{}
	}
	if tpls, ok := o["templates"]; ok && tpls != nil {
		f.savedTemplater = f.templater
		f.savedOwnTemplater = f.ownTemplater
		f.hasSavedTemplates = true
		switch tv := tpls.(type) {
		case map[string]string:
			f.SetTemplates(tv)
		case string:
			if set, found := LookupTemplateSet(tv); found {
				f.SetTemplates(set.Form)
			}
		}
		delete(o, "templates")
	}
	if vs, ok := o["valueSources"]; ok && vs != nil {
		f.savedValueSources = slices.Clone(f.valueSources)
		f.hasSavedValueSources = true
		switch v := vs.(type) {
		case string:
			if err := f.SetValueSourcesChecked([]string{v}); err != nil {
				return "", err
			}
		case []string:
			if err := f.SetValueSourcesChecked(v); err != nil {
				return "", err
			}
		}
		delete(o, "valueSources")
	}
	if u, ok := o["url"]; ok && u != nil {
		if _, isStr := u.(string); !isStr {
			var urlH *UrlHelper
			if f.view != nil {
				urlH = f.view.Url()
			} else {
				urlH = NewUrlHelper(nil)
			}
			built, err := urlH.Build(u, map[string]any{"escape": false})
			if err != nil {
				return "", err
			}
			o["url"] = built
		}
	}
	delete(o, "templateVars")
	var pairs []string
	for _, k := range slices.Sorted(maps.Keys(o)) {
		if o[k] == nil {
			continue
		}
		pairs = append(pairs, k, fmt.Sprint(o[k]))
	}
	return f.Create(ctx, pairs...)
}

// SubmitImage renders an <input type="image"> wrapped in submitContainer,
// FormHelper::submitImage.
func (f *FormHelper) SubmitImage(src string, opts ...map[string]any) template.HTML {
	o := map[string]any{}
	if len(opts) > 0 && opts[0] != nil {
		maps.Copy(o, opts[0])
	}
	var urlH *UrlHelper
	if f.view != nil {
		urlH = f.view.Url()
	} else {
		urlH = NewUrlHelper(nil)
	}
	imgURL := urlH.Image(src, o)
	delete(o, "timestamp")
	delete(o, "fullBase")
	delete(o, "pathPrefix")
	o["src"] = imgURL
	if name, ok := o["name"].(string); ok && name != "" && f.formProtector != nil {
		f.formProtector.AddField(name, true, nil)
	}
	input := f.format("inputSubmit", map[string]any{
		"type":  "image",
		"attrs": FormatAttributesMap(o),
	})
	return template.HTML(f.format("submitContainer", map[string]any{"content": input})) //nolint:gosec // escaped
}

// ControlsWithOptions renders controls for context fields applying per-field
// overrides or false to blacklist a field, FormHelper::controls.
func (f *FormHelper) ControlsWithOptions(fields map[string]any, fieldsetOpts ...map[string]any) (template.HTML, error) {
	all := f.Context().FieldNames()
	var body strings.Builder
	for _, name := range all {
		if cfg, ok := fields[name]; ok {
			if cfg == false {
				continue
			}
			if optSlice, ok := cfg.([]any); ok {
				ctrl, err := f.Control(name, optSlice...)
				if err != nil {
					return "", err
				}
				body.WriteString(string(ctrl))
				continue
			}
		}
		ctrl, err := f.Control(name)
		if err != nil {
			return "", err
		}
		body.WriteString(string(ctrl))
	}
	if len(fieldsetOpts) > 0 && fieldsetOpts[0] != nil {
		if fsOpt, ok := fieldsetOpts[0]["fieldset"]; ok && fsOpt == false {
			return template.HTML(body.String()), nil //nolint:gosec // escaped controls
		}
		return f.Fieldset(body.String(), fieldsetOpts[0]), nil
	}
	return f.Fieldset(body.String()), nil
}

func (f *FormHelper) isDebugSecurity() bool {
	if f.view != nil && f.view.templates != nil && f.view.templates.debug {
		return true
	}
	return core.AppConfig().Read("debug") == true
}

// Templates returns a copy of all templates on this helper,
// FormHelper::getTemplates.
func (f *FormHelper) Templates() map[string]string {
	return f.templates().Templates()
}

// FormatTemplate formats a named string template with data,
// FormHelper::formatTemplate.
func (f *FormHelper) FormatTemplate(name string, data map[string]any) (string, error) {
	return f.templates().Format(name, data)
}

// Widgets returns the FormHelper's WidgetLocator.
func (f *FormHelper) Widgets() *WidgetLocator {
	if f.widgetLocator == nil {
		f.widgetLocator = NewWidgetLocator(f.templates(), f.view)
	}
	return f.widgetLocator
}

// AddWidget registers a custom widget under name, FormHelper::addWidget.
func (f *FormHelper) AddWidget(name string, spec any) *FormHelper {
	f.Widgets().Add(name, spec)
	return f
}

// Widget renders the named widget with data, FormHelper::widget.
func (f *FormHelper) Widget(name string, data map[string]any) (template.HTML, error) {
	w, err := f.Widgets().Get(name)
	if err != nil {
		return "", err
	}
	out := w.Render(data, f.Context())
	return template.HTML(out), nil //nolint:gosec // widget escapes values
}

// SetValueSources sets the ordered list of value sources ("data", "query",
// "context"), FormHelper::setValueSources.
func (f *FormHelper) SetValueSources(sources []string) *FormHelper {
	f.valueSources = slices.Clone(sources)
	return f
}

// ValueSources returns the active value sources (default ["data", "context"]).
func (f *FormHelper) ValueSources() []string {
	if len(f.valueSources) == 0 {
		return []string{"data", "context"}
	}
	return slices.Clone(f.valueSources)
}

// SetNestedCheckboxAndRadio controls whether checkbox/radio controls nest
// their <input> inside <label> (default true).
func (f *FormHelper) SetNestedCheckboxAndRadio(nested bool) *FormHelper {
	f.nestedCheckboxAndRadio = &nested
	return f
}

func (f *FormHelper) isNestedCheckboxAndRadio() bool {
	if f.nestedCheckboxAndRadio == nil {
		return true
	}
	return *f.nestedCheckboxAndRadio
}

// SetIdPrefix sets an optional prefix applied to generated DOM IDs.
func (f *FormHelper) SetIdPrefix(prefix string) *FormHelper {
	f.idPrefix = prefix
	return f
}

// DomId computes the DOM ID for field (respecting idPrefix),
// FormHelper::_domId.
func (f *FormHelper) DomId(field string, prefix ...string) string {
	p := f.idPrefix
	if len(prefix) > 0 && prefix[0] != "" {
		p = prefix[0]
	}
	if p != "" {
		return domID(p + "-" + field)
	}
	return domID(field)
}

// GetSourceValue reads field according to ValueSources ("data", "query",
// "context"), FormHelper::getSourceValue.
func (f *FormHelper) GetSourceValue(field string, opts ...ValOptions) (any, bool) {
	for _, src := range f.ValueSources() {
		switch src {
		case "data":
			if f.request != nil {
				if v := f.request.Data(field); v != nil {
					return v, true
				}
			}
		case "query":
			if f.request != nil {
				q := f.request.Query()
				if q.Has(field) {
					if values := q[field]; len(values) > 1 {
						return slices.Clone(values), true
					}
					return q.Get(field), true
				}
			}
		case "context":
			if f.formContext != nil {
				if v := f.formContext.Val(field, opts...); v != nil {
					return v, true
				}
			} else if f.context != nil {
				if v, ok := contextValue(f.context, field); ok {
					return v, true
				}
			}
		}
	}
	return nil, false
}

// UnlockField excludes field from FormProtector field locking for the current
// form, FormHelper::unlockField.
func (f *FormHelper) UnlockField(field string) *FormHelper {
	f.unlockedFields = append(f.unlockedFields, field)
	if f.formProtector != nil {
		f.formProtector.UnlockField(field)
	}
	return f
}

// Secure generates hidden `_Token[fields]`, `_Token[unlocked]`, and (in debug
// mode) `_Token[debug]` inputs using form.FormProtector, FormHelper::secure.
func (f *FormHelper) Secure(fields map[string]any, locked ...map[string]any) (template.HTML, error) {
	fp := f.formProtector
	if fp == nil {
		return "", nil
	}
	for name, val := range fields {
		fp.AddField(name, true, val)
	}
	if len(locked) > 0 {
		for name, val := range locked[0] {
			fp.AddField(name, true, val)
		}
	}
	for _, u := range f.unlockedFields {
		fp.UnlockField(u)
	}
	sessionID := ""
	if f.request != nil && f.request.Session() != nil {
		sessionID = f.request.Session().ID()
	}
	tokenData, err := fp.BuildTokenData(f.formAction, sessionID)
	if err != nil {
		return "", err
	}
	var hidden strings.Builder
	keys := []string{"fields", "unlocked"}
	if f.isDebugSecurity() {
		keys = append(keys, "debug")
	}
	for _, key := range keys {
		if val, ok := tokenData[key]; ok {
			s := fmt.Sprint(val)
			hidden.WriteString(f.hiddenInput("_Token["+key+"]", s))
		}
	}
	if hidden.Len() == 0 {
		return "", nil
	}
	block := [][2]string{{"hidden", "hidden"}}
	if c := f.class("hiddenClass"); c != "" {
		block = [][2]string{{"class", c}}
	}
	out := f.format("hiddenBlock", map[string]any{"attrs": FormatAttributes(block), "content": hidden.String()})
	return template.HTML(out), nil //nolint:gosec // escaped hidden inputs
}

// --- Typed input helper methods ---

func (f *FormHelper) typedInput(field, kind string, opts []any) (template.HTML, error) {
	co, err := controlOptions(opts)
	if err != nil {
		return "", err
	}
	list := co.list
	if f.IsFieldError(field) {
		addClass(&list, f.class("errorClass"))
	}
	if kind == "hidden" {
		if _, ok := lookup(list, "value"); !ok {
			if val, ok := f.sourceValue(field, kind); ok {
				list = append(list, [2]string{"value", val})
			}
		}
		out := f.format("input", map[string]any{
			"type":  "hidden",
			"name":  html.EscapeString(fieldName(field)),
			"attrs": FormatAttributes(list),
		})
		if f.formProtector != nil {
			val, _ := lookup(list, "value")
			f.formProtector.AddField(field, true, val)
		}
		return template.HTML(out), nil //nolint:gosec // escaped
	}
	value, hasValue := take(&list, "value")
	if !hasValue && kind != "password" && kind != "file" {
		value, hasValue = f.sourceValue(field, kind)
	}
	if hasValue && kind != "textarea" && kind != "file" {
		list = append(list, [2]string{"value", value})
	}
	if f.formProtector != nil {
		f.formProtector.AddField(field, true, nil)
	}
	switch kind {
	case "textarea":
		out := f.format("textarea", map[string]any{
			"name":  html.EscapeString(fieldName(field)),
			"value": html.EscapeString(value),
			"attrs": FormatAttributes(list),
		})
		return template.HTML(out), nil //nolint:gosec // escaped
	case "file":
		name := fieldName(field)
		if m, ok := lookup(list, "multiple"); ok && isTrue(m) && !strings.HasSuffix(name, "[]") {
			name += "[]"
		}
		out := f.format("file", map[string]any{
			"name":  html.EscapeString(name),
			"attrs": FormatAttributes(list),
		})
		return template.HTML(out), nil //nolint:gosec // escaped
	default:
		out := f.format("input", map[string]any{
			"type":  html.EscapeString(kind),
			"name":  html.EscapeString(fieldName(field)),
			"attrs": FormatAttributes(list),
		})
		return template.HTML(out), nil //nolint:gosec // escaped
	}
}

// Text renders <input type="text">, FormHelper::text.
func (f *FormHelper) Text(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "text", opts)
}

// Password renders <input type="password"> (never prefilled), FormHelper::password.
func (f *FormHelper) Password(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "password", opts)
}

// Email renders <input type="email">, FormHelper::email.
func (f *FormHelper) Email(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "email", opts)
}

// Tel renders <input type="tel">, FormHelper::tel.
func (f *FormHelper) Tel(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "tel", opts)
}

// Number renders <input type="number">, FormHelper::number.
func (f *FormHelper) Number(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "number", opts)
}

// Search renders <input type="search">, FormHelper::search.
func (f *FormHelper) Search(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "search", opts)
}

// Url renders <input type="url">, FormHelper::url.
func (f *FormHelper) Url(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "url", opts)
}

// Color renders <input type="color">, FormHelper::color.
func (f *FormHelper) Color(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "color", opts)
}

// Range renders <input type="range">, FormHelper::range.
func (f *FormHelper) Range(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "range", opts)
}

// Hidden renders <input type="hidden">, FormHelper::hidden.
func (f *FormHelper) Hidden(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "hidden", opts)
}

// File renders <input type="file">, FormHelper::file.
func (f *FormHelper) File(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "file", opts)
}

// Textarea renders <textarea>, FormHelper::textarea.
func (f *FormHelper) Textarea(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "textarea", opts)
}

// Date renders <input type="date">, FormHelper::date.
func (f *FormHelper) Date(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "date", opts)
}

// Time renders <input type="time">, FormHelper::time.
func (f *FormHelper) Time(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "time", opts)
}

// DateTime renders <input type="datetime-local">, FormHelper::dateTime.
func (f *FormHelper) DateTime(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "datetime-local", opts)
}

// Month renders <input type="month">, FormHelper::month.
func (f *FormHelper) Month(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "month", opts)
}

// Week renders <input type="week">, FormHelper::week.
func (f *FormHelper) Week(field string, opts ...any) (template.HTML, error) {
	return f.typedInput(field, "week", opts)
}

// Year renders a year <select> using YearWidget, FormHelper::year.
func (f *FormHelper) Year(field string, opts ...map[string]any) (template.HTML, error) {
	d := map[string]any{"name": fieldName(field)}
	if len(opts) > 0 && opts[0] != nil {
		maps.Copy(d, opts[0])
	}
	if _, hasVal := d["val"]; !hasVal {
		if v, ok := f.sourceRaw(field); ok {
			d["val"] = v
		}
	}
	w := NewYearWidget(f.templates())
	return template.HTML(w.Render(d, f.Context())), nil //nolint:gosec // escaped by widget
}

// Label renders a <label> element for field, FormHelper::label.
func (f *FormHelper) Label(field string, textStr string, opts ...map[string]any) template.HTML {
	d := map[string]any{
		"for":    f.DomId(field),
		"escape": true,
	}
	if len(opts) > 0 && opts[0] != nil {
		maps.Copy(d, opts[0])
	}
	if textStr == "" {
		textStr = labelText(field)
	}
	d["text"] = textStr
	w := NewLabelWidget(f.templates())
	return template.HTML(w.Render(d, f.Context())) //nolint:gosec // escaped by widget
}

// MultiCheckbox renders a multiple-choice checkbox list with optional leading
// hidden field, FormHelper::select with multiple="checkbox".
func (f *FormHelper) MultiCheckbox(field string, choices any, opts ...map[string]any) template.HTML {
	d := map[string]any{
		"name":        fieldName(field),
		"options":     choices,
		"hiddenField": true,
		"nestedInput": f.isNestedCheckboxAndRadio(),
	}
	if len(opts) > 0 && opts[0] != nil {
		maps.Copy(d, opts[0])
	}
	if _, hasVal := d["val"]; !hasVal {
		d["val"] = f.sourceValues(field)
	}
	var out strings.Builder
	if hf, ok := d["hiddenField"].(bool); !ok || hf {
		out.WriteString(f.hiddenInput(fieldName(field), ""))
	}
	delete(d, "hiddenField")
	w := NewMultiCheckboxWidget(f.templates(), NewNestingLabelWidget(f.templates()))
	out.WriteString(w.Render(d, f.Context()))
	return template.HTML(out.String()) //nolint:gosec // escaped by widget
}

// Fieldset wraps fields HTML in a <fieldset> with optional <legend>,
// FormHelper::fieldset.
func (f *FormHelper) Fieldset(fields string, opts ...map[string]any) template.HTML {
	o := map[string]any{}
	if len(opts) > 0 && opts[0] != nil {
		maps.Copy(o, opts[0])
	}
	legendHTML := ""
	if leg, ok := o["legend"]; ok && leg != false && leg != nil && leg != "" {
		legendHTML = f.format("legend", map[string]any{"text": html.EscapeString(fmt.Sprint(leg))})
	}
	delete(o, "legend")
	out := f.format("fieldset", map[string]any{
		"attrs":   FormatAttributesMap(o),
		"content": legendHTML + fields,
	})
	return template.HTML(out) //nolint:gosec // escaped
}

// Controls renders a set of controls for fields (or all fields from the active
// context when fields is nil) wrapped in an optional fieldset,
// FormHelper::controls.
func (f *FormHelper) Controls(fields []string, fieldsetOpts ...map[string]any) (template.HTML, error) {
	if fields == nil {
		fields = f.Context().FieldNames()
	}
	var body strings.Builder
	for _, field := range fields {
		ctrl, err := f.Control(field)
		if err != nil {
			return "", err
		}
		body.WriteString(string(ctrl))
	}
	if len(fieldsetOpts) > 0 && fieldsetOpts[0] != nil {
		if fsOpt, ok := fieldsetOpts[0]["fieldset"]; ok && fsOpt == false {
			return template.HTML(body.String()), nil //nolint:gosec // escaped controls
		}
		return f.Fieldset(body.String(), fieldsetOpts[0]), nil
	}
	return f.Fieldset(body.String()), nil
}

// ErrorWithOptions renders error messages for field with custom message
// overrides and escape control, FormHelper::error($field, $text, $options).
func (f *FormHelper) ErrorWithOptions(field string, customText any, opts ...map[string]any) template.HTML {
	messages := f.fieldErrors(field)
	if len(messages) == 0 {
		return ""
	}
	escape := true
	if len(opts) > 0 && opts[0] != nil {
		if e, ok := opts[0]["escape"].(bool); ok {
			escape = e
		}
	}
	if s, ok := customText.(string); ok && s != "" {
		messages = []string{s}
	} else if ruleMap, ok := customText.(map[string]string); ok {
		var mapped []string
		// Look up raw rule names when context is *FormContext or entity with FieldErrors.
		var rawErrs validation.FieldErrors
		if fc, ok := f.formContext.(*FormContext); ok && fc.Form() != nil {
			rawErrs = fc.Form().Error(strings.TrimSuffix(field, "._ids"))
		} else if f.context != nil {
			rawErrs = contextErrors(f.context, strings.TrimSuffix(field, "._ids"))
		}
		if len(rawErrs) > 0 {
			for _, fe := range rawErrs {
				if repl, has := ruleMap[fe.Rule]; has {
					mapped = append(mapped, repl)
				} else {
					mapped = append(mapped, fe.Message)
				}
			}
			messages = mapped
		}
	}
	esc := func(s string) string {
		if escape {
			return html.EscapeString(s)
		}
		return s
	}
	content := esc(messages[0])
	if len(messages) > 1 {
		var items strings.Builder
		for _, m := range messages {
			items.WriteString(f.format("errorItem", map[string]any{"text": esc(m)}))
		}
		content = f.format("errorList", map[string]any{"content": items.String()})
	}
	out := f.format("error", map[string]any{
		"id":      html.EscapeString(errorID(field)),
		"content": content,
	})
	return template.HTML(out) //nolint:gosec // escaped when escape is true
}

// schemaInputType maps a FormContextInterface schema type to an HTML input type.
func (f *FormHelper) schemaInputType(field string) string {
	if f.formContext == nil {
		return ""
	}
	st := f.formContext.Type(field)
	if st == "" {
		return ""
	}
	if mapped, ok := defaultFormTypeMap[st]; ok {
		return mapped
	}
	return st
}

// resolveFormContext constructs or extracts a FormContextInterface for ctx.
func (f *FormHelper) resolveFormContext(ctx any) FormContextInterface {
	if fc, ok := ctx.(FormContextInterface); ok {
		return fc
	}
	resolved, err := f.getContextFactory().Get(f.request, map[string]any{"entity": ctx})
	if err != nil {
		return NewNullContext()
	}
	return resolved
}

// formProtectorFromRequest extracts an attached *form.FormProtector from the
// request attribute "formProtector" when present.
func (f *FormHelper) formProtectorFromRequest() *form.FormProtector {
	if f.request == nil {
		return nil
	}
	if raw, ok := f.request.Attribute("formProtector"); ok {
		if fp, ok := raw.(*form.FormProtector); ok {
			return fp
		}
	}
	return nil
}

// maxLengthForControl returns the maxlength attribute value for text-like
// controls from the active context (0 if none).
func (f *FormHelper) maxLengthForControl(field, kind string) int {
	if f.formContext == nil {
		return 0
	}
	switch kind {
	case "text", "password", "email", "tel", "search", "url":
	default:
		return 0
	}
	if ml := f.formContext.MaxLength(field); ml != nil && *ml > 0 {
		return *ml
	}
	return 0
}

// Unused strconv reference guard.
var _ = strconv.Itoa
