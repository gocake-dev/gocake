package migrations

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gocake-dev/gocake/database"
)

// ErrAdapterNotRegistered is returned by AdapterFactory when an adapter name
// has not been registered.
var ErrAdapterNotRegistered = errors.New("adapter has not been registered")

// ErrWrapperNotRegistered is returned by AdapterFactory when a wrapper name
// has not been registered.
var ErrWrapperNotRegistered = errors.New("wrapper has not been registered")

// AdapterConstructor creates an Adapter from options.
type AdapterConstructor func(options Options) (Adapter, error)

// WrapperConstructor wraps an Adapter.
type WrapperConstructor func(adapter Adapter) Wrapper

// Wrapper is an Adapter that delegates to another Adapter (the plugin's
// WrapperInterface).
type Wrapper interface {
	Adapter
	// WrappedAdapter returns the underlying adapter.
	WrappedAdapter() Adapter
	// SetAdapter replaces the underlying adapter.
	SetAdapter(adapter Adapter)
}

// TimedOutputAdapter wraps an Adapter and times its calls, printing to its
// ConsoleIo when verbose. It ports the plugin's TimedOutputAdapter.
type TimedOutputAdapter struct {
	Adapter
}

// NewTimedOutputAdapter wraps adapter with timing output.
func NewTimedOutputAdapter(adapter Adapter) *TimedOutputAdapter {
	return &TimedOutputAdapter{Adapter: adapter}
}

// WrappedAdapter implements Wrapper.
func (t *TimedOutputAdapter) WrappedAdapter() Adapter { return t.Adapter }

// SetAdapter implements Wrapper.
func (t *TimedOutputAdapter) SetAdapter(adapter Adapter) { t.Adapter = adapter }

func (t *TimedOutputAdapter) logDuration(label string, start time.Time) {
	if io := t.IO(); io != nil {
		io.Verbose(fmt.Sprintf("    -> %s (%.4fs)", label, time.Since(start).Seconds()))
	}
}

// CreateTable implements Adapter.
func (t *TimedOutputAdapter) CreateTable(ctx context.Context, table *TableDef, columns []*Column, indexes []*Index) error {
	start := time.Now()
	err := t.Adapter.CreateTable(ctx, table, columns, indexes)
	t.logDuration("createTable "+table.Name(), start)
	return err
}

// DropTable implements Adapter.
func (t *TimedOutputAdapter) DropTable(ctx context.Context, name string) error {
	start := time.Now()
	err := t.Adapter.DropTable(ctx, name)
	t.logDuration("dropTable "+name, start)
	return err
}

// TruncateTable implements Adapter.
func (t *TimedOutputAdapter) TruncateTable(ctx context.Context, name string) error {
	start := time.Now()
	err := t.Adapter.TruncateTable(ctx, name)
	t.logDuration("truncateTable "+name, start)
	return err
}

// AdapterFactory creates and registers migration adapters and wrappers. It
// ports the plugin's Db\Adapter\AdapterFactory.
type AdapterFactory struct {
	mu       sync.RWMutex
	adapters map[string]AdapterConstructor
	wrappers map[string]WrapperConstructor
}

var (
	defaultFactoryOnce sync.Once
	defaultFactory     *AdapterFactory
)

// AdapterFactoryInstance returns the singleton AdapterFactory.
func AdapterFactoryInstance() *AdapterFactory {
	defaultFactoryOnce.Do(func() {
		defaultFactory = NewAdapterFactory()
	})
	return defaultFactory
}

// NewAdapterFactory returns an AdapterFactory with the built-in sqlite,
// mysql and postgres adapters and the record and timed wrappers registered.
func NewAdapterFactory() *AdapterFactory {
	f := &AdapterFactory{
		adapters: map[string]AdapterConstructor{},
		wrappers: map[string]WrapperConstructor{},
	}
	f.adapters["sqlite"] = func(options Options) (Adapter, error) {
		conn, schemaTable, err := adapterConnAndTable(options)
		if err != nil {
			return nil, err
		}
		a, err := NewSqliteAdapter(conn, schemaTable)
		if err != nil {
			return nil, err
		}
		return a.SetOptions(options), nil
	}
	f.adapters["mysql"] = func(options Options) (Adapter, error) {
		conn, schemaTable, err := adapterConnAndTable(options)
		if err != nil {
			return nil, err
		}
		a, err := NewMysqlAdapter(conn, schemaTable)
		if err != nil {
			return nil, err
		}
		return a.SetOptions(options), nil
	}
	f.adapters["postgres"] = func(options Options) (Adapter, error) {
		conn, schemaTable, err := adapterConnAndTable(options)
		if err != nil {
			return nil, err
		}
		a, err := NewPostgresAdapter(conn, schemaTable)
		if err != nil {
			return nil, err
		}
		return a.SetOptions(options), nil
	}
	f.wrappers["record"] = func(adapter Adapter) Wrapper {
		return NewRecordingAdapter(adapter)
	}
	f.wrappers["timed"] = func(adapter Adapter) Wrapper {
		return NewTimedOutputAdapter(adapter)
	}
	return f
}

func adapterConnAndTable(options Options) (*database.Connection, string, error) {
	conn, ok := options["connection"].(*database.Connection)
	if !ok || conn == nil {
		return nil, "", fmt.Errorf("%w: adapter option `connection` must be a *database.Connection", ErrInvalidOption)
	}
	schemaTable, _ := options["migration_table"].(string)
	return conn, schemaTable, nil
}

// RegisterAdapter registers a constructor under name. A nil constructor or
// empty name returns an error wrapping ErrInvalidArgument.
func (f *AdapterFactory) RegisterAdapter(name string, ctor AdapterConstructor) error {
	if name == "" || ctor == nil {
		return fmt.Errorf("%w: adapter name and constructor are required", ErrInvalidArgument)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.adapters[name] = ctor
	return nil
}

// Adapter creates an adapter registered under name with options.
func (f *AdapterFactory) Adapter(name string, options Options) (Adapter, error) {
	f.mu.RLock()
	ctor, ok := f.adapters[name]
	f.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrAdapterNotRegistered, name)
	}
	return ctor(options)
}

// RegisterWrapper registers a wrapper constructor under name. A nil
// constructor or empty name returns an error wrapping ErrInvalidArgument.
func (f *AdapterFactory) RegisterWrapper(name string, ctor WrapperConstructor) error {
	if name == "" || ctor == nil {
		return fmt.Errorf("%w: wrapper name and constructor are required", ErrInvalidArgument)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.wrappers[name] = ctor
	return nil
}

// Wrapper wraps adapter with the wrapper registered under name.
func (f *AdapterFactory) Wrapper(name string, adapter Adapter) (Wrapper, error) {
	f.mu.RLock()
	ctor, ok := f.wrappers[name]
	f.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrWrapperNotRegistered, name)
	}
	return ctor(adapter), nil
}
