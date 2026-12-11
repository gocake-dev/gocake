package core

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
)

// ErrConfigExists is returned by Registry.Set for a name already
// configured: a configuration is dropped before it is set again.
var ErrConfigExists = errors.New("cannot reconfigure existing key")

// Registry holds named configurations of type C, one per name. It ports
// CakePHP's StaticConfigTrait, the static setConfig/getConfig/drop/
// configured of Cache, Log, Mailer and ConnectionManager, as a value: a
// package keeps a Registry where CakePHP keeps a static property. The
// zero value is an empty registry, safe for concurrent use.
//
// The trait's DSN handling is ParseDSN; a registry of map configurations
// that accepts a "url" key parses it before Set (see datasource.SetConfig).
type Registry[C any] struct {
	mu      sync.RWMutex
	configs map[string]C
}

// Set configures name. A name already configured is an error wrapping
// ErrConfigExists; the configuration stored before stays.
func (r *Registry[C]) Set(name string, config C) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.configs[name]; ok {
		return fmt.Errorf("%w `%s`", ErrConfigExists, name)
	}
	if r.configs == nil {
		r.configs = map[string]C{}
	}
	r.configs[name] = config
	return nil
}

// SetAll configures each name of configs, in sorted order, stopping at
// the first error: setConfig with an array of configurations.
func (r *Registry[C]) SetAll(configs map[string]C) error {
	for _, name := range slices.Sorted(maps.Keys(configs)) {
		if err := r.Set(name, configs[name]); err != nil {
			return err
		}
	}
	return nil
}

// Get returns the configuration of name and whether there is one.
func (r *Registry[C]) Get(name string) (C, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.configs[name]
	return c, ok
}

// GetOrFail returns the configuration of name, or an error wrapping
// ErrConfigKeyNotFound when there is none.
func (r *Registry[C]) GetOrFail(name string) (C, error) {
	c, ok := r.Get(name)
	if !ok {
		return c, expectedConfig(name)
	}
	return c, nil
}

// Drop removes the configuration of name and reports whether there was
// one. What was built from it is the caller's to release.
func (r *Registry[C]) Drop(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.configs[name]
	delete(r.configs, name)
	return ok
}

// Configured lists the configured names in sorted order (CakePHP keeps
// the order they were set in, which a Go map does not).
func (r *Registry[C]) Configured() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Sorted(maps.Keys(r.configs))
}
