package cache

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
)

// EngineFactory constructs a cache Engine from a CakePHP-style config map.
type EngineFactory func(config map[string]any) (Engine, error)

var (
	factoriesMu sync.RWMutex
	factories   = map[string]EngineFactory{}
)

// RegisterEngine registers a custom cache engine factory under name (e.g.
// "MyCache" or "MyPlugin.CustomCache"). Built-in engines (Array, Null, File,
// Redis, Memcached) are pre-registered.
func RegisterEngine(name string, factory EngineFactory) {
	factoriesMu.Lock()
	defer factoriesMu.Unlock()
	factories[name] = factory
}

// UnregisterEngine removes a previously registered engine factory.
func UnregisterEngine(name string) {
	factoriesMu.Lock()
	defer factoriesMu.Unlock()
	delete(factories, name)
}

func lookupFactory(name string) (EngineFactory, bool) {
	factoriesMu.RLock()
	defer factoriesMu.RUnlock()
	if f, ok := factories[name]; ok {
		return f, true
	}
	lower := strings.ToLower(strings.TrimPrefix(name, `\`))
	if f, ok := factories[lower]; ok {
		return f, true
	}
	// Accept CakePHP short/FQCN aliases like "Cake\Cache\Engine\FileEngine" or "FileEngine".
	base := lower
	if idx := strings.LastIndex(base, `\`); idx >= 0 {
		base = base[idx+1:]
	}
	base = strings.TrimSuffix(base, "engine")
	if f, ok := factories[base]; ok {
		return f, true
	}
	return nil, false
}

// Registry manages loaded cache engine instances, porting CakePHP's
// Cake\Cache\CacheRegistry. It is safe for concurrent use.
type Registry struct {
	mu     sync.RWMutex
	loaded map[string]Engine
}

// NewRegistry returns an empty cache engine registry.
func NewRegistry() *Registry {
	return &Registry{loaded: map[string]Engine{}}
}

// Has reports whether an engine is loaded under name.
func (r *Registry) Has(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.loaded[name]
	return ok
}

// Get returns the loaded engine under name and whether it exists.
func (r *Registry) Get(name string) (Engine, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.loaded[name]
	return e, ok
}

// Set stores an already-constructed engine under name.
func (r *Registry) Set(name string, engine Engine) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.loaded == nil {
		r.loaded = map[string]Engine{}
	}
	r.loaded[name] = engine
}

// Unload removes a loaded engine from the registry.
func (r *Registry) Unload(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.loaded, name)
}

// Loaded returns the sorted names of currently loaded engines.
func (r *Registry) Loaded() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Sorted(maps.Keys(r.loaded))
}

// Reset removes all loaded engines from the registry.
func (r *Registry) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.loaded)
}

// Load creates (or initializes) and stores the engine described by config
// under name. It implements CakePHP's CacheRegistry::load / _create semantics.
func (r *Registry) Load(name string, config map[string]any) (Engine, error) {
	classVal, hasClass := config["className"]
	if !hasClass || classVal == nil {
		return nil, fmt.Errorf("%w: the `%s` cache configuration does not exist", ErrMissingConfig, name)
	}

	initCfg := maps.Clone(config)
	delete(initCfg, "className")
	delete(initCfg, "fallback")
	directInstance, _ := initCfg["_directInstance"].(bool)
	delete(initCfg, "_directInstance")

	var engine Engine
	switch v := classVal.(type) {
	case string:
		if v == "" {
			return nil, fmt.Errorf("%w: the `%s` cache configuration does not exist", ErrMissingConfig, name)
		}
		factory, ok := lookupFactory(v)
		if !ok {
			return nil, fmt.Errorf("%w: cache engine `%s` is not available", ErrUnknownEngine, v)
		}
		var err error
		engine, err = factory(initCfg)
		if err != nil {
			return nil, err
		}
	case EngineFactory:
		var err error
		engine, err = v(initCfg)
		if err != nil {
			return nil, err
		}
	case Engine:
		if isNilInterface(v) {
			return nil, fmt.Errorf("%w: cache engine `%s` is nil", ErrInvalidEngine, name)
		}
		engine = v
		if !directInstance {
			if in, ok := engine.(Initializer); ok {
				if err := in.Init(initCfg); err != nil {
					return nil, fmt.Errorf("%w: cache engine `%T` is not properly configured: %w", ErrInitFailed, engine, err)
				}
			}
		}
	case reflect.Type:
		engineType := reflect.TypeFor[Engine]()
		if v == nil || (!v.Implements(engineType) && !reflect.PointerTo(v).Implements(engineType)) {
			return nil, fmt.Errorf("%w: %v does not implement cache.Engine", ErrInvalidEngine, v)
		}
		inst := reflect.New(v).Interface()
		var ok bool
		engine, ok = inst.(Engine)
		if !ok {
			return nil, fmt.Errorf("%w: %v does not implement cache.Engine", ErrInvalidEngine, v)
		}
		if in, ok := engine.(Initializer); ok {
			if err := in.Init(initCfg); err != nil {
				return nil, fmt.Errorf("%w: cache engine `%T` is not properly configured: %w", ErrInitFailed, engine, err)
			}
		}
	default:
		return nil, fmt.Errorf("%w: %T does not implement cache.Engine", ErrInvalidEngine, classVal)
	}

	if isNilInterface(engine) {
		return nil, fmt.Errorf("%w: cache engine `%s` is not properly configured", ErrInitFailed, name)
	}

	r.Set(name, engine)
	return engine, nil
}

func isNilInterface(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	}
	return false
}
