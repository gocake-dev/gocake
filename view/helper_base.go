package view

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
)

// ErrMissingHelper is wrapped by MissingHelperError when a requested helper
// cannot be resolved.
var ErrMissingHelper = errors.New("missing helper")

// MissingHelperError reports a helper class/factory that could not be found,
// CakePHP's MissingHelperException.
type MissingHelperError struct {
	Class  string
	Plugin string
}

func (e *MissingHelperError) Error() string {
	if e.Plugin != "" {
		return fmt.Sprintf("Helper class `%s.%s` could not be found.", e.Plugin, e.Class)
	}
	return fmt.Sprintf("Helper class `%s` could not be found.", e.Class)
}

func (e *MissingHelperError) Unwrap() error { return ErrMissingHelper }

// HelperConstructor constructs a helper bound to v with config.
type HelperConstructor func(v *View, config map[string]any) any

// HelperInitializer is an optional interface a helper may implement to run
// initialization logic after construction (CakePHP's Helper::initialize).
type HelperInitializer interface {
	Initialize(config map[string]any)
}

// BaseHelper provides the shared state and methods of CakePHP's Helper base
// class: InstanceConfig, bound *View, dependent helper lazy loading,
// AddClass, ConfirmJS, and DebugInfo.
type BaseHelper struct {
	*core.InstanceConfig
	view            *View
	helpers         map[string]map[string]any
	helperInstances map[string]any
	eventMap        map[string]event.Listener
}

// NewBaseHelper constructs a BaseHelper bound to v with defaultConfig and
// user config merged on top.
func NewBaseHelper(v *View, defaultConfig, config map[string]any) *BaseHelper {
	ic := core.NewInstanceConfig(defaultConfig)
	if len(config) > 0 {
		_ = ic.MergeConfig(config)
	}
	return &BaseHelper{
		InstanceConfig:  ic,
		view:            v,
		helpers:         map[string]map[string]any{},
		helperInstances: map[string]any{},
		eventMap:        map[string]event.Listener{},
	}
}

// View returns the View instance this helper is bound to, Helper::getView.
func (h *BaseHelper) View() *View { return h.view }

// SetDependentHelpers declares helpers that this helper lazily loads via
// Helper(name) (CakePHP's Helper::$helpers).
func (h *BaseHelper) SetDependentHelpers(helpers map[string]map[string]any) {
	h.helpers = NormalizeHelperMap(helpers)
}

// Helper returns a dependent helper declared via SetDependentHelpers, loading
// it lazily through View.LoadHelper with enabled=false (matching CakePHP's
// Helper::__get). Returns nil if name is not declared.
func (h *BaseHelper) Helper(name string) any {
	if inst, ok := h.helperInstances[name]; ok {
		return inst
	}
	cfg, ok := h.helpers[name]
	if !ok || h.view == nil {
		return nil
	}
	merged := map[string]any{"enabled": false}
	maps.Copy(merged, cfg)
	inst, err := h.view.LoadHelper(name, merged)
	if err != nil {
		return nil
	}
	h.helperInstances[name] = inst
	return inst
}

// AddClass adds class to options[key] (default "class"), preserving slice or
// string representation, CakePHP's Helper::addClass.
func (h *BaseHelper) AddClass(options map[string]any, class string, key ...string) map[string]any {
	k := "class"
	if len(key) > 0 && key[0] != "" {
		k = key[0]
	}
	if options == nil {
		options = map[string]any{}
	}
	switch existing := options[k].(type) {
	case []string:
		options[k] = append(slices.Clone(existing), class)
	case string:
		if strings.TrimSpace(existing) != "" {
			options[k] = existing + " " + class
		} else {
			options[k] = class
		}
	default:
		options[k] = class
	}
	return options
}

// Confirm returns the onclick confirmation snippet, CakePHP's Helper::_confirm.
func (h *BaseHelper) Confirm(okCode, cancelCode string) string {
	return confirmCode(okCode, cancelCode)
}

// OnEvent registers a view lifecycle callback on this BaseHelper (e.g.
// "View.beforeRender", "View.afterRender", "View.beforeLayout",
// "View.afterLayout", "View.beforeRenderFile", "View.afterRenderFile").
func (h *BaseHelper) OnEvent(eventName string, fn event.Listener) {
	if h.eventMap == nil {
		h.eventMap = map[string]event.Listener{}
	}
	h.eventMap[eventName] = fn
}

// ImplementedEvents implements event.Subscriber, returning registered view
// lifecycle callbacks.
func (h *BaseHelper) ImplementedEvents() []event.Binding {
	keys := slices.Sorted(maps.Keys(h.eventMap))
	out := make([]event.Binding, 0, len(keys))
	for _, k := range keys {
		out = append(out, event.Bind(k, h.eventMap[k]))
	}
	return out
}

// DebugInfo returns a summary of the helper's state, Helper::__debugInfo.
func (h *BaseHelper) DebugInfo() map[string]any {
	return map[string]any{
		"helpers":           h.helpers,
		"implementedEvents": h.ImplementedEvents(),
		"_config":           h.Config(),
	}
}

// Global helper constructor registry (for built-in and app/plugin registered helpers).
var (
	helperConstructorsMu sync.RWMutex
	helperConstructors   = map[string]HelperConstructor{}
)

// RegisterHelperType registers a named helper constructor (e.g. "MyHelper" or
// "MyPlugin.MyHelper") so HelperRegistry.Load and Builder.AddHelper can resolve
// it by name.
func RegisterHelperType(name string, ctor HelperConstructor) {
	helperConstructorsMu.Lock()
	defer helperConstructorsMu.Unlock()
	helperConstructors[name] = ctor
}

// UnregisterHelperType removes a helper constructor registered with
// RegisterHelperType (primarily for test cleanup).
func UnregisterHelperType(name string) {
	helperConstructorsMu.Lock()
	defer helperConstructorsMu.Unlock()
	delete(helperConstructors, name)
}

func lookupHelperConstructor(name string) (HelperConstructor, bool) {
	helperConstructorsMu.RLock()
	defer helperConstructorsMu.RUnlock()
	c, ok := helperConstructors[name]
	return c, ok
}

// NormalizeHelperMap normalizes a helper map so plugin-prefixed keys like
// "MyPlugin.Html" become "Html": {"className": "MyPlugin.Html", ...}.
func NormalizeHelperMap(in map[string]map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any, len(in))
	for k, cfg := range in {
		plugin, alias := splitPluginName(k)
		c := maps.Clone(cfg)
		if c == nil {
			c = map[string]any{}
		}
		if plugin != "" {
			c["className"] = k
		}
		out[alias] = c
	}
	return out
}

// NormalizeHelperSlice normalizes a mixed slice of helper names (string) or
// name->config maps into the canonical map[alias]config form, matching
// ObjectRegistry::normalizeArray.
func NormalizeHelperSlice(items ...any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, item := range items {
		switch x := item.(type) {
		case string:
			plugin, alias := splitPluginName(x)
			cfg := map[string]any{}
			if plugin != "" {
				cfg["className"] = x
			}
			out[alias] = cfg
		case map[string]map[string]any:
			maps.Copy(out, NormalizeHelperMap(x))
		case map[string]any:
			for k, v := range x {
				plugin, alias := splitPluginName(k)
				cfg := map[string]any{}
				if m, ok := v.(map[string]any); ok {
					maps.Copy(cfg, m)
				}
				if plugin != "" {
					cfg["className"] = k
				}
				out[alias] = cfg
			}
		}
	}
	return out
}

func splitPluginName(name string) (string, string) {
	if plugin, rest, ok := strings.Cut(name, "."); ok {
		return plugin, rest
	}
	return "", name
}

// HelperRegistry manages loaded helpers for a View instance, CakePHP's
// HelperRegistry. It tracks loaded helpers, supports aliasing via "className",
// lazy-loading (with plugin fallback), duplicate-config checks, unloading,
// and automatic event listener attachment.
type HelperRegistry struct {
	view         *View
	loaded       map[string]any
	loadedConfig map[string]map[string]any
	constructors map[string]HelperConstructor
	events       *event.Manager
}

// NewHelperRegistry creates a HelperRegistry attached to v.
func NewHelperRegistry(v *View) *HelperRegistry {
	var em *event.Manager
	if v != nil {
		em = v.EventManager()
	}
	return &HelperRegistry{
		view:         v,
		loaded:       map[string]any{},
		loadedConfig: map[string]map[string]any{},
		constructors: map[string]HelperConstructor{},
		events:       em,
	}
}

// EventManager returns the registry's event manager.
func (r *HelperRegistry) EventManager() *event.Manager {
	if r.events == nil && r.view != nil {
		r.events = r.view.EventManager()
	}
	if r.events == nil {
		r.events = event.NewManager()
	}
	return r.events
}

// SetEventManager replaces the registry's event manager.
func (r *HelperRegistry) SetEventManager(m *event.Manager) *HelperRegistry {
	r.events = m
	return r
}

// Register registers a per-registry helper constructor under name.
func (r *HelperRegistry) Register(name string, ctor HelperConstructor) *HelperRegistry {
	r.constructors[name] = ctor
	return r
}

// Load loads and returns a helper by name (optionally "Plugin.Helper") with
// config, CakePHP's HelperRegistry::load. Supported config keys:
//   - "className": alternate helper type name or already-constructed instance.
//   - "enabled": bool (default true); when true, helpers implementing
//     event.Listener are attached to the View's EventManager.
func (r *HelperRegistry) Load(name string, config ...map[string]any) (any, error) {
	cfg := map[string]any{}
	if len(config) > 0 && config[0] != nil {
		maps.Copy(cfg, config[0])
	}
	plugin, alias := splitPluginName(name)
	className := name
	var instance any
	if cn, ok := cfg["className"]; ok {
		switch x := cn.(type) {
		case string:
			if x != "" {
				className = x
			}
		default:
			if x != nil {
				instance = x
			}
		}
	}

	if existing, ok := r.loaded[alias]; ok {
		if !configsEqual(r.loadedConfig[alias], cfg) {
			return nil, fmt.Errorf("the `%s` alias has already been loaded with different configuration", alias)
		}
		return existing, nil
	}

	if instance == nil {
		ctor := r.resolveConstructor(className, plugin)
		if ctor == nil {
			p, cls := splitPluginName(className)
			if p == "" {
				p = plugin
			}
			return nil, &MissingHelperError{Class: cls + "Helper", Plugin: p}
		}
		instance = ctor(r.view, cfg)
	}

	if initer, ok := instance.(HelperInitializer); ok {
		initer.Initialize(cfg)
	}

	enabled := true
	if e, ok := cfg["enabled"].(bool); ok {
		enabled = e
	}
	if enabled {
		if sub, ok := instance.(event.Subscriber); ok {
			r.EventManager().Subscribe(sub)
		}
	}

	r.loaded[alias] = instance
	r.loadedConfig[alias] = maps.Clone(cfg)
	return instance, nil
}

func (r *HelperRegistry) resolveConstructor(className, plugin string) HelperConstructor {
	if c, ok := r.constructors[className]; ok {
		return c
	}
	if r.view != nil && r.view.templates != nil {
		if f, ok := r.view.templates.helperFactories()[className]; ok {
			return func(v *View, _ map[string]any) any { return f(v) }
		}
	}
	if c, ok := lookupHelperConstructor(className); ok {
		return c
	}
	// Built-in standard helpers (case-insensitive alias or exact CakePHP name).
	if c := builtinHelperConstructor(className); c != nil {
		return c
	}
	// If no explicit plugin in className and plugin given, try Plugin.className.
	if plugin != "" && !strings.Contains(className, ".") {
		qualified := plugin + "." + className
		if c, ok := r.constructors[qualified]; ok {
			return c
		}
		if c, ok := lookupHelperConstructor(qualified); ok {
			return c
		}
	}
	return nil
}

// Get returns a loaded helper by alias, or nil if not loaded.
func (r *HelperRegistry) Get(name string) any {
	return r.loaded[name]
}

// LazyGet returns a loaded helper or attempts to lazy-load it (falling back
// to the View's plugin if any), matching HelperRegistry::__get / __isset.
func (r *HelperRegistry) LazyGet(name string) (any, error) {
	if h, ok := r.loaded[name]; ok {
		return h, nil
	}
	h, err := r.Load(name)
	if err == nil {
		return h, nil
	}
	if errors.Is(err, ErrMissingHelper) && r.view != nil && r.view.plugin != "" {
		return r.Load(name, map[string]any{"className": r.view.plugin + "." + name})
	}
	return nil, err
}

// Has reports whether a helper with alias name is currently loaded.
func (r *HelperRegistry) Has(name string) bool {
	_, ok := r.loaded[name]
	return ok
}

// Set directly stores an object under name in the registry and attaches it
// to the event manager if it implements event.Subscriber.
func (r *HelperRegistry) Set(name string, helper any) *HelperRegistry {
	r.Unload(name)
	r.loaded[name] = helper
	r.loadedConfig[name] = map[string]any{}
	if sub, ok := helper.(event.Subscriber); ok {
		r.EventManager().Subscribe(sub)
	}
	return r
}

// Unload removes the helper alias name and detaches it from the event manager.
func (r *HelperRegistry) Unload(name string) *HelperRegistry {
	if h, ok := r.loaded[name]; ok {
		if sub, ok := h.(event.Subscriber); ok {
			r.EventManager().Unsubscribe(sub)
		}
		delete(r.loaded, name)
		delete(r.loadedConfig, name)
	}
	return r
}

// Reset unloads all helpers from the registry.
func (r *HelperRegistry) Reset() *HelperRegistry {
	for _, name := range r.Loaded() {
		r.Unload(name)
	}
	return r
}

// Loaded returns the names of all loaded helpers, sorted.
func (r *HelperRegistry) Loaded() []string {
	return slices.Sorted(maps.Keys(r.loaded))
}

func configsEqual(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok {
			return false
		}
		if fmt.Sprintf("%#v", va) != fmt.Sprintf("%#v", vb) {
			return false
		}
	}
	return true
}

// builtinHelperConstructor returns constructors for built-in CakePHP helpers.
func builtinHelperConstructor(name string) HelperConstructor {
	switch name {
	case "Form", "form":
		return func(v *View, _ map[string]any) any {
			if v == nil {
				return newFormHelper(nil, nil, defaultSet().form)
			}
			return v.Form()
		}
	case "Flash", "flash":
		return func(v *View, _ map[string]any) any {
			if v == nil {
				return &FlashHelper{}
			}
			return v.Flash()
		}
	case "Paginator", "paginator":
		return func(v *View, _ map[string]any) any {
			if v == nil {
				return newPaginatorHelper(nil)
			}
			return v.Paginator()
		}
	case "Url", "url":
		return func(v *View, cfg map[string]any) any {
			if len(cfg) == 0 && v != nil {
				return v.Url()
			}
			return NewUrlHelper(v, cfg)
		}
	case "Html", "html":
		return func(v *View, cfg map[string]any) any {
			if len(cfg) == 0 && v != nil {
				return v.Html()
			}
			return NewHtmlHelper(v, cfg)
		}
	case "Breadcrumbs", "breadcrumbs":
		return func(v *View, cfg map[string]any) any {
			if len(cfg) == 0 && v != nil {
				return v.Breadcrumbs()
			}
			return NewBreadcrumbsHelper(v, cfg)
		}
	case "Number", "number":
		return func(v *View, cfg map[string]any) any {
			if len(cfg) == 0 && v != nil {
				return v.Number()
			}
			return NewNumberHelper(v, cfg)
		}
	case "Text", "text":
		return func(v *View, cfg map[string]any) any {
			if len(cfg) == 0 && v != nil {
				return v.Text()
			}
			return NewTextHelper(v, cfg)
		}
	case "Time", "time":
		return func(v *View, cfg map[string]any) any {
			if len(cfg) == 0 && v != nil {
				return v.Time()
			}
			return NewTimeHelper(v, cfg)
		}
	}
	return nil
}
