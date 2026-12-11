package view

import (
	"html"
	"html/template"
	"slices"
	"strconv"
	"strings"
)

// Checkbox returns a checkbox for field, FormHelper::checkbox, preceded by
// a hidden input of the same name, so that an unchecked box still sends a
// value. Options (strings, or booleans where noted):
//   - "value": the value sent when the box is checked ("1" by default).
//   - "checked" (bool or "true"/"false"): whether the box is checked; by
//     default it is when the field's value (request data, then the form's
//     entity, then "default") equals "value". A Go bool true is "1".
//   - "hiddenField": the value of the hidden input ("0" by default); false
//     or "false" leaves the hidden input out.
//   - "default": the value used when the field has none.
//   - "name": the input name (the dotted field as Model[field] by default).
//
// Any other option is an attribute of the checkbox; "form" and a true
// "disabled" go to the hidden input too. A field with errors gives both
// inputs the template set's errorClass, and the checkbox its checkboxClass.
func (f *FormHelper) Checkbox(field string, opts ...any) (template.HTML, error) {
	co, err := controlOptions(opts)
	if err != nil {
		return "", err
	}
	if co.hasChoices {
		return "", ErrControlType
	}
	list := co.list
	addClass(&list, f.class("checkboxClass"))
	if f.IsFieldError(field) {
		addClass(&list, f.class("errorClass"))
	}
	hidden, input := f.checkboxParts(field, list)
	return template.HTML(hidden + input), nil //nolint:gosec // every value is escaped
}

// checkboxParts is checkbox() split as the '_split' hidden field does: the
// hidden input and the checkbox. list is the parsed options, with the
// control's classes already added.
func (f *FormHelper) checkboxParts(field string, list [][2]string) (hidden, input string) {
	value, ok := take(&list, "value")
	if !ok {
		value = "1"
	}
	hiddenValue, hasHidden := take(&list, "hiddenField")
	switch {
	case !hasHidden, hiddenValue == "true":
		hiddenValue, hasHidden = "0", true
	case hiddenValue == "false":
		hasHidden = false
	}
	name, ok := take(&list, "name")
	if !ok {
		name = fieldName(field)
	}
	def, hasDefault := take(&list, "default")
	checked := false
	if c, ok := take(&list, "checked"); ok {
		checked = isTrue(c)
	} else {
		// _isChecked: (string)val === (string)value, val being the
		// field's value or else the default; a boolean option is "true"
		// or "false" here, PHP's true and false.
		var current string
		if val, ok := f.sourceRaw(field); ok {
			current = phpString(val)
		} else if hasDefault {
			current = map[string]string{"true": "1", "false": ""}[def]
			if def != "true" && def != "false" {
				current = def
			}
		}
		checked = current == value
	}
	if checked {
		list = append(list, [2]string{"checked", "checked"})
	}
	if hasHidden {
		attrs := [][2]string{{"value", hiddenValue}}
		if form, ok := lookup(list, "form"); ok {
			attrs = append(attrs, [2]string{"form", form})
		}
		if d, ok := lookup(list, "disabled"); ok && isTrue(d) {
			attrs = append(attrs, [2]string{"disabled", "disabled"})
		}
		if f.IsFieldError(field) {
			addClass(&attrs, f.class("errorClass"))
		}
		hidden = f.format("input", map[string]any{"type": "hidden", "name": html.EscapeString(name), "attrs": FormatAttributes(attrs)})
	}
	input = f.format("checkbox", map[string]any{
		"name": html.EscapeString(name), "value": html.EscapeString(value), "attrs": FormatAttributes(list),
	})
	return hidden, input
}

// Radio returns a set of radio buttons for field, FormHelper::radio: a
// hidden input of the same name (so that a form with no button chosen
// still sends the field), then each choice as its input inside its label.
// choices are any type Select takes. Options (strings, or booleans where
// noted):
//   - "value": the chosen value; by default the field's value (request
//     data, then the form's entity, then "default"). A Go bool is "1"/"0".
//   - "hiddenField": the hidden input's value ("" by default); false or
//     "false" leaves it out.
//   - "label" (false or "false"): no labels, only the inputs.
//   - "empty": true adds a first choice with the value "" labelled
//     "empty"; another string is that choice's label. A choice of value ""
//     in choices is replaced by it.
//   - "disabled" (true or "true"): every button is disabled.
//   - "id": the base of the buttons' ids (<id>-<value>) and the hidden
//     input's id; by default the field's id, and the buttons' ids are
//     made from the input name.
//   - "name": the input name.
//
// Any other option is an attribute of every button. Labels and values are
// escaped. Each button's label uses the set's nestingLabel template and
// nestingLabelClass; each pair is wrapped in radioWrapper.
func (f *FormHelper) Radio(field string, choices any, opts ...any) (template.HTML, error) {
	co, err := controlOptions(opts)
	if err != nil {
		return "", err
	}
	list := co.list
	addClass(&list, f.class("radioClass"))
	if f.IsFieldError(field) {
		addClass(&list, f.class("errorClass"))
	}
	out, err := f.radioHTML(field, choices, list, co.noLabel)
	return template.HTML(out), err //nolint:gosec // every value is escaped
}

// radioHTML is radio() with the RadioWidget: list holds the parsed
// options, with the classes already added.
func (f *FormHelper) radioHTML(field string, choices any, list [][2]string, noLabel bool) (string, error) {
	opts, err := selectOptions(choices)
	if err != nil {
		return "", err
	}
	if l, ok := take(&list, "label"); ok && !isTrue(l) {
		noLabel = true
	}
	empty, hasEmpty := take(&list, "empty")
	if hasEmpty && empty != "" && empty != "false" && empty != "0" {
		// RadioWidget: only true means the label "empty"; any other text is
		// the label. ['' => empty] + options keeps one "" choice, first.
		if empty == "true" {
			empty = "empty"
		}
		opts = append([]Option{{Value: "", Text: empty}}, slices.DeleteFunc(slices.Clone(opts), func(o Option) bool { return o.Value == "" })...)
	}
	hiddenValue, hasHidden := take(&list, "hiddenField")
	switch {
	case !hasHidden, hiddenValue == "true":
		hiddenValue, hasHidden = "", true
	case hiddenValue == "false":
		hasHidden = false
	}
	name, ok := take(&list, "name")
	if !ok {
		name = fieldName(field)
	}
	id, explicitID := take(&list, "id")
	if !explicitID {
		id = domID(field)
	}
	var current string
	hasCurrent := false
	if v, ok := take(&list, "value"); ok {
		current, hasCurrent = v, true
	} else if v, ok := f.sourceRaw(field); ok {
		current, hasCurrent = radioString(v), true
	}
	if def, ok := take(&list, "default"); ok && !hasCurrent {
		current, hasCurrent = def, true
	}
	disabled := false
	if d, ok := take(&list, "disabled"); ok {
		disabled = isTrue(d)
	}

	var b strings.Builder
	if hasHidden {
		attrs := [][2]string{{"value", hiddenValue}}
		if form, ok := lookup(list, "form"); ok {
			attrs = append(attrs, [2]string{"form", form})
		}
		attrs = append(attrs, [2]string{"id", id})
		if f.IsFieldError(field) {
			addClass(&attrs, f.class("errorClass"))
		}
		b.WriteString(f.format("input", map[string]any{"type": "hidden", "name": html.EscapeString(name), "attrs": FormatAttributes(attrs)}))
	}
	var suffixes []string
	for _, o := range opts {
		var rid string
		if explicitID {
			rid = id + "-" + strings.TrimRight(idSuffix(o.Value, &suffixes), "-")
		} else {
			rid = strings.Trim(domID(name)+"-"+idSuffix(o.Value, &suffixes), "-")
		}
		attrs := [][2]string{{"id", rid}}
		if hasCurrent && current == o.Value {
			attrs = append(attrs, [2]string{"checked", "checked"})
		}
		if disabled {
			attrs = append(attrs, [2]string{"disabled", "disabled"})
		}
		attrs = append(attrs, list...)
		input := f.format("radio", map[string]any{
			"name": html.EscapeString(name), "value": html.EscapeString(o.Value), "attrs": FormatAttributes(attrs),
		})
		// Inputs are always nested (nestedCheckboxAndRadio): the input is
		// written by the label, or in its place when there is none.
		label := input
		if !noLabel {
			label = f.nestingLabel(rid, "", input, html.EscapeString(o.Text))
		}
		b.WriteString(f.format("radioWrapper", map[string]any{"input": "", "label": label}))
	}
	return b.String(), nil
}

// nestingLabel is the NestingLabelWidget: the set's nestingLabel template
// with hidden, the input and the (escaped) text, for the input with id
// forID ("" for no for attribute), and the set's nestingLabelClass.
func (f *FormHelper) nestingLabel(forID, hidden, input, text string) string {
	var attrs [][2]string
	if forID != "" {
		attrs = append(attrs, [2]string{"for", forID})
	}
	if c := f.class("nestingLabelClass"); c != "" {
		attrs = append(attrs, [2]string{"class", c})
	}
	return f.format("nestingLabel", map[string]any{"hidden": hidden, "input": input, "text": text, "attrs": FormatAttributes(attrs)})
}

// idSuffix is IdGeneratorTrait::_idSuffix: val lower-cased with / @ < >
// space and quotes made dashes, numbered when an earlier button of the set
// had the same suffix.
func idSuffix(val string, used *[]string) string {
	suffix := strings.ToLower(strings.NewReplacer("/", "-", "@", "-", "<", "-", ">", "-", " ", "-", `"`, "-", "'", "-").Replace(val))
	check := suffix
	for n := 1; slices.Contains(*used, check); n++ {
		check = suffix + strconv.Itoa(n)
	}
	*used = append(*used, check)
	return check
}

// phpString is a value as PHP's (string) cast writes it, for comparing a
// checkbox's value: true is "1", false and nil "".
func phpString(v any) string {
	switch v := v.(type) {
	case bool:
		if v {
			return "1"
		}
		return ""
	}
	return text(v)
}

// radioString is a radio set's current value: RadioWidget makes a bool 1
// or 0.
func radioString(v any) string {
	if b, ok := v.(bool); ok {
		if b {
			return "1"
		}
		return "0"
	}
	return text(v)
}

// sourceRaw is getSourceValue: the request data, then the form's context;
// ok is false when neither has a value.
func (f *FormHelper) sourceRaw(field string) (any, bool) {
	return f.GetSourceValue(field)
}
