package controller

import (
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/event"
)

// ComponentFactory constructs a Component for a ComponentRegistry with the
// given configuration map.
type ComponentFactory func(registry *ComponentRegistry, config map[string]any) (Component, error)

// ComponentRegistry loads, stores, and binds events for controller components,
// CakePHP's ComponentRegistry (extending ObjectRegistry).
type ComponentRegistry struct {
	event.Dispatcher
	controller Controller
	loaded     map[string]Component
	order      []string
	factories  map[string]ComponentFactory
}

// NewComponentRegistry creates a registry bound to c (which may be nil until
// SetController is called) with the built-in components (Flash,
// FormProtection, CheckHttpCache) registered.
func NewComponentRegistry(c Controller) *ComponentRegistry {
	r := &ComponentRegistry{
		loaded:    map[string]Component{},
		factories: map[string]ComponentFactory{},
	}
	r.registerBuiltins()
	if c != nil {
		r.SetController(c)
	}
	return r
}

func (r *ComponentRegistry) registerBuiltins() {
	r.factories["Flash"] = newFlashComponentFromRegistry
	r.factories["FormProtection"] = func(reg *ComponentRegistry, cfg map[string]any) (Component, error) {
		return NewFormProtectionComponent(reg, cfg)
	}
	r.factories["CheckHttpCache"] = func(reg *ComponentRegistry, cfg map[string]any) (Component, error) {
		return NewCheckHttpCacheComponent(reg, cfg)
	}
}

// Register registers a component factory under name (e.g. "Apple" or
// "TestPlugin.Other") so Load can construct it.
func (r *ComponentRegistry) Register(name string, factory ComponentFactory) *ComponentRegistry {
	if r.factories == nil {
		r.factories = map[string]ComponentFactory{}
	}
	r.factories[name] = factory
	return r
}

// SetController binds the registry to c and adopts c's EventManager.
func (r *ComponentRegistry) SetController(c Controller) *ComponentRegistry {
	r.controller = c
	if c != nil {
		r.SetEventManager(c.baseController().EventManager())
	}
	return r
}

// Controller returns the controller associated with this registry, or nil if
// none has been set.
func (r *ComponentRegistry) Controller() Controller { return r.controller }

// Load loads and constructs the named component, caching it under its alias
// and subscribing it to the registry's EventManager unless config["enabled"]
// is false (ObjectRegistry::load and ComponentRegistry::_create).
//
// Plugin names ("TestPlugin.Other") store the component under "Other" and
// record config["className"] = "TestPlugin.Other". A custom alias can be
// given by passing config["className"] = "TargetComponent".
func (r *ComponentRegistry) Load(name string, config map[string]any) (Component, error) {
	cfg := maps.Clone(config)
	if cfg == nil {
		cfg = map[string]any{}
	}

	var objName, className string
	if cn, ok := cfg["className"].(string); ok && cn != "" {
		if name == cn {
			_, objName = pluginSplit(name)
		} else {
			objName = name
		}
		className = cn
	} else {
		var plugin string
		plugin, objName = pluginSplit(name)
		className = name
		if plugin != "" {
			cfg["className"] = name
		}
	}

	if existing, ok := r.loaded[objName]; ok {
		if len(cfg) > 0 {
			if err := checkDuplicateComponent(objName, existing, cfg); err != nil {
				return nil, err
			}
		}
		return existing, nil
	}

	factory, ok := r.factories[className]
	if !ok {
		plugin, base := pluginSplit(className)
		return nil, &MissingComponentError{
			Class:  base + "Component",
			Plugin: plugin,
		}
	}

	instance, err := factory(r, cfg)
	if err != nil {
		return nil, err
	}

	enabled := true
	if v, ok := cfg["enabled"].(bool); ok {
		enabled = v
	}
	if enabled {
		r.subscribeComponent(instance)
	}

	if r.loaded == nil {
		r.loaded = map[string]Component{}
	}
	r.loaded[objName] = instance
	r.order = append(r.order, objName)
	return instance, nil
}

func (r *ComponentRegistry) subscribeComponent(comp Component) {
	sub, ok := comp.(event.Subscriber)
	if !ok {
		return
	}
	if len(sub.ImplementedEvents()) == 0 {
		return
	}
	r.EventManager().Subscribe(sub)
}

func (r *ComponentRegistry) unsubscribeComponent(comp Component) {
	sub, ok := comp.(event.Subscriber)
	if !ok {
		return
	}
	r.EventManager().Unsubscribe(sub)
}

// Set stores comp directly under name, unloading any previous component with
// that alias first and subscribing comp to the EventManager.
func (r *ComponentRegistry) Set(name string, comp Component) *ComponentRegistry {
	if _, exists := r.loaded[name]; exists {
		_ = r.Unload(name)
	}
	r.subscribeComponent(comp)
	if r.loaded == nil {
		r.loaded = map[string]Component{}
	}
	r.loaded[name] = comp
	r.order = append(r.order, name)
	return r
}

// Unload removes the named component from the registry and detaches its event
// listeners, returning an error if no component with that alias is loaded.
func (r *ComponentRegistry) Unload(name string) error {
	comp, ok := r.loaded[name]
	if !ok {
		return fmt.Errorf("Object named `%s` is not loaded.", name) //nolint:staticcheck // CakePHP's ObjectRegistry::unload message
	}
	r.unsubscribeComponent(comp)
	delete(r.loaded, name)
	r.order = slices.DeleteFunc(r.order, func(s string) bool { return s == name })
	return nil
}

// Reset unloads every loaded component and detaches its event listeners.
func (r *ComponentRegistry) Reset() *ComponentRegistry {
	for _, name := range slices.Clone(r.order) {
		_ = r.Unload(name)
	}
	return r
}

// Has reports whether a component is loaded under alias name.
func (r *ComponentRegistry) Has(name string) bool {
	_, ok := r.loaded[name]
	return ok
}

// Get returns the loaded component under alias name, or an error when it is
// not loaded.
func (r *ComponentRegistry) Get(name string) (Component, error) {
	comp, ok := r.loaded[name]
	if !ok {
		return nil, fmt.Errorf("Unknown object `%s`.", name) //nolint:staticcheck // CakePHP's ObjectRegistry::get message
	}
	return comp, nil
}

// Loaded returns the aliases of all loaded components in load order.
func (r *ComponentRegistry) Loaded() []string {
	if len(r.order) == 0 {
		return []string{}
	}
	return slices.Clone(r.order)
}

// Count returns the number of loaded components (Countable).
func (r *ComponentRegistry) Count() int { return len(r.loaded) }

// All yields each loaded alias and component in load order (Traversable).
func (r *ComponentRegistry) All() iter.Seq2[string, Component] {
	return func(yield func(string, Component) bool) {
		for _, name := range r.order {
			if !yield(name, r.loaded[name]) {
				return
			}
		}
	}
}

// checkDuplicateComponent verifies that re-loading an already loaded alias
// does not supply conflicting configuration (ObjectRegistry::_checkDuplicate).
func checkDuplicateComponent(alias string, existing Component, config map[string]any) error {
	msg := fmt.Sprintf("The `%s` alias has already been loaded.", alias)
	bc := existing.baseComponent()
	if bc == nil || bc.InstanceConfig == nil {
		return fmt.Errorf("%s", msg)
	}
	cfg := maps.Clone(config)
	delete(cfg, "enabled")
	if len(cfg) == 0 {
		return nil
	}
	existingCfg := maps.Clone(bc.Config())
	delete(existingCfg, "enabled")

	for _, key := range slices.Sorted(maps.Keys(cfg)) {
		val := cfg[key]
		prev, exists := existingCfg[key]
		if !exists {
			return fmt.Errorf("%s The `%s` was not defined in the previous configuration data.", msg, key) //nolint:staticcheck // CakePHP's ObjectRegistry::_checkDuplicate message
		}
		if prev != nil && !configValuesEqual(prev, val) {
			return fmt.Errorf("%s The `%s` key has a value of `%s` but previously had a value of `%s`",
				msg, key, formatConfigValue(val), formatConfigValue(prev))
		}
	}
	return nil
}

func configValuesEqual(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	ra, rb := reflect.ValueOf(a), reflect.ValueOf(b)
	if ra.Kind() == reflect.Func || rb.Kind() == reflect.Func {
		return ra.Kind() == rb.Kind() && ra.Pointer() == rb.Pointer()
	}
	return reflect.DeepEqual(a, b)
}

func formatConfigValue(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(b)
}

func normalizeComponentMap(in map[string]map[string]any) map[string]map[string]any {
	out := make(map[string]map[string]any, len(in))
	for rawName, cfg := range in {
		cp := maps.Clone(cfg)
		if cp == nil {
			cp = map[string]any{}
		}
		plugin, alias := pluginSplit(rawName)
		if plugin != "" {
			cp["className"] = rawName
		}
		out[alias] = cp
	}
	return out
}

// pluginSplit splits "Plugin.Name" into ("Plugin", "Name"); if there is no
// dot, it returns ("", name).
func pluginSplit(name string) (plugin, base string) {
	if p, b, ok := strings.Cut(name, "."); ok {
		return p, b
	}
	return "", name
}
