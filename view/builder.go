package view

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
)

// Config merge strategy constants matching ViewBuilder::MERGE_*.
const (
	MergeDeep    = "deep"
	MergeShallow = "shallow"
)

// ErrMissingView is wrapped by MissingViewError when a view class name cannot
// be resolved.
var ErrMissingView = errors.New("missing view class")

// MissingViewError reports a missing view class name, CakePHP's
// MissingViewException.
type MissingViewError struct {
	Class string
}

func (e *MissingViewError) Error() string {
	return fmt.Sprintf("View class `%s` is missing.", e.Class)
}

func (e *MissingViewError) Unwrap() error { return ErrMissingView }

// DefaultConfigProvider is an optional interface a view Class may implement
// to supply default configuration merged with Builder options.
type DefaultConfigProvider interface {
	DefaultConfig() map[string]any
}

// DefaultLayoutProvider is an optional interface a view Class may implement
// to override the default layout name when Builder.Layout() is empty (e.g.
// AjaxView uses "ajax").
type DefaultLayoutProvider interface {
	DefaultLayout() string
}

// ViewInitializer is an optional interface a view Class may implement to run
// initialization logic on a newly built View (e.g. setting response status).
type ViewInitializer interface {
	Initialize(v *View)
}

var (
	viewClassesMu sync.RWMutex
	viewClasses   = map[string]Class{
		"View":                HTMLView,
		"HTML":                HTMLView,
		"HTMLView":            HTMLView,
		"Json":                JSONView,
		"JsonView":            JSONView,
		"JSON":                JSONView,
		"JSONView":            JSONView,
		"Xml":                 XMLView,
		"XmlView":             XMLView,
		"XML":                 XMLView,
		"XMLView":             XMLView,
		"Ajax":                AjaxView,
		"AjaxView":            AjaxView,
		"NegotiationRequired": NegotiationRequiredView,
	}
)

// RegisterViewClass registers a named view Class (such as "App", "CustomJson",
// or "MyPlugin.Pdf") so Builder.SetClassName can resolve it.
func RegisterViewClass(name string, class Class) {
	viewClassesMu.Lock()
	defer viewClassesMu.Unlock()
	viewClasses[name] = class
}

// UnregisterViewClass removes a named view Class registered with
// RegisterViewClass (useful for test cleanup).
func UnregisterViewClass(name string) {
	viewClassesMu.Lock()
	defer viewClassesMu.Unlock()
	delete(viewClasses, name)
}

func resolveViewClass(name string) (Class, bool) {
	viewClassesMu.RLock()
	defer viewClassesMu.RUnlock()
	if c, ok := viewClasses[name]; ok {
		return c, true
	}
	if strings.HasSuffix(name, "View") {
		if c, ok := viewClasses[strings.TrimSuffix(name, "View")]; ok {
			return c, true
		}
	} else {
		if c, ok := viewClasses[name+"View"]; ok {
			return c, true
		}
	}
	switch strings.ToLower(strings.TrimSuffix(name, "View")) {
	case "json":
		return JSONView, true
	case "xml":
		return XMLView, true
	case "ajax":
		return AjaxView, true
	case "html":
		return HTMLView, true
	}
	return nil, false
}

// Builder collects what a view is built from: its variables, template,
// layout and options. It ports CakePHP's ViewBuilder. A controller has one
// (controller.BaseController.ViewBuilder) and builds its View from it when
// it renders. String properties CakePHP keeps as null are "" here.
type Builder struct {
	vars                map[string]any
	options             map[string]any
	helpers             map[string]map[string]any
	template            string
	templatePath        string
	layout              string
	layoutPath          string
	plugin              string
	theme               string
	name                string
	class               Class
	className           string
	noAutoLayout        bool
	configMergeStrategy string
}

// NewBuilder returns an empty builder: no variables, the default layout,
// automatic layout on, deep merge strategy. The zero Builder is the same.
func NewBuilder() *Builder {
	return &Builder{
		vars:                map[string]any{},
		options:             map[string]any{},
		helpers:             map[string]map[string]any{},
		configMergeStrategy: MergeDeep,
	}
}

// SetVar sets the view variable name to value.
func (b *Builder) SetVar(name string, value any) *Builder {
	if b.vars == nil {
		b.vars = map[string]any{}
	}
	b.vars[name] = value
	return b
}

// SetVars merges data into the view variables, or replaces them when merge
// is false.
func (b *Builder) SetVars(data map[string]any, merge bool) *Builder {
	if !merge || b.vars == nil {
		b.vars = map[string]any{}
	}
	maps.Copy(b.vars, data)
	return b
}

// HasVar reports whether the view variable name is set, even to nil.
func (b *Builder) HasVar(name string) bool {
	_, ok := b.vars[name]
	return ok
}

// Var returns the view variable name, nil when it is not set.
func (b *Builder) Var(name string) any { return b.vars[name] }

// Vars returns a copy of the view variables.
func (b *Builder) Vars() map[string]any { return maps.Clone(b.vars) }

// SetTemplate sets the template's name, by default the action's.
func (b *Builder) SetTemplate(name string) *Builder {
	b.template = name
	return b
}

// Template returns the template's name.
func (b *Builder) Template() string { return b.template }

// SetTemplatePath sets the directory of the template under templates/, by
// default the controller's name ("Articles", "Admin/Articles").
func (b *Builder) SetTemplatePath(path string) *Builder {
	b.templatePath = path
	return b
}

// TemplatePath returns the template's directory.
func (b *Builder) TemplatePath() string { return b.templatePath }

// SetLayout sets the layout's name; "" means the default layout.
func (b *Builder) SetLayout(name string) *Builder {
	b.layout = name
	return b
}

// Layout returns the layout's name.
func (b *Builder) Layout() string { return b.layout }

// SetLayoutPath sets the directory of the layout under templates/layout/.
func (b *Builder) SetLayoutPath(path string) *Builder {
	b.layoutPath = path
	return b
}

// LayoutPath returns the layout's directory.
func (b *Builder) LayoutPath() string { return b.layoutPath }

// SetPlugin sets the plugin the templates are looked up in.
func (b *Builder) SetPlugin(name string) *Builder {
	b.plugin = name
	return b
}

// Plugin returns the plugin the templates are looked up in.
func (b *Builder) Plugin() string { return b.plugin }

// SetTheme sets the theme (a plugin) whose templates take precedence.
func (b *Builder) SetTheme(name string) *Builder {
	b.theme = name
	return b
}

// Theme returns the theme.
func (b *Builder) Theme() string { return b.theme }

// SetName sets the view's name, by default the controller's.
func (b *Builder) SetName(name string) *Builder {
	b.name = name
	return b
}

// Name returns the view's name.
func (b *Builder) Name() string { return b.name }

// SetClass sets the view class to build (JSONView for JSON),
// ViewBuilder::setClassName; nil is the HTML view. A class set here wins
// over the controller's choice by extension or Accept header.
func (b *Builder) SetClass(class Class) *Builder {
	b.class = class
	return b
}

// Class returns the view class set with SetClass, nil when none was set.
func (b *Builder) Class() Class { return b.class }

// SetClassName sets the view class by registered name (e.g. "Json", "Xml",
// "Ajax", "View", or a name registered with RegisterViewClass).
func (b *Builder) SetClassName(name string) *Builder {
	b.className = name
	if name == "" {
		b.class = nil
	}
	return b
}

// ClassName returns the view class name set with SetClassName.
func (b *Builder) ClassName() string { return b.className }

// EnableAutoLayout turns wrapping the template in its layout on or off.
func (b *Builder) EnableAutoLayout(enable bool) *Builder {
	b.noAutoLayout = !enable
	return b
}

// DisableAutoLayout renders the template without a layout.
func (b *Builder) DisableAutoLayout() *Builder { return b.EnableAutoLayout(false) }

// IsAutoLayoutEnabled reports whether the template is wrapped in a layout.
func (b *Builder) IsAutoLayoutEnabled() bool { return !b.noAutoLayout }

// SetOption sets an option passed to the view class.
func (b *Builder) SetOption(name string, value any) *Builder {
	if b.options == nil {
		b.options = map[string]any{}
	}
	b.options[name] = value
	return b
}

// Option returns the option name, nil when it is not set.
func (b *Builder) Option(name string) any { return b.options[name] }

// SetOptions merges opts into the builder's options (or replaces them when
// merge is false), ViewBuilder::setOptions.
func (b *Builder) SetOptions(opts map[string]any, merge ...bool) *Builder {
	doMerge := true
	if len(merge) > 0 {
		doMerge = merge[0]
	}
	if !doMerge || b.options == nil {
		b.options = map[string]any{}
	}
	maps.Copy(b.options, opts)
	return b
}

// Options returns a copy of all view options, ViewBuilder::getOptions.
func (b *Builder) Options() map[string]any {
	if b.options == nil {
		return map[string]any{}
	}
	return maps.Clone(b.options)
}

// SetConfigMergeStrategy sets how builder options merge with the view class's
// default config (MergeDeep or MergeShallow). Panics on invalid strategy.
func (b *Builder) SetConfigMergeStrategy(strategy string) *Builder {
	if strategy != MergeDeep && strategy != MergeShallow {
		panic(fmt.Sprintf("view: invalid merge strategy %q; valid options are `deep`, `shallow`", strategy))
	}
	b.configMergeStrategy = strategy
	return b
}

// ConfigMergeStrategy returns the config merge strategy (MergeDeep by default).
func (b *Builder) ConfigMergeStrategy() string {
	if b.configMergeStrategy == "" {
		return MergeDeep
	}
	return b.configMergeStrategy
}

// AddHelper adds a helper to the builder (overwriting any existing config for
// its alias), supporting "Plugin.Helper" syntax, ViewBuilder::addHelper.
func (b *Builder) AddHelper(helper string, options ...map[string]any) *Builder {
	if b.helpers == nil {
		b.helpers = map[string]map[string]any{}
	}
	cfg := map[string]any{}
	if len(options) > 0 && options[0] != nil {
		maps.Copy(cfg, options[0])
	}
	plugin, name := splitPluginName(helper)
	if plugin != "" {
		cfg["className"] = helper
	}
	b.helpers[name] = cfg
	return b
}

// AddHelpers adds multiple helpers (strings or map[string]any /
// map[string]map[string]any), ViewBuilder::addHelpers.
func (b *Builder) AddHelpers(helpers ...any) *Builder {
	if b.helpers == nil {
		b.helpers = map[string]map[string]any{}
	}
	for alias, cfg := range NormalizeHelperSlice(helpers...) {
		b.helpers[alias] = cfg
	}
	return b
}

// SetHelpers resets the builder's helpers and sets them to helpers,
// ViewBuilder::setHelpers.
func (b *Builder) SetHelpers(helpers ...any) *Builder {
	b.helpers = map[string]map[string]any{}
	return b.AddHelpers(helpers...)
}

// Helpers returns a copy of the configured helpers, ViewBuilder::getHelpers.
func (b *Builder) Helpers() map[string]map[string]any {
	out := make(map[string]map[string]any, len(b.helpers))
	for k, v := range b.helpers {
		out[k] = maps.Clone(v)
	}
	return out
}

// MarshalJSON serializes the builder to a JSON object with CakePHP's property
// names (_template, _layout, _helpers, _className, _autoLayout,
// _configMergeStrategy, etc.), ViewBuilder::jsonSerialize.
func (b *Builder) MarshalJSON() ([]byte, error) {
	m := map[string]any{
		"_autoLayout":          !b.noAutoLayout,
		"_configMergeStrategy": b.ConfigMergeStrategy(),
	}
	if b.templatePath != "" {
		m["_templatePath"] = b.templatePath
	}
	if b.template != "" {
		m["_template"] = b.template
	}
	if b.plugin != "" {
		m["_plugin"] = b.plugin
	}
	if b.theme != "" {
		m["_theme"] = b.theme
	}
	if b.layout != "" {
		m["_layout"] = b.layout
	}
	if b.layoutPath != "" {
		m["_layoutPath"] = b.layoutPath
	}
	if b.name != "" {
		m["_name"] = b.name
	}
	if b.className != "" {
		m["_className"] = b.className
	}
	if len(b.options) > 0 {
		m["_options"] = b.options
	}
	if len(b.helpers) > 0 {
		m["_helpers"] = b.helpers
	}
	if len(b.vars) > 0 {
		cleanVars := make(map[string]any, len(b.vars))
		for k, v := range b.vars {
			cv, err := sanitizeJSONVar(k, v)
			if err != nil {
				return nil, err
			}
			cleanVars[k] = cv
		}
		m["_vars"] = cleanVars
	}
	return json.Marshal(m)
}

func sanitizeJSONVar(key string, v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	if err, ok := v.(error); ok {
		return err.Error(), nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Func || rv.Kind() == reflect.Chan {
		return nil, fmt.Errorf("failed serializing the `%T` object in the `%s` view var", v, key)
	}
	if sub, ok := v.(map[string]any); ok {
		out := make(map[string]any, len(sub))
		for sk, sv := range sub {
			cv, err := sanitizeJSONVar(sk, sv)
			if err != nil {
				return nil, err
			}
			out[sk] = cv
		}
		return out, nil
	}
	return v, nil
}

// CreateFromArray configures b from a serialized map (such as the decoded
// output of MarshalJSON), ViewBuilder::createFromArray.
func (b *Builder) CreateFromArray(config map[string]any) *Builder {
	for k, v := range config {
		switch k {
		case "_templatePath":
			if s, ok := v.(string); ok {
				b.templatePath = s
			}
		case "_template":
			if s, ok := v.(string); ok {
				b.template = s
			}
		case "_plugin":
			if s, ok := v.(string); ok {
				b.plugin = s
			}
		case "_theme":
			if s, ok := v.(string); ok {
				b.theme = s
			}
		case "_layout":
			if s, ok := v.(string); ok {
				b.layout = s
			}
		case "_layoutPath":
			if s, ok := v.(string); ok {
				b.layoutPath = s
			}
		case "_name":
			if s, ok := v.(string); ok {
				b.name = s
			}
		case "_className":
			if s, ok := v.(string); ok {
				b.className = s
			}
		case "_autoLayout":
			if en, ok := v.(bool); ok {
				b.noAutoLayout = !en
			}
		case "_configMergeStrategy":
			if s, ok := v.(string); ok && (s == MergeDeep || s == MergeShallow) {
				b.configMergeStrategy = s
			}
		case "_options":
			if m, ok := v.(map[string]any); ok {
				b.SetOptions(m, false)
			}
		case "_vars":
			if m, ok := v.(map[string]any); ok {
				b.SetVars(m, false)
			}
		case "_helpers":
			b.SetHelpers(v)
		}
	}
	return b
}

// Build returns the view the builder describes, rendering templates from
// set for req (ViewBuilder::build). req may be nil, for a view that is not
// rendered for a request; its helpers then have no request data.
func (b *Builder) Build(set *Templates, req *cakehttp.ServerRequest) *View {
	v, err := b.BuildWith(set, req, nil, nil)
	if err != nil {
		// Fall back to HTMLView if SetClassName was not used; Build only errors
		// for an explicit unknown ClassName.
		panic(err)
	}
	return v
}

// BuildWith constructs a View with optional response and event manager,
// returning MissingViewError if SetClassName names an unregistered view class.
func (b *Builder) BuildWith(set *Templates, req *cakehttp.ServerRequest, resp *cakehttp.Response, events *event.Manager) (*View, error) {
	class := b.class
	if class == nil {
		if b.className != "" {
			c, ok := resolveViewClass(b.className)
			if !ok {
				return nil, &MissingViewError{Class: b.className}
			}
			class = c
		} else if appView, ok := resolveViewClass("App"); ok {
			class = appView
		} else {
			class = HTMLView
		}
	}

	layout := b.layout
	if layout == "" {
		if dlp, ok := class.(DefaultLayoutProvider); ok {
			layout = dlp.DefaultLayout()
		} else {
			layout = "default"
		}
	}

	var defaultCfg map[string]any
	if dcp, ok := class.(DefaultConfigProvider); ok {
		defaultCfg = dcp.DefaultConfig()
	}
	ic := core.NewInstanceConfig(defaultCfg)
	if len(b.options) > 0 {
		if b.ConfigMergeStrategy() == MergeShallow {
			_ = ic.ConfigShallow(b.options)
		} else {
			_ = ic.MergeConfig(b.options)
		}
	}

	if resp == nil {
		resp = cakehttp.NewResponse()
	}

	v := &View{
		InstanceConfig:      ic,
		class:               class,
		className:           b.className,
		templates:           set,
		vars:                maps.Clone(b.vars),
		template:            b.template,
		templatePath:        b.templatePath,
		layout:              layout,
		layoutPath:          b.layoutPath,
		plugin:              b.plugin,
		theme:               b.theme,
		name:                b.name,
		autoLayout:          !b.noAutoLayout,
		blocks:              NewViewBlock(),
		request:             req,
		response:            resp,
		elementCache:        "default",
		configMergeStrategy: b.ConfigMergeStrategy(),
		configuredHelpers:   b.Helpers(),
	}
	if v.vars == nil {
		v.vars = map[string]any{}
	}
	if events != nil {
		v.SetEventManager(events)
	}
	if ct := class.ContentType(); ct != "" && ct != TypeMatchAll {
		v.contentType = ct
		respType := v.response.Header().Get("Content-Type")
		if respType == "" || strings.HasPrefix(respType, "text/html") {
			_ = v.response.SetType(ct)
		}
	}
	if initer, ok := class.(ViewInitializer); ok {
		initer.Initialize(v)
	}

	v.form = newFormHelper(req, v.Var, set.templateSet().form)
	v.form.view = v
	v.flash = &FlashHelper{view: v}

	// Load configured helpers (except when serialized view is serializing without templates).
	if len(v.configuredHelpers) > 0 && !isSerializingWithoutTemplate(class, v) {
		if err := v.LoadHelpers(); err != nil {
			return nil, err
		}
	}

	return v, nil
}

func isSerializingWithoutTemplate(class Class, v *View) bool {
	if class != JSONView && class != XMLView {
		return false
	}
	ser := v.GetConfig("serialize")
	if ser == nil || ser == false {
		return false
	}
	return true
}
