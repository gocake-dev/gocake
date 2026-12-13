package mailer

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/core"
)

// TransportBuilder constructs a Transport from a configuration map.
type TransportBuilder func(config map[string]any) (Transport, error)

// TransportRegistry caches instantiated transports keyed by config name
// (CakePHP's Cake\Mailer\TransportRegistry).
type TransportRegistry struct {
	mu       sync.RWMutex
	loaded   map[string]Transport
	builders map[string]TransportBuilder
}

// NewTransportRegistry returns a registry pre-populated with the built-in
// Debug, Mail, Smtp, Resend, SendGrid, Postmark, and Memory transport builders.
func NewTransportRegistry() *TransportRegistry {
	r := &TransportRegistry{
		loaded:   map[string]Transport{},
		builders: map[string]TransportBuilder{},
	}
	r.registerBuiltins()
	return r
}

func (r *TransportRegistry) registerBuiltins() {
	r.builders["debug"] = func(cfg map[string]any) (Transport, error) {
		return NewDebugTransport(cfg), nil
	}
	r.builders["mail"] = func(cfg map[string]any) (Transport, error) {
		return NewMailTransport(cfg), nil
	}
	r.builders["smtp"] = func(cfg map[string]any) (Transport, error) {
		return NewSmtpTransport(cfg), nil
	}
	r.builders["resend"] = func(cfg map[string]any) (Transport, error) {
		return NewResendTransport(cfg), nil
	}
	r.builders["sendgrid"] = func(cfg map[string]any) (Transport, error) {
		return NewSendGridTransport(cfg), nil
	}
	r.builders["postmark"] = func(cfg map[string]any) (Transport, error) {
		return NewPostmarkTransport(cfg), nil
	}
	r.builders["memory"] = func(cfg map[string]any) (Transport, error) {
		return NewMemoryTransport(cfg), nil
	}
}

// RegisterClass registers a custom transport class name (case-insensitive).
func (r *TransportRegistry) RegisterClass(name string, builder TransportBuilder) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.builders == nil {
		r.builders = map[string]TransportBuilder{}
		r.registerBuiltins()
	}
	r.builders[normalizeTransportClass(name)] = builder
}

func normalizeTransportClass(name string) string {
	s := strings.TrimSpace(name)
	s = strings.TrimSuffix(s, "Transport")
	return strings.ToLower(s)
}

// Has reports whether a transport instance is loaded under name.
func (r *TransportRegistry) Has(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.loaded[name]
	return ok
}

// Get returns the loaded transport under name, or nil if not loaded.
func (r *TransportRegistry) Get(name string) Transport {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.loaded[name]
}

// Load instantiates (or stores an already-constructed) transport under name.
func (r *TransportRegistry) Load(name string, config any) (Transport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.loaded == nil {
		r.loaded = map[string]Transport{}
	}
	if r.builders == nil {
		r.builders = map[string]TransportBuilder{}
		r.registerBuiltins()
	}

	switch c := config.(type) {
	case Transport:
		r.loaded[name] = c
		return c, nil
	case map[string]any:
		classVal, ok := c["className"]
		if !ok || classVal == nil {
			return nil, fmt.Errorf("%w: Transport config `%s` is invalid, the required `className` option is missing", ErrInvalidArgument, name)
		}
		if inst, ok := classVal.(Transport); ok {
			r.loaded[name] = inst
			return inst, nil
		}
		className, ok := classVal.(string)
		if !ok || className == "" {
			return nil, fmt.Errorf("%w: Transport config `%s` is invalid, the required `className` option is missing", ErrInvalidArgument, name)
		}
		builder, ok := r.builders[normalizeTransportClass(className)]
		if !ok {
			return nil, fmt.Errorf("%w: mailer transport `%s` is not available", ErrTransportConfig, className)
		}
		cfgCopy := maps.Clone(c)
		delete(cfgCopy, "className")
		inst, err := builder(cfgCopy)
		if err != nil {
			return nil, err
		}
		r.loaded[name] = inst
		return inst, nil
	default:
		return nil, fmt.Errorf("%w: unsupported transport configuration type %T", ErrInvalidArgument, config)
	}
}

// Unload removes a single loaded transport from the registry.
func (r *TransportRegistry) Unload(name string) *TransportRegistry {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.loaded, name)
	return r
}

// Reset clears all loaded transports.
func (r *TransportRegistry) Reset() *TransportRegistry {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loaded = map[string]Transport{}
	return r
}

var transportDSNClassMap = map[string]string{
	"debug":    "Debug",
	"mail":     "Mail",
	"smtp":     "Smtp",
	"resend":   "Resend",
	"sendgrid": "SendGrid",
	"postmark": "Postmark",
	"memory":   "Memory",
}

// TransportFactoryStore manages named transport configurations and their
// lazy TransportRegistry (CakePHP's static TransportFactory as a value).
type TransportFactoryStore struct {
	mu       sync.RWMutex
	configs  core.Registry[map[string]any]
	registry *TransportRegistry
}

// NewTransportFactoryStore returns an empty TransportFactoryStore.
func NewTransportFactoryStore() *TransportFactoryStore {
	return &TransportFactoryStore{
		registry: NewTransportRegistry(),
	}
}

// DefaultTransportFactory is the process-wide transport factory used by
// package-level TransportFactory* helpers and Mailer.SetTransport(name).
var DefaultTransportFactory = NewTransportFactoryStore()

// Registry returns the TransportRegistry, creating it lazily if needed.
func (f *TransportFactoryStore) Registry() *TransportRegistry {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.registry == nil {
		f.registry = NewTransportRegistry()
	}
	return f.registry
}

// SetRegistry replaces the TransportRegistry.
func (f *TransportFactoryStore) SetRegistry(reg *TransportRegistry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.registry = reg
}

// SetConfig registers a transport configuration under name.
// config may be a map[string]any, a Transport instance, or a DSN string
// (e.g. "smtp://user:pass@localhost:25?tls=true").
func (f *TransportFactoryStore) SetConfig(name string, config any) error {
	var normalized map[string]any
	switch c := config.(type) {
	case Transport:
		normalized = map[string]any{"className": c}
	case string:
		parsed, err := core.ParseDSN(c, transportDSNClassMap)
		if err != nil {
			return err
		}
		normalized = parsed
	case map[string]any:
		cp := maps.Clone(c)
		if rawURL, ok := cp["url"].(string); ok && rawURL != "" {
			parsed, err := core.ParseDSN(rawURL, transportDSNClassMap)
			if err != nil {
				return err
			}
			delete(cp, "url")
			maps.Copy(parsed, cp)
			cp = parsed
		}
		normalized = cp
	default:
		return fmt.Errorf("%w: unsupported transport config %T", ErrInvalidArgument, config)
	}
	return f.configs.Set(name, normalized)
}

// SetConfigs registers multiple transport configurations in sorted key order.
func (f *TransportFactoryStore) SetConfigs(configs map[string]any) error {
	for _, name := range slices.Sorted(maps.Keys(configs)) {
		if err := f.SetConfig(name, configs[name]); err != nil {
			return err
		}
	}
	return nil
}

// GetConfig returns a copy of the configuration stored under name, and whether it exists.
func (f *TransportFactoryStore) GetConfig(name string) (map[string]any, bool) {
	cfg, ok := f.configs.Get(name)
	if !ok {
		return nil, false
	}
	return maps.Clone(cfg), true
}

// Drop removes a transport configuration and unloads any cached instance.
func (f *TransportFactoryStore) Drop(name string) bool {
	f.Registry().Unload(name)
	return f.configs.Drop(name)
}

// Configured returns the sorted list of configured transport names.
func (f *TransportFactoryStore) Configured() []string {
	return f.configs.Configured()
}

// Get returns the cached Transport for name, building and caching it on first use.
func (f *TransportFactoryStore) Get(name string) (Transport, error) {
	reg := f.Registry()
	if reg.Has(name) {
		return reg.Get(name), nil
	}
	cfg, ok := f.configs.Get(name)
	if !ok {
		return nil, fmt.Errorf("%w: The `%s` transport configuration does not exist", ErrInvalidArgument, name)
	}
	if _, hasClass := cfg["className"]; !hasClass || cfg["className"] == nil || cfg["className"] == "" {
		return nil, fmt.Errorf("%w: Transport config `%s` is invalid, the required `className` option is missing", ErrInvalidArgument, name)
	}
	return reg.Load(name, cfg)
}

// Reset drops all configured and loaded transports.
func (f *TransportFactoryStore) Reset() {
	for _, name := range f.Configured() {
		f.Drop(name)
	}
	f.Registry().Reset()
}

// Package-level TransportFactory facade operating on DefaultTransportFactory.

// SetTransportConfig configures a named transport on DefaultTransportFactory.
func SetTransportConfig(name string, config any) error {
	return DefaultTransportFactory.SetConfig(name, config)
}

// SetTransportConfigs configures multiple named transports on DefaultTransportFactory.
func SetTransportConfigs(configs map[string]any) error {
	return DefaultTransportFactory.SetConfigs(configs)
}

// GetTransportConfig returns the configuration for name on DefaultTransportFactory.
func GetTransportConfig(name string) (map[string]any, bool) {
	return DefaultTransportFactory.GetConfig(name)
}

// GetTransport retrieves or builds the named transport from DefaultTransportFactory.
func GetTransport(name string) (Transport, error) {
	return DefaultTransportFactory.Get(name)
}

// DropTransport removes a named transport from DefaultTransportFactory.
func DropTransport(name string) bool {
	return DefaultTransportFactory.Drop(name)
}

// ConfiguredTransports returns all configured transport names on DefaultTransportFactory.
func ConfiguredTransports() []string {
	return DefaultTransportFactory.Configured()
}

// RegisterTransportClass registers a custom transport builder on DefaultTransportFactory.
func RegisterTransportClass(name string, builder TransportBuilder) {
	DefaultTransportFactory.Registry().RegisterClass(name, builder)
}
