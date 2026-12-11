// Package cakelog routes CakePHP-style scoped log messages to slog handlers.
package cakelog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/gocake-dev/gocake/core"
)

// Engine consumes records concurrently. Every slog.Handler implements Engine.
type Engine interface {
	Enabled(context.Context, slog.Level) bool
	Handle(context.Context, slog.Record) error
}

// Config selects a destination and filters records before delivery.
// Factory receives the registered name. Types is the legacy fallback for Levels.
// Empty Scopes accepts every scope unless UnscopedOnly is set.
type Config struct {
	Engine       Engine
	Factory      func(string) (Engine, error)
	Levels       []slog.Level
	Types        []slog.Level
	Scopes       []string
	UnscopedOnly bool
}

func (c Config) clone() Config {
	c.Levels = slices.Clone(c.Levels)
	c.Types = slices.Clone(c.Types)
	c.Scopes = slices.Clone(c.Scopes)
	return c
}

func (c Config) accepts(level slog.Level, scopes []string) bool {
	levels := c.Levels
	if len(levels) == 0 {
		levels = c.Types
	}
	if len(levels) > 0 && !slices.Contains(levels, level) {
		return false
	}
	if c.UnscopedOnly {
		return len(scopes) == 0
	}
	return len(c.Scopes) == 0 || slices.ContainsFunc(scopes, func(s string) bool { return slices.Contains(c.Scopes, s) })
}

// ErrMissingEngine indicates a name without an engine or factory result.
var ErrMissingEngine = errors.New("missing log engine")

type destination struct {
	name     string
	config   Config
	mu       sync.Mutex
	engine   Engine
	disabled atomic.Bool
}

func nilEngine(e Engine) bool {
	if e == nil {
		return true
	}
	v := reflect.ValueOf(e)
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	}
	return false
}

func (d *destination) load() (Engine, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.engine != nil {
		return d.engine, nil
	}
	engine := d.config.Engine
	if d.config.Factory != nil {
		var err error
		engine, err = d.config.Factory(d.name)
		if err != nil {
			return nil, fmt.Errorf("log engine %q: %w", d.name, err)
		}
	}
	if nilEngine(engine) {
		return nil, fmt.Errorf("%w: %q", ErrMissingEngine, d.name)
	}
	d.engine = engine
	return engine, nil
}

// Log is an ordered, concurrent registry and dispatcher. Its zero value is ready for use.
type Log struct {
	mu           sync.RWMutex
	destinations []*destination
}

func (l *Log) find(name string) *destination {
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, d := range l.destinations {
		if d.name == name {
			return d
		}
	}
	return nil
}

// SetConfig registers a Config, Engine (including a slog.Handler), or named engine factory.
func (l *Log) SetConfig(name string, settings any) error {
	var cfg Config
	switch v := settings.(type) {
	case Config:
		cfg = v.clone()
	case Engine:
		cfg.Engine = v
	case func(string) (Engine, error):
		cfg.Factory = v
	default:
		return fmt.Errorf("log engine %q: unsupported configuration %T", name, settings)
	}
	if cfg.Engine != nil && cfg.Factory != nil {
		return fmt.Errorf("log engine %q specifies both engine and factory", name)
	}
	if cfg.UnscopedOnly && len(cfg.Scopes) > 0 {
		return fmt.Errorf("log engine %q specifies both scopes and unscoped-only routing", name)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, d := range l.destinations {
		if d.name == name {
			return fmt.Errorf("%w %q", core.ErrConfigExists, name)
		}
	}
	l.destinations = append(l.destinations, &destination{name: name, config: cfg})
	return nil
}

// SetConfigs registers configurations in name order, stopping at the first error.
func (l *Log) SetConfigs(configs map[string]Config) error {
	for _, name := range slices.Sorted(maps.Keys(configs)) {
		if err := l.SetConfig(name, configs[name]); err != nil {
			return err
		}
	}
	return nil
}

// GetConfig returns a snapshot of the named configuration and whether it exists.
func (l *Log) GetConfig(name string) (Config, bool) {
	d := l.find(name)
	if d == nil {
		return Config{}, false
	}
	return d.config.clone(), true
}

// Engine retrieves the configured engine, constructing it on first use.
func (l *Log) Engine(name string) (Engine, error) {
	d := l.find(name)
	if d == nil {
		return nil, fmt.Errorf("%w: %q", ErrMissingEngine, name)
	}
	return d.load()
}

// Configured returns the names in registration order.
func (l *Log) Configured() []string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	names := make([]string, len(l.destinations))
	for i, d := range l.destinations {
		names[i] = d.name
	}
	return names
}

// Drop removes the named configuration and reports whether it existed.
func (l *Log) Drop(name string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, d := range l.destinations {
		if d.name == name {
			l.destinations = slices.Delete(l.destinations, i, i+1)
			return true
		}
	}
	return false
}

// Reset removes all destinations. Callers own the lifetimes of their engines.
func (l *Log) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.destinations = nil
}

func (l *Log) setDisabled(name string, disabled bool) error {
	d := l.find(name)
	if d == nil {
		return fmt.Errorf("%w: %q", ErrMissingEngine, name)
	}
	d.disabled.Store(disabled)
	return nil
}

// Enable resumes delivery to a configured engine.
func (l *Log) Enable(name string) error { return l.setDisabled(name, false) }

// Disable suspends delivery while keeping the configuration and engine.
func (l *Log) Disable(name string) error { return l.setDisabled(name, true) }
