package view

import (
	"fmt"
	"html"
	"maps"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/orm"
)

// SelectOption represents a rich option or optgroup entry for SelectBoxWidget,
// RadioWidget, and MultiCheckboxWidget.
type SelectOption struct {
	Value    string
	Text     string
	Attrs    map[string]any
	Children []SelectOption // non-empty makes this an <optgroup label=Text>
}

// SelectBoxWidget renders <select> and <select multiple="multiple"> with
// optgroups, empty option, disabled values, and per-option attributes,
// CakePHP's SelectBoxWidget.
type SelectBoxWidget struct {
	templates *StringTemplate
}

// NewSelectBoxWidget creates a SelectBoxWidget.
func NewSelectBoxWidget(templates *StringTemplate) *SelectBoxWidget {
	if templates == nil {
		templates = defaultSet().form
	}
	return &SelectBoxWidget{templates: templates}
}

func (w *SelectBoxWidget) Render(data map[string]any, _ FormContextInterface) string {
	d := map[string]any{
		"name":         "",
		"empty":        false,
		"escape":       true,
		"options":      nil,
		"disabled":     nil,
		"val":          nil,
		"templateVars": map[string]any{},
	}
	maps.Copy(d, data)

	escape := true
	if e, ok := d["escape"].(bool); ok {
		escape = e
	}
	multiple := false
	switch m := d["multiple"].(type) {
	case bool:
		multiple = m
	case string:
		multiple = isTrue(m)
	}

	opts := normalizeRichOptions(d["options"])
	// Prepend empty option when requested.
	switch emp := d["empty"].(type) {
	case bool:
		if emp {
			opts = append([]SelectOption{{Value: "", Text: ""}}, opts...)
		}
	case string:
		if emp != "" {
			opts = append([]SelectOption{{Value: "", Text: emp}}, opts...)
		}
	case map[string]string:
		var prep []SelectOption
		for _, k := range slices.Sorted(maps.Keys(emp)) {
			prep = append(prep, SelectOption{Value: k, Text: emp[k]})
		}
		opts = append(prep, opts...)
	}

	selected := toStringList(d["val"])
	var disabledVals []string
	allDisabled := false
	switch dis := d["disabled"].(type) {
	case bool:
		allDisabled = dis
	case []string:
		disabledVals = dis
		delete(d, "disabled")
	case []any:
		for _, item := range dis {
			disabledVals = append(disabledVals, fmt.Sprint(item))
		}
		delete(d, "disabled")
	}
	if !allDisabled {
		delete(d, "disabled")
	}

	content := w.renderOptions(opts, selected, disabledVals, escape, d["templateVars"])

	tmpl := "select"
	if multiple {
		tmpl = "selectMultiple"
		delete(d, "multiple")
	}
	nameStr := fmt.Sprint(d["name"])
	if escape {
		nameStr = html.EscapeString(nameStr)
	}
	out, _ := w.templates.Format(tmpl, map[string]any{
		"name":         nameStr,
		"content":      content,
		"templateVars": d["templateVars"],
		"attrs":        FormatAttributesMap(d, "name", "options", "empty", "val", "multiple"),
	})
	return out
}

func (w *SelectBoxWidget) renderOptions(opts []SelectOption, selected, disabled []string, escape bool, tmplVars any) string {
	var b strings.Builder
	for _, o := range opts {
		if len(o.Children) > 0 {
			label := o.Text
			if escape {
				label = html.EscapeString(label)
			}
			inner := w.renderOptions(o.Children, selected, disabled, escape, tmplVars)
			s, _ := w.templates.Format("optgroup", map[string]any{
				"label":        label,
				"content":      inner,
				"templateVars": tmplVars,
				"attrs":        FormatAttributesMap(o.Attrs),
			})
			b.WriteString(s)
			continue
		}
		attrs := maps.Clone(o.Attrs)
		if attrs == nil {
			attrs = map[string]any{}
		}
		if slices.Contains(selected, o.Value) {
			attrs["selected"] = true
		}
		if slices.Contains(disabled, o.Value) {
			attrs["disabled"] = true
		}
		attrs["escape"] = escape
		val := o.Value
		txt := o.Text
		if escape {
			val = html.EscapeString(val)
			txt = html.EscapeString(txt)
		}
		s, _ := w.templates.Format("option", map[string]any{
			"value":        val,
			"text":         txt,
			"templateVars": tmplVars,
			"attrs":        FormatAttributesMap(attrs),
		})
		b.WriteString(s)
	}
	return b.String()
}

func (w *SelectBoxWidget) SecureFields(data map[string]any) []string {
	name, _ := data["name"].(string)
	if name == "" {
		return []string{}
	}
	if dis, ok := data["disabled"].(bool); ok && dis {
		return []string{}
	}
	return []string{name}
}

// --- RadioWidget ---

// RadioWidget renders radio button sets with labels and wrappers,
// CakePHP's RadioWidget.
type RadioWidget struct {
	templates *StringTemplate
	label     WidgetInterface
}

// NewRadioWidget creates a RadioWidget.
func NewRadioWidget(templates *StringTemplate, label WidgetInterface) *RadioWidget {
	if templates == nil {
		templates = defaultSet().form
	}
	if label == nil {
		label = NewNestingLabelWidget(templates)
	}
	return &RadioWidget{templates: templates, label: label}
}

func (w *RadioWidget) Render(data map[string]any, ctx FormContextInterface) string {
	d := map[string]any{
		"name":         "",
		"options":      nil,
		"disabled":     nil,
		"val":          nil,
		"escape":       true,
		"label":        true,
		"empty":        false,
		"nestedInput":  true,
		"idPrefix":     nil,
		"templateVars": map[string]any{},
	}
	maps.Copy(d, data)

	escape := true
	if e, ok := d["escape"].(bool); ok {
		escape = e
	}
	nestedInput := true
	if ni, ok := d["nestedInput"].(bool); ok {
		nestedInput = ni
	}
	opts := normalizeRichOptions(d["options"])
	switch emp := d["empty"].(type) {
	case bool:
		if emp {
			opts = append([]SelectOption{{Value: "", Text: "empty"}}, slices.DeleteFunc(slices.Clone(opts), func(o SelectOption) bool { return o.Value == "" })...)
		}
	case string:
		if emp != "" {
			opts = append([]SelectOption{{Value: "", Text: emp}}, slices.DeleteFunc(slices.Clone(opts), func(o SelectOption) bool { return o.Value == "" })...)
		}
	}

	selectedVal := ""
	hasSelected := false
	if d["val"] != nil {
		selectedVal = radioString(d["val"])
		hasSelected = true
	}

	var disabledVals []string
	allDisabled := false
	switch dis := d["disabled"].(type) {
	case bool:
		allDisabled = dis
	case []string:
		disabledVals = dis
	case []any:
		for _, item := range dis {
			disabledVals = append(disabledVals, fmt.Sprint(item))
		}
	}

	nameStr := fmt.Sprint(d["name"])
	idPrefix, _ := d["idPrefix"].(string)
	baseID := domID(nameStr)
	if idPrefix != "" {
		baseID = domID(idPrefix + "-" + nameStr)
	}
	if explicitID, ok := d["id"].(string); ok && explicitID != "" {
		baseID = explicitID
	}

	var usedSuffixes []string
	var b strings.Builder
	for _, o := range opts {
		rid := strings.Trim(baseID+"-"+idSuffix(o.Value, &usedSuffixes), "-")
		isChecked := hasSelected && selectedVal == o.Value
		isDisabled := allDisabled || slices.Contains(disabledVals, o.Value)

		radioAttrs := maps.Clone(d)
		delete(radioAttrs, "name")
		delete(radioAttrs, "options")
		delete(radioAttrs, "val")
		delete(radioAttrs, "label")
		delete(radioAttrs, "empty")
		delete(radioAttrs, "nestedInput")
		delete(radioAttrs, "idPrefix")
		delete(radioAttrs, "hiddenField")
		delete(radioAttrs, "disabled")
		maps.Copy(radioAttrs, o.Attrs)
		optLabelAttrs, _ := o.Attrs["label"].(map[string]any)
		delete(radioAttrs, "label")
		if explicitOptID, ok := o.Attrs["id"].(string); ok && explicitOptID != "" {
			rid = explicitOptID
		}
		radioAttrs["id"] = rid
		if isChecked {
			radioAttrs["checked"] = true
		}
		if isDisabled {
			radioAttrs["disabled"] = true
		}

		valStr := o.Value
		if escape {
			valStr = html.EscapeString(valStr)
		}
		input := ""
		input, _ = w.templates.Format("radio", map[string]any{
			"name":         html.EscapeString(nameStr),
			"value":        valStr,
			"templateVars": d["templateVars"],
			"attrs":        FormatAttributesMap(radioAttrs),
		})

		var labelHTML string
		var wrapperInput string
		labelOpt := d["label"]
		if labelOpt == false {
			labelHTML = input
		} else {
			lData := map[string]any{
				"text":         o.Text,
				"for":          rid,
				"escape":       escape,
				"templateVars": d["templateVars"],
			}
			if lm, ok := labelOpt.(map[string]any); ok {
				maps.Copy(lData, lm)
			}
			if optLabelAttrs != nil {
				maps.Copy(lData, optLabelAttrs)
			}
			if isChecked {
				if sc, ok := w.templates.Get("selectedClass"); ok && sc != "" {
					if cur, ok := lData["class"].(string); ok && cur != "" {
						lData["class"] = AddClassNames(cur, sc)
					} else {
						lData["class"] = sc
					}
				}
			}
			if nestedInput {
				lData["input"] = input
				labelHTML = w.label.Render(lData, ctx)
			} else {
				wrapperInput = input
				labelHTML = NewLabelWidget(w.templates).Render(lData, ctx)
			}
		}
		activeStr := ""
		if isChecked {
			activeStr = "active"
		}
		wrapped, _ := w.templates.Format("radioWrapper", map[string]any{
			"input":        wrapperInput,
			"label":        labelHTML,
			"active":       activeStr,
			"templateVars": d["templateVars"],
		})
		b.WriteString(wrapped)
	}
	if _, hasContainer := w.templates.Get("radioContainer"); hasContainer {
		out, _ := w.templates.Format("radioContainer", map[string]any{
			"content":      b.String(),
			"templateVars": d["templateVars"],
		})
		return out
	}
	return b.String()
}

func (w *RadioWidget) SecureFields(data map[string]any) []string {
	name, _ := data["name"].(string)
	if name == "" {
		return []string{}
	}
	if dis, ok := data["disabled"].(bool); ok && dis {
		return []string{}
	}
	return []string{name}
}

// --- MultiCheckboxWidget ---

// MultiCheckboxWidget renders a list of checkboxes for selecting multiple
// values, CakePHP's MultiCheckboxWidget.
type MultiCheckboxWidget struct {
	templates *StringTemplate
	label     WidgetInterface
}

// NewMultiCheckboxWidget creates a MultiCheckboxWidget.
func NewMultiCheckboxWidget(templates *StringTemplate, label WidgetInterface) *MultiCheckboxWidget {
	if templates == nil {
		templates = defaultSet().form
	}
	if label == nil {
		label = NewNestingLabelWidget(templates)
	}
	return &MultiCheckboxWidget{templates: templates, label: label}
}

func (w *MultiCheckboxWidget) Render(data map[string]any, ctx FormContextInterface) string {
	d := map[string]any{
		"name":         "",
		"escape":       true,
		"options":      nil,
		"disabled":     nil,
		"val":          nil,
		"idPrefix":     nil,
		"label":        true,
		"nestedInput":  true,
		"templateVars": map[string]any{},
	}
	maps.Copy(d, data)

	escape := true
	if e, ok := d["escape"].(bool); ok {
		escape = e
	}
	nestedInput := true
	if ni, ok := d["nestedInput"].(bool); ok {
		nestedInput = ni
	}
	opts := normalizeRichOptions(d["options"])
	selected := toStringList(d["val"])

	var disabledVals []string
	allDisabled := false
	switch dis := d["disabled"].(type) {
	case bool:
		allDisabled = dis
	case []string:
		disabledVals = dis
	case []any:
		for _, item := range dis {
			disabledVals = append(disabledVals, fmt.Sprint(item))
		}
	}

	nameStr := fmt.Sprint(d["name"])
	if !strings.HasSuffix(nameStr, "[]") {
		nameStr += "[]"
	}
	idPrefix, _ := d["idPrefix"].(string)
	baseID := domID(strings.TrimSuffix(nameStr, "[]"))
	if idPrefix != "" {
		baseID = domID(idPrefix + "-" + strings.TrimSuffix(nameStr, "[]"))
	}

	var usedSuffixes []string
	return w.renderMultiOptions(opts, d, ctx, nameStr, baseID, selected, disabledVals, allDisabled, escape, nestedInput, &usedSuffixes)
}

func (w *MultiCheckboxWidget) renderMultiOptions(
	opts []SelectOption,
	d map[string]any,
	ctx FormContextInterface,
	nameStr, baseID string,
	selected, disabledVals []string,
	allDisabled, escape, nestedInput bool,
	usedSuffixes *[]string,
) string {
	var b strings.Builder
	for _, o := range opts {
		if len(o.Children) > 0 {
			legendText := o.Text
			if escape {
				legendText = html.EscapeString(legendText)
			}
			title, _ := w.templates.Format("multicheckboxTitle", map[string]any{
				"text":         legendText,
				"templateVars": d["templateVars"],
			})
			inner := w.renderMultiOptions(o.Children, d, ctx, nameStr, baseID, selected, disabledVals, allDisabled, escape, nestedInput, usedSuffixes)
			wrapped, _ := w.templates.Format("multicheckboxWrapper", map[string]any{
				"content":      title + inner,
				"attrs":        FormatAttributesMap(o.Attrs),
				"templateVars": d["templateVars"],
			})
			b.WriteString(wrapped)
			continue
		}
		cid := strings.Trim(baseID+"-"+idSuffix(o.Value, usedSuffixes), "-")
		if explicitOptID, ok := o.Attrs["id"].(string); ok && explicitOptID != "" {
			cid = explicitOptID
		}
		isChecked := slices.Contains(selected, o.Value)
		isDisabled := allDisabled || slices.Contains(disabledVals, o.Value)

		cbAttrs := maps.Clone(d)
		delete(cbAttrs, "name")
		delete(cbAttrs, "options")
		delete(cbAttrs, "val")
		delete(cbAttrs, "label")
		delete(cbAttrs, "nestedInput")
		delete(cbAttrs, "idPrefix")
		delete(cbAttrs, "disabled")
		maps.Copy(cbAttrs, o.Attrs)
		cbAttrs["id"] = cid
		if isChecked {
			cbAttrs["checked"] = true
		}
		if isDisabled {
			cbAttrs["disabled"] = true
		}

		valStr := o.Value
		if escape {
			valStr = html.EscapeString(valStr)
		}
		box, _ := w.templates.Format("checkbox", map[string]any{
			"name":         html.EscapeString(nameStr),
			"value":        valStr,
			"templateVars": d["templateVars"],
			"attrs":        FormatAttributesMap(cbAttrs),
		})

		var labelHTML string
		var wrapperInput string
		labelOpt := d["label"]
		if labelOpt == false {
			if tmpl, _ := w.templates.Get("checkboxWrapper"); strings.Contains(tmpl, "{{input}}") {
				wrapperInput = box
			} else {
				labelHTML = box
			}
		} else {
			lData := map[string]any{
				"text":         o.Text,
				"for":          cid,
				"escape":       escape,
				"templateVars": d["templateVars"],
			}
			if lm, ok := labelOpt.(map[string]any); ok {
				maps.Copy(lData, lm)
			}
			if isChecked {
				if sc, ok := w.templates.Get("selectedClass"); ok && sc != "" {
					if cur, ok := lData["class"].(string); ok && cur != "" {
						lData["class"] = AddClassNames(cur, sc)
					} else {
						lData["class"] = sc
					}
				}
			}
			if nestedInput {
				lData["input"] = box
				labelHTML = w.label.Render(lData, ctx)
			} else {
				wrapperInput = box
				if tmpl, _ := w.templates.Get("checkboxWrapper"); strings.Contains(tmpl, "{{input}}") {
					labelHTML = NewLabelWidget(w.templates).Render(lData, ctx)
				} else {
					labelHTML = box + NewLabelWidget(w.templates).Render(lData, ctx)
				}
			}
		}

		wrapped, _ := w.templates.Format("checkboxWrapper", map[string]any{
			"input":        wrapperInput,
			"label":        labelHTML,
			"templateVars": d["templateVars"],
		})
		b.WriteString(wrapped)
	}
	return b.String()
}

func (w *MultiCheckboxWidget) SecureFields(data map[string]any) []string {
	name, _ := data["name"].(string)
	if name == "" {
		return []string{}
	}
	if dis, ok := data["disabled"].(bool); ok && dis {
		return []string{}
	}
	if !strings.HasSuffix(name, "[]") {
		name += "[]"
	}
	return []string{name}
}

// --- Option conversion helpers ---

func normalizeRichOptions(choices any) []SelectOption {
	switch c := choices.(type) {
	case nil:
		return nil
	case []SelectOption:
		return c
	case []Option:
		out := make([]SelectOption, len(c))
		for i, o := range c {
			out[i] = SelectOption{Value: o.Value, Text: o.Text}
		}
		return out
	case []orm.ListEntry:
		out := make([]SelectOption, len(c))
		for i, e := range c {
			out[i] = SelectOption{Value: text(e.Key), Text: text(e.Value)}
		}
		return out
	case []string:
		out := make([]SelectOption, len(c))
		for i, t := range c {
			out[i] = SelectOption{Value: fmt.Sprint(i), Text: t}
		}
		return out
	case map[string]string:
		keys := slices.Sorted(maps.Keys(c))
		out := make([]SelectOption, len(keys))
		for i, k := range keys {
			out[i] = SelectOption{Value: k, Text: c[k]}
		}
		return out
	case []map[string]any:
		out := make([]SelectOption, 0, len(c))
		for _, m := range c {
			so := SelectOption{Attrs: map[string]any{}}
			for k, v := range m {
				switch k {
				case "value":
					so.Value = text(v)
				case "text":
					so.Text = text(v)
				default:
					so.Attrs[k] = v
				}
			}
			out = append(out, so)
		}
		return out
	case map[string]any:
		keys := slices.Sorted(maps.Keys(c))
		out := make([]SelectOption, 0, len(keys))
		for _, k := range keys {
			v := c[k]
			switch sub := v.(type) {
			case map[string]string, map[string]any, []Option, []SelectOption, []map[string]any:
				out = append(out, SelectOption{Text: k, Children: normalizeRichOptions(sub)})
			default:
				out = append(out, SelectOption{Value: k, Text: text(v)})
			}
		}
		return out
	}
	return nil
}

func toStringList(v any) []string {
	switch x := v.(type) {
	case nil:
		return nil
	case bool:
		if x {
			return []string{"1"}
		}
		return []string{"0"}
	case string:
		return []string{x}
	case []string:
		return x
	case []int:
		out := make([]string, len(x))
		for i, n := range x {
			out[i] = fmt.Sprint(n)
		}
		return out
	case []any:
		out := make([]string, len(x))
		for i, item := range x {
			if b, ok := item.(bool); ok {
				if b {
					out[i] = "1"
				} else {
					out[i] = "0"
				}
			} else {
				out[i] = text(item)
			}
		}
		return out
	default:
		return []string{text(x)}
	}
}
