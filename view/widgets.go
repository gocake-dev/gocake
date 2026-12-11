package view

import (
	"errors"
	"fmt"
	"html"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/i18n"
)

// WidgetInterface is CakePHP's View\Widget\WidgetInterface: renders a form
// control widget from data and context and lists fields to secure.
type WidgetInterface interface {
	Render(data map[string]any, ctx FormContextInterface) string
	SecureFields(data map[string]any) []string
}

// WidgetConstructor creates a widget from a StringTemplate and dependent
// widgets.
type WidgetConstructor func(templates *StringTemplate, deps []WidgetInterface) WidgetInterface

// WidgetViewConstructor creates a widget that also receives the *View instance.
type WidgetViewConstructor func(templates *StringTemplate, v *View, deps []WidgetInterface) WidgetInterface

// WidgetSpec pairs a WidgetConstructor with the names of dependent widgets
// that WidgetLocator should resolve and pass in.
type WidgetSpec struct {
	Constructor     WidgetConstructor
	ViewConstructor WidgetViewConstructor
	Deps            []string
}

// ErrMissingWidget is returned by WidgetLocator.Get when a widget cannot be found.
var ErrMissingWidget = errors.New("unknown widget")

// WidgetLocator resolves, constructs, and caches form input widgets,
// CakePHP's View\Widget\WidgetLocator.
type WidgetLocator struct {
	templates *StringTemplate
	view      *View
	widgets   map[string]any
	resolved  map[string]WidgetInterface
}

// NewWidgetLocator constructs a WidgetLocator using templates and optional
// initial widget definitions.
func NewWidgetLocator(templates *StringTemplate, v *View, widgets ...map[string]any) *WidgetLocator {
	if templates == nil {
		templates = defaultSet().form.Clone()
	}
	wl := &WidgetLocator{
		templates: templates,
		view:      v,
		widgets:   map[string]any{},
		resolved:  map[string]WidgetInterface{},
	}
	for _, m := range widgets {
		wl.Load(m)
	}
	return wl
}

// Add registers a widget (WidgetInterface, WidgetSpec, WidgetConstructor, or
// string class/alias name) under name, WidgetLocator::add.
func (wl *WidgetLocator) Add(name string, spec any) *WidgetLocator {
	wl.widgets[name] = spec
	delete(wl.resolved, name)
	return wl
}

// Load registers multiple widgets from a map, WidgetLocator::load.
func (wl *WidgetLocator) Load(widgets map[string]any) *WidgetLocator {
	for name, spec := range widgets {
		wl.Add(name, spec)
	}
	return wl
}

// Clear removes all registered and resolved widgets, WidgetLocator::clear.
func (wl *WidgetLocator) Clear() {
	wl.widgets = map[string]any{}
	wl.resolved = map[string]WidgetInterface{}
}

// Get returns the widget registered under name (resolving built-in widgets
// automatically), WidgetLocator::get.
func (wl *WidgetLocator) Get(name string) (WidgetInterface, error) {
	if w, ok := wl.resolved[name]; ok {
		return w, nil
	}
	if spec, ok := wl.widgets[name]; ok {
		w, err := wl.resolveSpec(name, spec)
		if err != nil {
			return nil, err
		}
		wl.resolved[name] = w
		return w, nil
	}
	if w := wl.builtinWidget(name); w != nil {
		wl.resolved[name] = w
		return w, nil
	}
	if name != "_default" {
		if _, hasDef := wl.widgets["_default"]; hasDef {
			return wl.Get("_default")
		}
	}
	return nil, fmt.Errorf("%w `%s`", ErrMissingWidget, name)
}

func (wl *WidgetLocator) resolveSpec(name string, spec any) (WidgetInterface, error) {
	switch s := spec.(type) {
	case WidgetInterface:
		return s, nil
	case WidgetConstructor:
		return s(wl.templates, nil), nil
	case WidgetViewConstructor:
		return s(wl.templates, wl.view, nil), nil
	case WidgetSpec:
		deps := make([]WidgetInterface, 0, len(s.Deps))
		for _, depName := range s.Deps {
			d, err := wl.Get(depName)
			if err != nil {
				return nil, err
			}
			deps = append(deps, d)
		}
		if s.ViewConstructor != nil {
			return s.ViewConstructor(wl.templates, wl.view, deps), nil
		}
		return s.Constructor(wl.templates, deps), nil
	case string:
		if w := wl.builtinWidget(s); w != nil {
			return w, nil
		}
		return nil, fmt.Errorf("%w `%s` (for `%s`)", ErrMissingWidget, s, name)
	default:
		return nil, fmt.Errorf("widget `%s` must implement WidgetInterface, got %T", name, spec)
	}
}

func (wl *WidgetLocator) builtinWidget(name string) WidgetInterface {
	switch name {
	case "basic", "text", "_default":
		return NewBasicWidget(wl.templates)
	case "button":
		return NewButtonWidget(wl.templates)
	case "checkbox":
		return NewCheckboxWidget(wl.templates)
	case "date", "time", "datetime", "datetime-local", "month", "week":
		return NewDateTimeWidget(wl.templates)
	case "file":
		return NewFileWidget(wl.templates)
	case "label":
		return NewLabelWidget(wl.templates)
	case "nestingLabel":
		return NewNestingLabelWidget(wl.templates)
	case "textarea":
		return NewTextareaWidget(wl.templates)
	case "select":
		return NewSelectBoxWidget(wl.templates)
	case "year":
		return NewYearWidget(wl.templates)
	case "radio":
		lbl, _ := wl.Get("nestingLabel")
		return NewRadioWidget(wl.templates, lbl)
	case "multicheckbox":
		lbl, _ := wl.Get("nestingLabel")
		return NewMultiCheckboxWidget(wl.templates, lbl)
	}
	return nil
}

// --- BasicWidget ---

// BasicWidget renders basic <input> controls, CakePHP's BasicWidget.
type BasicWidget struct {
	templates *StringTemplate
}

// NewBasicWidget creates a BasicWidget.
func NewBasicWidget(templates *StringTemplate) *BasicWidget {
	if templates == nil {
		templates = defaultSet().form
	}
	return &BasicWidget{templates: templates}
}

func (w *BasicWidget) Render(data map[string]any, _ FormContextInterface) string {
	d := map[string]any{
		"name":         "",
		"val":          nil,
		"type":         "text",
		"escape":       true,
		"templateVars": map[string]any{},
	}
	maps.Copy(d, data)
	d["value"] = d["val"]
	delete(d, "val")
	if d["value"] == nil {
		delete(d, "value")
	}
	typeStr := fmt.Sprint(d["type"])
	nameStr := fmt.Sprint(d["name"])
	out, _ := w.templates.Format("input", map[string]any{
		"name":         html.EscapeString(nameStr),
		"type":         html.EscapeString(typeStr),
		"templateVars": d["templateVars"],
		"attrs":        FormatAttributesMap(d, "name", "type"),
	})
	return out
}

func (w *BasicWidget) SecureFields(data map[string]any) []string {
	name, _ := data["name"].(string)
	if name == "" {
		return []string{}
	}
	if dis, ok := data["disabled"].(bool); ok && dis {
		return []string{}
	}
	return []string{name}
}

// --- ButtonWidget ---

// ButtonWidget renders <button> elements, CakePHP's ButtonWidget.
type ButtonWidget struct {
	templates *StringTemplate
}

// NewButtonWidget creates a ButtonWidget.
func NewButtonWidget(templates *StringTemplate) *ButtonWidget {
	if templates == nil {
		templates = defaultSet().form
	}
	return &ButtonWidget{templates: templates}
}

func (w *ButtonWidget) Render(data map[string]any, _ FormContextInterface) string {
	d := map[string]any{
		"text":         "",
		"type":         "submit",
		"escapeTitle":  true,
		"templateVars": map[string]any{},
	}
	maps.Copy(d, data)
	txt := fmt.Sprint(d["text"])
	if esc, ok := d["escapeTitle"].(bool); ok && esc {
		txt = html.EscapeString(txt)
	}
	out, _ := w.templates.Format("button", map[string]any{
		"text":         txt,
		"templateVars": d["templateVars"],
		"attrs":        FormatAttributesMap(d, "text", "escapeTitle"),
	})
	return out
}

func (w *ButtonWidget) SecureFields(map[string]any) []string { return []string{} }

// --- CheckboxWidget ---

// CheckboxWidget renders <input type="checkbox">, CakePHP's CheckboxWidget.
type CheckboxWidget struct {
	templates *StringTemplate
}

// NewCheckboxWidget creates a CheckboxWidget.
func NewCheckboxWidget(templates *StringTemplate) *CheckboxWidget {
	if templates == nil {
		templates = defaultSet().form
	}
	return &CheckboxWidget{templates: templates}
}

func (w *CheckboxWidget) Render(data map[string]any, _ FormContextInterface) string {
	d := map[string]any{
		"name":         "",
		"value":        1,
		"val":          nil,
		"disabled":     false,
		"checked":      false,
		"templateVars": map[string]any{},
	}
	maps.Copy(d, data)
	if _, hasChecked := data["checked"]; !hasChecked {
		if val := d["val"]; val != nil {
			d["checked"] = phpString(val) == phpString(d["value"])
		}
	}
	delete(d, "val")
	nameStr := fmt.Sprint(d["name"])
	valStr := phpString(d["value"])
	out, _ := w.templates.Format("checkbox", map[string]any{
		"name":         html.EscapeString(nameStr),
		"value":        html.EscapeString(valStr),
		"templateVars": d["templateVars"],
		"attrs":        FormatAttributesMap(d, "name", "value"),
	})
	return out
}

func (w *CheckboxWidget) SecureFields(data map[string]any) []string {
	name, _ := data["name"].(string)
	if name == "" {
		return []string{}
	}
	if dis, ok := data["disabled"].(bool); ok && dis {
		return []string{}
	}
	return []string{name}
}

// --- FileWidget ---

// FileWidget renders <input type="file">, CakePHP's FileWidget.
type FileWidget struct {
	templates *StringTemplate
}

// NewFileWidget creates a FileWidget.
func NewFileWidget(templates *StringTemplate) *FileWidget {
	if templates == nil {
		templates = defaultSet().form
	}
	return &FileWidget{templates: templates}
}

func (w *FileWidget) Render(data map[string]any, _ FormContextInterface) string {
	d := map[string]any{
		"name":         "",
		"escape":       true,
		"templateVars": map[string]any{},
	}
	maps.Copy(d, data)
	delete(d, "val")
	delete(d, "value")
	nameStr := fmt.Sprint(d["name"])
	if m, ok := d["multiple"].(bool); ok && m && !strings.HasSuffix(nameStr, "[]") {
		nameStr += "[]"
	}
	out, _ := w.templates.Format("file", map[string]any{
		"name":         html.EscapeString(nameStr),
		"templateVars": d["templateVars"],
		"attrs":        FormatAttributesMap(d, "name"),
	})
	return out
}

func (w *FileWidget) SecureFields(data map[string]any) []string {
	name, _ := data["name"].(string)
	if name == "" {
		return []string{}
	}
	if dis, ok := data["disabled"].(bool); ok && dis {
		return []string{}
	}
	return []string{name}
}

// --- LabelWidget ---

// LabelWidget renders <label>, CakePHP's LabelWidget.
type LabelWidget struct {
	templates *StringTemplate
}

// NewLabelWidget creates a LabelWidget.
func NewLabelWidget(templates *StringTemplate) *LabelWidget {
	if templates == nil {
		templates = defaultSet().form
	}
	return &LabelWidget{templates: templates}
}

func (w *LabelWidget) Render(data map[string]any, _ FormContextInterface) string {
	d := map[string]any{
		"text":         "",
		"escape":       true,
		"templateVars": map[string]any{},
	}
	maps.Copy(d, data)
	txt := fmt.Sprint(d["text"])
	if esc, ok := d["escape"].(bool); ok && esc {
		txt = html.EscapeString(txt)
	}
	out, _ := w.templates.Format("label", map[string]any{
		"text":         txt,
		"templateVars": d["templateVars"],
		"attrs":        FormatAttributesMap(d, "text"),
	})
	return out
}

func (w *LabelWidget) SecureFields(map[string]any) []string { return []string{} }

// --- NestingLabelWidget ---

// NestingLabelWidget renders a label wrapping an input, CakePHP's NestingLabelWidget.
type NestingLabelWidget struct {
	templates *StringTemplate
}

// NewNestingLabelWidget creates a NestingLabelWidget.
func NewNestingLabelWidget(templates *StringTemplate) *NestingLabelWidget {
	if templates == nil {
		templates = defaultSet().form
	}
	return &NestingLabelWidget{templates: templates}
}

func (w *NestingLabelWidget) Render(data map[string]any, _ FormContextInterface) string {
	d := map[string]any{
		"text":         "",
		"input":        "",
		"hidden":       "",
		"escape":       true,
		"templateVars": map[string]any{},
	}
	maps.Copy(d, data)
	txt := fmt.Sprint(d["text"])
	if esc, ok := d["escape"].(bool); ok && esc {
		txt = html.EscapeString(txt)
	}
	out, _ := w.templates.Format("nestingLabel", map[string]any{
		"hidden":       fmt.Sprint(d["hidden"]),
		"input":        fmt.Sprint(d["input"]),
		"text":         txt,
		"templateVars": d["templateVars"],
		"attrs":        FormatAttributesMap(d, "text", "input", "hidden"),
	})
	return out
}

func (w *NestingLabelWidget) SecureFields(map[string]any) []string { return []string{} }

// --- TextareaWidget ---

// TextareaWidget renders <textarea>, CakePHP's TextareaWidget.
type TextareaWidget struct {
	templates *StringTemplate
}

// NewTextareaWidget creates a TextareaWidget.
func NewTextareaWidget(templates *StringTemplate) *TextareaWidget {
	if templates == nil {
		templates = defaultSet().form
	}
	return &TextareaWidget{templates: templates}
}

func (w *TextareaWidget) Render(data map[string]any, _ FormContextInterface) string {
	d := map[string]any{
		"name":         "",
		"val":          "",
		"escape":       true,
		"templateVars": map[string]any{},
	}
	maps.Copy(d, data)
	val := ""
	if d["val"] != nil {
		val = fmt.Sprint(d["val"])
	}
	if esc, ok := d["escape"].(bool); ok && esc {
		val = html.EscapeString(val)
	}
	nameStr := fmt.Sprint(d["name"])
	out, _ := w.templates.Format("textarea", map[string]any{
		"name":         html.EscapeString(nameStr),
		"value":        val,
		"templateVars": d["templateVars"],
		"attrs":        FormatAttributesMap(d, "name", "val"),
	})
	return out
}

func (w *TextareaWidget) SecureFields(data map[string]any) []string {
	name, _ := data["name"].(string)
	if name == "" {
		return []string{}
	}
	if dis, ok := data["disabled"].(bool); ok && dis {
		return []string{}
	}
	return []string{name}
}

// --- DateTimeWidget ---

// DateTimeWidget renders HTML5 date/time/datetime-local/month/week inputs,
// CakePHP's DateTimeWidget.
type DateTimeWidget struct {
	templates *StringTemplate
}

// NewDateTimeWidget creates a DateTimeWidget.
func NewDateTimeWidget(templates *StringTemplate) *DateTimeWidget {
	if templates == nil {
		templates = defaultSet().form
	}
	return &DateTimeWidget{templates: templates}
}

// ValidateType checks whether typ is a valid HTML5 date/time input type.
func (w *DateTimeWidget) ValidateType(typ string) error {
	switch typ {
	case "datetime-local", "datetime", "date", "time", "month", "week":
		return nil
	default:
		return fmt.Errorf("invalid type `%s` for input tag, expected datetime-local, date, time, month or week", typ)
	}
}

func (w *DateTimeWidget) Render(data map[string]any, ctx FormContextInterface) string {
	out, _ := w.RenderE(data, ctx)
	return out
}

// RenderE renders the DateTimeWidget, returning an error if data["type"] is invalid.
func (w *DateTimeWidget) RenderE(data map[string]any, ctx FormContextInterface) (string, error) {
	d := map[string]any{
		"name":         "",
		"val":          nil,
		"type":         "datetime-local",
		"escape":       true,
		"timezone":     nil,
		"format":       "",
		"templateVars": map[string]any{},
	}
	maps.Copy(d, data)

	typ := fmt.Sprint(d["type"])
	if err := w.ValidateType(typ); err != nil {
		return "", err
	}
	if typ == "datetime" {
		typ = "datetime-local"
		d["type"] = typ
	}
	customFmt, _ := d["format"].(string)

	// Set default step unless caller explicitly passed "step" or "format".
	if _, hasStep := data["step"]; !hasStep {
		if customFmt == "" {
			if typ == "datetime-local" || typ == "time" {
				d["step"] = "1"
			}
			if fn, _ := d["fieldName"].(string); fn != "" && ctx != nil {
				switch ctx.Type(fn) {
				case "datetimefractional", "timestampfractional", "timestamptimezone":
					d["step"] = "0.001"
				}
			}
		}
	} else if d["step"] == false || d["step"] == nil {
		delete(d, "step")
	}

	var tz *time.Location
	switch tv := d["timezone"].(type) {
	case *time.Location:
		tz = tv
	case string:
		if tv != "" {
			if loc, err := time.LoadLocation(tv); err == nil {
				tz = loc
			}
		}
	}

	stepVal := d["step"]
	formatted := formatDateTimeWidgetValue(d["val"], typ, stepVal, customFmt, tz)
	if formatted != "" {
		d["value"] = formatted
	} else {
		delete(d, "value")
	}
	delete(d, "val")
	delete(d, "format")
	delete(d, "timezone")
	delete(d, "fieldName")
	if d["step"] == nil || d["step"] == false {
		delete(d, "step")
	}
	nameStr := fmt.Sprint(d["name"])
	out, _ := w.templates.Format("input", map[string]any{
		"name":         html.EscapeString(nameStr),
		"type":         html.EscapeString(typ),
		"templateVars": d["templateVars"],
		"attrs":        FormatAttributesMap(d, "name", "type"),
	})
	return out, nil
}

func formatDateTimeWidgetValue(val any, typ string, step any, customFmt string, tz *time.Location) string {
	if val == nil || val == "" {
		return ""
	}
	var t time.Time
	hasTime := false
	switch v := val.(type) {
	case time.Time:
		if v.IsZero() {
			return ""
		}
		t, hasTime = v, true
	case *time.Time:
		if v == nil || v.IsZero() {
			return ""
		}
		t, hasTime = *v, true
	case i18n.DateTime:
		t, hasTime = v.Time(), true
	case *i18n.DateTime:
		if v != nil {
			t, hasTime = v.Time(), true
		}
	case database.Date:
		if v.IsZero() {
			return ""
		}
		t, hasTime = time.Date(v.Year, v.Month, v.Day, 0, 0, 0, 0, time.UTC), true
	case *database.Date:
		if v == nil || v.IsZero() {
			return ""
		}
		t, hasTime = time.Date(v.Year, v.Month, v.Day, 0, 0, 0, 0, time.UTC), true
	case database.TimeOfDay:
		t, hasTime = time.Date(2000, 1, 1, v.Hour, v.Minute, v.Second, v.Microsecond*1000, time.UTC), true
	case *database.TimeOfDay:
		if v != nil {
			t, hasTime = time.Date(2000, 1, 1, v.Hour, v.Minute, v.Second, v.Microsecond*1000, time.UTC), true
		}
	case int:
		t, hasTime = time.Unix(int64(v), 0).UTC(), true
	case int64:
		t, hasTime = time.Unix(v, 0).UTC(), true
	case string:
		if dt, err := i18n.NewDateTime(v); err == nil {
			t, hasTime = dt.Time(), true
		} else {
			return v
		}
	default:
		return fmt.Sprint(val)
	}
	if !hasTime {
		return ""
	}
	if tz != nil {
		t = t.In(tz)
	}
	if customFmt != "" {
		return i18n.DateTimeFromTime(t).Format(customFmt)
	}
	stepStr := ""
	if step != nil {
		stepStr = fmt.Sprint(step)
	}
	withMillis := stepStr == "any" || strings.HasPrefix(stepStr, "0.")
	withSecs := stepStr == "1" || stepStr == ""
	if stepStr != "" && stepStr != "1" && !withMillis {
		if n, err := strconv.Atoi(stepStr); err == nil && n%60 == 0 {
			withSecs = false
		}
	}
	switch typ {
	case "date":
		return t.Format("2006-01-02")
	case "month":
		return t.Format("2006-01")
	case "week":
		y, wk := t.ISOWeek()
		return fmt.Sprintf("%04d-W%02d", y, wk)
	case "time":
		if withMillis {
			return t.Format("15:04:05.000")
		}
		if withSecs {
			return t.Format("15:04:05")
		}
		return t.Format("15:04")
	default: // datetime-local
		if withMillis {
			return t.Format("2006-01-02T15:04:05.000")
		}
		if withSecs {
			return t.Format("2006-01-02T15:04:05")
		}
		return t.Format("2006-01-02T15:04")
	}
}

func (w *DateTimeWidget) SecureFields(data map[string]any) []string {
	name, _ := data["name"].(string)
	if name == "" {
		return []string{}
	}
	if dis, ok := data["disabled"].(bool); ok && dis {
		return []string{}
	}
	return []string{name}
}

// --- YearWidget ---

// YearWidget renders a <select> of years, CakePHP's YearWidget.
type YearWidget struct {
	selectBox *SelectBoxWidget
}

// NewYearWidget creates a YearWidget.
func NewYearWidget(templates *StringTemplate) *YearWidget {
	return &YearWidget{selectBox: NewSelectBoxWidget(templates)}
}

func (w *YearWidget) Render(data map[string]any, ctx FormContextInterface) string {
	d := maps.Clone(data)
	if d == nil {
		d = map[string]any{}
	}
	nowYear := time.Now().Year()
	minY := nowYear - 5
	maxY := nowYear + 5
	if v, ok := d["min"].(int); ok {
		minY = v
	}
	if v, ok := d["max"].(int); ok {
		maxY = v
	}
	if val := d["val"]; val != nil && val != "" {
		if yr, err := strconv.Atoi(fmt.Sprint(val)); err == nil && yr > 0 {
			if yr < minY {
				minY = yr
			}
			if yr > maxY {
				maxY = yr
			}
		}
	}
	order := "desc"
	if v, ok := d["order"].(string); ok && v != "" {
		order = strings.ToLower(v)
	}
	delete(d, "min")
	delete(d, "max")
	delete(d, "order")

	var opts []Option
	if order == "asc" {
		for y := minY; y <= maxY; y++ {
			s := strconv.Itoa(y)
			opts = append(opts, Option{Value: s, Text: s})
		}
	} else {
		for y := maxY; y >= minY; y-- {
			s := strconv.Itoa(y)
			opts = append(opts, Option{Value: s, Text: s})
		}
	}
	d["options"] = opts
	return w.selectBox.Render(d, ctx)
}

func (w *YearWidget) SecureFields(data map[string]any) []string {
	return w.selectBox.SecureFields(data)
}

var _ = slices.Contains[[]string, string]
