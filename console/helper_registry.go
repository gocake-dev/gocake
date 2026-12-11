package console

import (
	"fmt"
	"slices"
	"strings"
)

// ErrMissingHelper is wrapped by HelperRegistry.Load when no helper is
// registered under the requested name. It wraps ErrConsole and ports
// CakePHP's MissingHelperException.
var ErrMissingHelper = fmt.Errorf("%w: missing helper", ErrConsole)

// HelperFactory constructs a console helper bound to io with optional
// configuration settings.
type HelperFactory func(io *ConsoleIo, config map[string]any) any

// HelperRegistry lazily constructs and caches console helpers by name, porting
// CakePHP's HelperRegistry. Built-in helpers ("Table", "Banner", "Progress",
// "Tree") are registered by default.
type HelperRegistry struct {
	io        *ConsoleIo
	factories map[string]HelperFactory
	loaded    map[string]any
	order     []string
}

// NewHelperRegistry returns a HelperRegistry bound to io with the built-in
// helpers ("Table", "Banner", "Progress", "Tree") pre-registered.
func NewHelperRegistry(io *ConsoleIo) *HelperRegistry {
	r := &HelperRegistry{
		io:        io,
		factories: map[string]HelperFactory{},
		loaded:    map[string]any{},
	}
	r.registerBuiltins()
	return r
}

func (r *HelperRegistry) registerBuiltins() {
	r.factories["Table"] = func(io *ConsoleIo, config map[string]any) any {
		h := NewTableHelper(io)
		if v, ok := config["headers"].(bool); ok {
			h.Headers = v
		}
		if v, ok := config["rowSeparator"].(bool); ok {
			h.RowSeparator = v
		}
		if v, ok := config["headerStyle"].(string); ok {
			h.HeaderStyle = v
		} else if b, ok := config["headerStyle"].(bool); ok && !b {
			h.HeaderStyle = ""
		}
		return h
	}
	r.factories["Banner"] = func(io *ConsoleIo, config map[string]any) any {
		h := NewBannerHelper(io)
		if v, ok := config["padding"].(int); ok {
			h.WithPadding(v)
		}
		if v, ok := config["style"].(string); ok {
			h.WithStyle(v)
		}
		return h
	}
	r.factories["Progress"] = func(io *ConsoleIo, config map[string]any) any {
		h := NewProgressHelper(io)
		var opts ProgressOptions
		if v, ok := config["total"].(int); ok {
			opts.Total = v
		}
		if v, ok := config["width"].(int); ok {
			opts.Width = v
		}
		if opts.Total > 0 || opts.Width > 0 {
			h.Init(opts)
		}
		return h
	}
	r.factories["Tree"] = func(io *ConsoleIo, config map[string]any) any {
		h := NewTreeHelper(io)
		if v, ok := config["baseIndent"].(int); ok {
			h.BaseIndent = v
		}
		if v, ok := config["elementIndent"].(int); ok {
			h.ElementIndent = v
		}
		return h
	}
}

// SetIO sets the ConsoleIo passed to newly constructed helpers.
func (r *HelperRegistry) SetIO(io *ConsoleIo) {
	r.io = io
}

// Register adds a helper factory under name (e.g. "Simple" or
// "TestPlugin.Example") and returns r for chaining.
func (r *HelperRegistry) Register(name string, factory HelperFactory) *HelperRegistry {
	if r.factories == nil {
		r.factories = map[string]HelperFactory{}
	}
	r.factories[name] = factory
	return r
}

// Load returns the helper registered under name, constructing and caching it
// on first use. A "className" key in config overrides which registered helper
// factory is resolved (supporting aliases like `Load("SimpleAliased",
// map[string]any{"className": "Simple"})`), or may hold a HelperFactory or
// direct helper instance. Plugin prefixes ("Plugin.Name") alias to "Name".
func (r *HelperRegistry) Load(name string, config ...map[string]any) (any, error) {
	var cfg map[string]any
	if len(config) > 0 && config[0] != nil {
		cfg = config[0]
	}

	alias := name
	lookup := name
	if plugin, short, hasPlugin := strings.Cut(name, "."); hasPlugin && plugin != "" {
		alias = short
	}

	var classOpt any
	if cfg != nil {
		if cn, ok := cfg["className"]; ok {
			classOpt = cn
		}
	}

	if existing, ok := r.loaded[alias]; ok {
		return existing, nil
	}

	var instance any
	switch v := classOpt.(type) {
	case nil:
		factory, ok := r.factories[lookup]
		if !ok {
			return nil, fmt.Errorf("%w: console helper class `%s` could not be found", ErrMissingHelper, lookup)
		}
		instance = factory(r.io, cfg)
	case string:
		factory, ok := r.factories[v]
		if !ok {
			return nil, fmt.Errorf("%w: console helper class `%s` could not be found", ErrMissingHelper, v)
		}
		instance = factory(r.io, cfg)
	case HelperFactory:
		instance = v(r.io, cfg)
	default:
		instance = v
	}

	if r.loaded == nil {
		r.loaded = map[string]any{}
	}
	r.loaded[alias] = instance
	r.order = append(r.order, alias)
	return instance, nil
}

// Get returns the loaded helper under name and whether it is loaded.
func (r *HelperRegistry) Get(name string) (any, bool) {
	h, ok := r.loaded[name]
	return h, ok
}

// Has reports whether a helper is loaded under name.
func (r *HelperRegistry) Has(name string) bool {
	_, ok := r.loaded[name]
	return ok
}

// Loaded returns the names of all loaded helpers in the order they were loaded.
func (r *HelperRegistry) Loaded() []string {
	return slices.Clone(r.order)
}

// Unload removes a loaded helper from the registry.
func (r *HelperRegistry) Unload(name string) {
	if _, ok := r.loaded[name]; ok {
		delete(r.loaded, name)
		r.order = slices.DeleteFunc(r.order, func(s string) bool { return s == name })
	}
}

// Reset removes all loaded helper instances (registered factories remain).
func (r *HelperRegistry) Reset() {
	clear(r.loaded)
	r.order = nil
}
