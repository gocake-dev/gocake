package view

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/utility/cakehash"
)

// ErrMissingStringTemplate is returned by StringTemplate.Format for a
// template name the set does not have.
var ErrMissingStringTemplate = errors.New("cannot find template")

// ErrInvalidStringTemplate is returned by StringTemplate.AddMap when a
// template value is nil or not a string.
var ErrInvalidStringTemplate = errors.New("invalid string template")

// StringTemplate formats the small HTML snippets helpers write from named
// templates with {{placeholders}}, CakePHP's StringTemplate:
//
//	t := view.NewStringTemplate(map[string]string{"link": `<a href="{{url}}">{{text}}</a>`})
//	out, err := t.Format("link", map[string]any{"url": "/", "text": "Home"})
//
// Format does not escape: helpers escape the values they pass in.
// Templates are compiled once when added. A StringTemplate is not safe for
// concurrent changes; helpers work on their own Clone.
type StringTemplate struct {
	templates map[string]string
	compiled  map[string]compiledTemplate
	stack     []templateState
	required  map[string]string
}

// compiledTemplate is a template split at its placeholders: parts has one
// element more than names.
type compiledTemplate struct {
	parts []string
	names []string
}

type templateState struct {
	templates map[string]string
	compiled  map[string]compiledTemplate
}

// placeholder is the {{name}} syntax of a template.
var placeholder = regexp.MustCompile(`\{\{([\w.]+)\}\}`)

// NewStringTemplate returns a StringTemplate holding templates.
func NewStringTemplate(templates map[string]string) *StringTemplate {
	t := &StringTemplate{templates: map[string]string{}, compiled: map[string]compiledTemplate{}}
	return t.Add(templates)
}

// Add adds or replaces templates, StringTemplate::add, and returns t.
func (t *StringTemplate) Add(templates map[string]string) *StringTemplate {
	if t.templates == nil {
		t.templates = map[string]string{}
		t.compiled = map[string]compiledTemplate{}
	}
	for name, src := range templates {
		t.templates[name] = src
		t.compiled[name] = compile(src)
	}
	return t
}

// AddMap adds templates from a map[string]any, validating that every value is
// a non-nil string (returning ErrInvalidStringTemplate otherwise), matching
// StringTemplate::add's validation in CakePHP.
func (t *StringTemplate) AddMap(templates map[string]any) error {
	clean := make(map[string]string, len(templates))
	for name, raw := range templates {
		s, ok := raw.(string)
		if !ok {
			return fmt.Errorf("%w: string template `%s` is not valid", ErrInvalidStringTemplate, name)
		}
		clean[name] = s
	}
	t.Add(clean)
	return nil
}

// Load loads a template set by registered name (LookupTemplateSet) or from a
// JSON config file (app config path or "Plugin.file" via core.AppPlugins()),
// matching StringTemplate::load.
func (t *StringTemplate) Load(file string, configDir ...string) error {
	if file == "" {
		return errors.New("string template filename cannot be an empty string")
	}
	// Check registered template sets first if no explicit dir override.
	if len(configDir) == 0 {
		if set, ok := LookupTemplateSet(file); ok {
			t.Add(set.Form)
			t.Add(set.Paginator)
			return nil
		}
	}

	plugin, key := splitPluginName(file)
	var baseDir string
	if plugin != "" {
		p, err := core.AppPlugins().Get(plugin)
		if err != nil {
			return fmt.Errorf("could not load configuration file `%s`: %w", file, err)
		}
		baseDir = p.ConfigPath()
	} else if len(configDir) > 0 && configDir[0] != "" {
		baseDir = configDir[0]
	} else if dir, ok := core.AppConfig().Read("App.paths.config").(string); ok && dir != "" {
		baseDir = dir
	} else {
		baseDir = "config"
	}

	path := filepath.Join(baseDir, key)
	if !strings.HasSuffix(path, ".json") {
		if _, err := os.Stat(path + ".json"); err == nil {
			path += ".json"
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("could not load configuration file `%s`: %w", file, err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		return fmt.Errorf("could not load configuration file `%s`: %w", file, err)
	}
	return t.AddMap(parsed)
}

func compile(src string) compiledTemplate {
	var c compiledTemplate
	last := 0
	for _, m := range placeholder.FindAllStringSubmatchIndex(src, -1) {
		c.parts = append(c.parts, src[last:m[0]])
		c.names = append(c.names, src[m[2]:m[3]])
		last = m[1]
	}
	c.parts = append(c.parts, src[last:])
	return c
}

// Get returns the template name, StringTemplate::get.
func (t *StringTemplate) Get(name string) (string, bool) {
	src, ok := t.templates[name]
	return src, ok
}

// Templates returns a copy of every template, StringTemplate::get() without
// a name.
func (t *StringTemplate) Templates() map[string]string {
	return maps.Clone(t.templates)
}

// Remove deletes the template name, StringTemplate::remove. Required
// FormHelper templates cannot be removed; use Add with an empty string.
func (t *StringTemplate) Remove(name string) {
	if _, required := t.required[name]; required {
		panic(fmt.Sprintf("view: cannot remove required form template %q; set it to an empty string instead", name))
	}
	delete(t.templates, name)
	delete(t.compiled, name)
}

// Push saves the current templates, so that a later Pop restores them,
// StringTemplate::push.
func (t *StringTemplate) Push() {
	t.stack = append(t.stack, templateState{maps.Clone(t.templates), maps.Clone(t.compiled)})
}

// Pop restores the templates saved by the last Push; with nothing pushed
// it does nothing, StringTemplate::pop.
func (t *StringTemplate) Pop() {
	if len(t.stack) == 0 {
		return
	}
	last := t.stack[len(t.stack)-1]
	t.stack = t.stack[:len(t.stack)-1]
	t.templates, t.compiled = last.templates, last.compiled
}

// Clone returns an independent copy of t's templates, without the pushed
// states.
func (t *StringTemplate) Clone() *StringTemplate {
	return &StringTemplate{templates: maps.Clone(t.templates), compiled: maps.Clone(t.compiled), required: maps.Clone(t.required)}
}

// Format fills the template name with data, StringTemplate::format. A
// placeholder without data is empty. A value is written as a string;
// a []string is joined without a separator, as PHP implodes an array. The
// key "templateVars" may hold a map[string]string or map[string]any of further
// values, which do not replace the data's own. Values are not escaped.
func (t *StringTemplate) Format(name string, data map[string]any) (string, error) {
	c, ok := t.compiled[name]
	if !ok {
		return "", fmt.Errorf("%w named `%s`", ErrMissingStringTemplate, name)
	}
	varsStr, _ := data["templateVars"].(map[string]string)
	varsAny, _ := data["templateVars"].(map[string]any)
	var b strings.Builder
	for i, part := range c.parts {
		b.WriteString(part)
		if i == len(c.names) {
			break
		}
		key := c.names[i]
		v, ok := data[key]
		if key == "templateVars" {
			v, ok = nil, false
		}
		if !ok {
			if s, found := varsStr[key]; found {
				v = s
			} else if a, found := varsAny[key]; found {
				v = a
			}
		}
		switch v := v.(type) {
		case nil:
		case string:
			b.WriteString(v)
		case []string:
			b.WriteString(strings.Join(v, ""))
		case []any:
			for _, item := range v {
				if item != nil {
					fmt.Fprint(&b, item)
				}
			}
		default:
			fmt.Fprint(&b, v)
		}
	}
	return b.String(), nil
}

// compactAttributes are the boolean attributes FormatAttributes writes in
// their minimized form.
var compactAttributes = map[string]bool{
	"allowfullscreen": true, "async": true, "autofocus": true, "autoload": true, "autoplay": true,
	"checked": true, "compact": true, "controls": true, "declare": true, "default": true,
	"defaultchecked": true, "defaultmuted": true, "defaultselected": true, "defer": true,
	"disabled": true, "enabled": true, "formnovalidate": true, "hidden": true, "indeterminate": true,
	"inert": true, "ismap": true, "itemscope": true, "loop": true, "multiple": true, "muted": true,
	"nohref": true, "noresize": true, "noshade": true, "novalidate": true, "nowrap": true,
	"open": true, "pauseonexit": true, "readonly": true, "required": true, "reversed": true,
	"scoped": true, "seamless": true, "selected": true, "sortable": true, "truespeed": true,
	"typemustmatch": true, "visible": true,
}

// attributeKey is a name written without escaping.
var attributeKey = regexp.MustCompile(`\A(\w|[.-])+\z`)

// FormatAttributes writes attributes as ` name="value"` pairs in their
// order, StringTemplate::formatAttributes. Values are escaped unless the
// attribute "escape" is "false"; names are escaped unless they are made of
// word characters, dots and dashes. A boolean attribute (disabled,
// selected, ...) is written minimized when its value is "1", "true" or its
// own name, and left out otherwise. The attributes "escape", "idPrefix",
// "templateVars", "fieldName" and those named in exclude are not written.
// The result is "" or starts with a space.
func FormatAttributes(attributes [][2]string, exclude ...string) string {
	escape := true
	for _, a := range attributes {
		if a[0] == "escape" {
			escape = a[1] != "false" && a[1] != "0" && a[1] != ""
		}
	}
	var out []string
	for _, a := range attributes {
		key, value := a[0], a[1]
		switch {
		case key == "escape", key == "idPrefix", key == "templateVars", key == "fieldName":
			continue
		case slices.Contains(exclude, key):
			continue
		}
		if s := formatAttribute(key, value, escape); s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return " " + strings.Join(out, " ")
}

// FormatAttributesMap formats a map[string]any of HTML attributes (supporting
// bool, int, string, []string, []any, and nil/false omission), sorted by key
// unless ordered via AttrPair slice.
func FormatAttributesMap(attrs map[string]any, exclude ...string) string {
	if len(attrs) == 0 {
		return ""
	}
	escape := true
	if raw, ok := attrs["escape"]; ok {
		switch e := raw.(type) {
		case bool:
			escape = e
		case string:
			escape = e != "false" && e != "0" && e != ""
		}
	}
	keys := slices.Sorted(maps.Keys(attrs))
	var out []string
	for _, key := range keys {
		switch {
		case key == "escape", key == "idPrefix", key == "templateVars", key == "fieldName":
			continue
		case slices.Contains(exclude, key):
			continue
		}
		val := attrs[key]
		if val == nil || val == false {
			continue
		}
		if s := formatAttributeAny(key, val, escape); s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return " " + strings.Join(out, " ")
}

// Attr represents an ordered attribute name/value pair for helpers that want
// deterministic attribute ordering with typed values.
type Attr struct {
	Key   string
	Value any
}

// FormatAttributesOrdered formats an ordered slice of Attr pairs.
func FormatAttributesOrdered(attrs []Attr, exclude ...string) string {
	escape := true
	for _, a := range attrs {
		if a.Key == "escape" {
			switch e := a.Value.(type) {
			case bool:
				escape = e
			case string:
				escape = e != "false" && e != "0" && e != ""
			}
		}
	}
	var out []string
	for _, a := range attrs {
		switch {
		case a.Key == "escape", a.Key == "idPrefix", a.Key == "templateVars", a.Key == "fieldName":
			continue
		case slices.Contains(exclude, a.Key):
			continue
		}
		if a.Value == nil || a.Value == false {
			continue
		}
		if s := formatAttributeAny(a.Key, a.Value, escape); s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return " " + strings.Join(out, " ")
}

func formatAttributeAny(key string, value any, escape bool) string {
	var strVal string
	switch v := value.(type) {
	case string:
		strVal = v
	case []string:
		strVal = strings.Join(v, " ")
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			parts = append(parts, fmt.Sprint(item))
		}
		strVal = strings.Join(parts, " ")
	case bool:
		if v {
			strVal = "true"
		} else {
			return ""
		}
	case int:
		strVal = strconv.Itoa(v)
	default:
		strVal = fmt.Sprint(v)
	}
	// Numeric key => value="value"
	if _, err := strconv.Atoi(key); err == nil {
		return strVal + `="` + strVal + `"`
	}
	return formatAttribute(key, strVal, escape)
}

func formatAttribute(key, value string, escape bool) string {
	minimized := compactAttributes[key]
	if !attributeKey.MatchString(key) {
		key = html.EscapeString(key)
	}
	if minimized {
		if value == "1" || value == "true" || value == key {
			return key + `="` + key + `"`
		}
		return ""
	}
	if escape {
		value = html.EscapeString(value)
	}
	return key + `="` + value + `"`
}

// AddClassNames returns the classes of existing followed by those of add
// that are not there yet, StringTemplate::addClassNames. Both are
// space-separated class lists.
func AddClassNames(existing, add string) string {
	var out []string
	for _, c := range append(strings.Fields(existing), strings.Fields(add)...) {
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return strings.Join(out, " ")
}

// AddClassNamesAny merges existing and add class lists (accepting string,
// []string, or map[string]any where truthy values add the key and falsey
// values remove the key), returning a deduplicated slice, matching
// StringTemplate::addClassNames.
func AddClassNamesAny(existing, add any) []string {
	var cur []string
	switch e := existing.(type) {
	case string:
		if e != "" {
			cur = strings.Split(e, " ")
		}
	case []string:
		cur = slices.Clone(e)
	}

	var toAdd []string
	remove := map[string]bool{}
	switch n := add.(type) {
	case string:
		if n != "" {
			toAdd = strings.Split(n, " ")
		}
	case []string:
		toAdd = n
	case map[string]bool:
		for _, k := range slices.Sorted(maps.Keys(n)) {
			if n[k] {
				toAdd = append(toAdd, k)
			} else {
				remove[k] = true
			}
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(n)) {
			if isTruthyClassVal(n[k]) {
				toAdd = append(toAdd, k)
			} else {
				remove[k] = true
			}
		}
	}

	out := make([]string, 0, len(cur)+len(toAdd))
	for _, c := range cur {
		if !remove[c] && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	for _, c := range toAdd {
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

func isTruthyClassVal(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != "" && x != "0"
	default:
		return true
	}
}

// AddClass adds CSS classes to an attributes map under useIndex (default
// "class"), supporting dot paths via cakehash.Insert, matching
// StringTemplate::addClass.
func AddClass(input map[string]any, newClass any, useIndex ...string) map[string]any {
	key := "class"
	if len(useIndex) > 0 && useIndex[0] != "" {
		key = useIndex[0]
	}
	if input == nil {
		input = map[string]any{}
	}
	if newClass == nil || newClass == false || newClass == "" {
		return input
	}
	existing := cakehash.Get(input, key, nil)
	merged := AddClassNamesAny(existing, newClass)
	res, err := cakehash.Insert(maps.Clone(input), key, merged)
	if err != nil {
		out := maps.Clone(input)
		out[key] = merged
		return out
	}
	if m, ok := res.(map[string]any); ok {
		return m
	}
	out := maps.Clone(input)
	out[key] = merged
	return out
}

// StringTemplateMixin embeds *core.InstanceConfig and provides the methods of
// CakePHP's StringTemplateTrait (SetTemplates, Templates, Template,
// FormatTemplate, Templater) for helpers and widgets.
type StringTemplateMixin struct {
	*core.InstanceConfig
	templater *StringTemplate
}

// NewStringTemplateMixin creates a StringTemplateMixin with defaultConfig.
func NewStringTemplateMixin(defaultConfig map[string]any) *StringTemplateMixin {
	return &StringTemplateMixin{
		InstanceConfig: core.NewInstanceConfig(defaultConfig),
	}
}

// Templater returns the mixin's StringTemplate, initializing it lazily from
// the "templates" config entry (either a map[string]string, map[string]any,
// or a template set name/file string).
func (m *StringTemplateMixin) Templater() *StringTemplate {
	if m.templater == nil {
		m.templater = NewStringTemplate(nil)
		if m.InstanceConfig != nil {
			switch raw := m.GetConfig("templates").(type) {
			case map[string]string:
				m.templater.Add(raw)
			case map[string]any:
				_ = m.templater.AddMap(raw)
			case string:
				if raw != "" {
					_ = m.templater.Load(raw)
				}
			}
		}
	}
	return m.templater
}

// SetTemplates adds templates to the mixin's templater,
// StringTemplateTrait::setTemplates.
func (m *StringTemplateMixin) SetTemplates(templates map[string]string) *StringTemplateMixin {
	m.Templater().Add(templates)
	return m
}

// Templates returns a copy of all templates, StringTemplateTrait::getTemplates.
func (m *StringTemplateMixin) Templates() map[string]string {
	return m.Templater().Templates()
}

// Template returns a single template by name, StringTemplateTrait::getTemplate.
func (m *StringTemplateMixin) Template(name string) string {
	s, _ := m.Templater().Get(name)
	return s
}

// FormatTemplate formats the named template with data,
// StringTemplateTrait::formatTemplate.
func (m *StringTemplateMixin) FormatTemplate(name string, data map[string]any) (string, error) {
	return m.Templater().Format(name, data)
}
