// Package datasource is the layer between the ORM and the storage behind it:
// named connections and the registry that builds them (CakePHP's
// ConnectionManager).
package datasource

import (
	"errors"
	"fmt"
	"maps"
	"sync"

	"github.com/gocake-dev/gocake/core"
)

// Connection is what the connection manager hands out. Package database
// provides the SQL implementation.
type Connection interface {
	// ConfigName is the name the connection was configured under.
	ConfigName() string
	// Close releases the connection's resources.
	Close() error
}

// Factory builds a connection from its configuration. The configuration has
// the key "name" set to the configuration's name and no "className".
type Factory func(config map[string]any) (Connection, error)

// DatabaseConnection is the class name of package database's connection, the
// class a DSN creates unless it names another.
const DatabaseConnection = "Connection"

// The names of the drivers a DSN scheme selects.
var dsnClassMap = map[string]string{
	"mysql":     "Mysql",
	"postgres":  "Postgres",
	"sqlite":    "Sqlite",
	"sqlserver": "Sqlserver",
}

// ErrMissingConfig is returned when no connection is configured under a name.
var ErrMissingConfig = errors.New("datasource configuration not found")

// ErrMissingDatasource is returned when a configuration names a class that
// has not been registered.
var ErrMissingDatasource = errors.New("datasource class not found")

var (
	mu        sync.Mutex
	classes   = map[string]Factory{}
	configs   core.Registry[entry]
	instances = map[string]Connection{}
	aliasMap  = map[string]string{}
)

// entry is one configuration: a map for a factory, a ready connection, or a
// function that creates the connection on first use.
type entry struct {
	config   map[string]any
	instance Connection
	create   func(name string) (Connection, error)
}

// RegisterClass makes a connection class available to configurations under
// className. It is called at start-up, usually from an init function, and
// panics when the name is taken, which is a programming error.
func RegisterClass(className string, f Factory) {
	mu.Lock()
	defer mu.Unlock()
	if _, ok := classes[className]; ok {
		panic(fmt.Sprintf("datasource: class %q registered twice", className))
	}
	classes[className] = f
}

// ParseDSN parses a database DSN such as "mysql://user:pass@host/db" into a
// connection configuration: the URL path minus its first slash becomes
// "database", the scheme selects "driver", and "className" is the database
// connection unless the DSN asks for a driver of its own.
func ParseDSN(dsn string) (map[string]any, error) {
	config, err := core.ParseDSN(dsn, dsnClassMap)
	if err != nil {
		return nil, err
	}
	if path, ok := config["path"].(string); ok && core.Empty(config["database"]) && path != "" {
		config["database"] = path[1:]
	}
	if core.Empty(config["driver"]) {
		config["driver"] = config["className"]
		config["className"] = DatabaseConnection
	}
	delete(config, "path")
	return config, nil
}

// SetConfig configures a connection under name. A "url" key is parsed with
// ParseDSN and its values are added to the configuration, keys that are set
// explicitly winning. The connection is built on first Get by the factory
// registered under "className".
func SetConfig(name string, config map[string]any) error {
	cfg := maps.Clone(config)
	if cfg == nil {
		cfg = map[string]any{}
	}
	if url, ok := cfg["url"].(string); ok {
		parsed, err := ParseDSN(url)
		if err != nil {
			return fmt.Errorf("connection %q: %w", name, err)
		}
		delete(cfg, "url")
		for k, v := range parsed {
			if _, set := cfg[k]; !set {
				cfg[k] = v
			}
		}
	}
	cfg["name"] = name
	return set(name, entry{config: cfg})
}

// SetConnection configures a connection that already exists.
func SetConnection(name string, c Connection) error {
	return set(name, entry{instance: c})
}

// SetFactory configures a connection that create builds, on first Get, from
// the configuration's name.
func SetFactory(name string, create func(name string) (Connection, error)) error {
	return set(name, entry{create: create})
}

// set configures name; a name configured twice is an error wrapping
// core.ErrConfigExists.
func set(name string, e entry) error {
	return configs.Set(name, e)
}

// Config returns a copy of the configuration stored under name, or nil.
func Config(name string) map[string]any {
	e, _ := configs.Get(name)
	return maps.Clone(e.config)
}

// Configured lists the configured names in sorted order.
func Configured() []string {
	return configs.Configured()
}

// Drop removes a configuration and closes its connection if one was built.
// It reports whether the name was configured.
func Drop(name string) bool {
	mu.Lock()
	ok := configs.Drop(name)
	c := instances[name]
	delete(instances, name)
	mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
	return ok
}

// Alias makes Get(alias) return the connection configured as source. Tests
// use it to point "default" at a test connection.
func Alias(source, alias string) {
	mu.Lock()
	defer mu.Unlock()
	aliasMap[alias] = source
}

// DropAlias removes an alias.
func DropAlias(alias string) {
	mu.Lock()
	defer mu.Unlock()
	delete(aliasMap, alias)
}

// Aliases returns a copy of the alias map, alias to source.
func Aliases() map[string]string {
	mu.Lock()
	defer mu.Unlock()
	return maps.Clone(aliasMap)
}

// Get returns the connection configured under name, following aliases, and
// builds it on first use. Later calls return the same connection.
func Get(name string) (Connection, error) {
	mu.Lock()
	if source, ok := aliasMap[name]; ok {
		name = source
	}
	mu.Unlock()
	return GetWithoutAlias(name)
}

// GetWithoutAlias is Get without alias resolution. The connection is
// built without holding the manager's lock, so a factory may itself call
// Get for another connection; when two goroutines build the same
// connection at once, the first one stored is returned to both and the
// other is closed. A configuration dropped while its connection was
// being built is reported missing, and the built connection closed.
func GetWithoutAlias(name string) (Connection, error) {
	mu.Lock()
	c, ok := instances[name]
	mu.Unlock()
	if ok {
		return c, nil
	}
	e, ok := configs.Get(name)
	if !ok {
		return nil, missingConfig(name)
	}
	built, err := build(name, e)
	if err != nil {
		return nil, err
	}
	mu.Lock()
	c, ok = instances[name]
	_, configured := configs.Get(name)
	if !ok && configured {
		instances[name] = built
	}
	mu.Unlock()
	switch {
	case ok:
		closeSpare(built, c, e)
		return c, nil
	case !configured:
		closeSpare(built, nil, e)
		return nil, missingConfig(name)
	}
	return built, nil
}

// missingConfig is the error for a name with no configuration.
func missingConfig(name string) error {
	return fmt.Errorf("%w: the datasource configuration `%s` was not found", ErrMissingConfig, name)
}

// closeSpare closes a connection that was built but is not handed out,
// unless it is the one in use or one the configuration was given ready.
func closeSpare(built, inUse Connection, e entry) {
	if built != inUse && built != e.instance {
		_ = built.Close()
	}
}

// build creates the connection of a configuration; mu is not held, so
// that a factory may call Get.
func build(name string, e entry) (Connection, error) {
	switch {
	case e.instance != nil:
		return e.instance, nil
	case e.create != nil:
		c, err := e.create(name)
		if err != nil {
			return nil, fmt.Errorf("connection %q: %w", name, err)
		}
		return c, nil
	}
	className, _ := e.config["className"].(string)
	f, ok := classes[className]
	if !ok {
		return nil, fmt.Errorf("%w: datasource class `%s` could not be found", ErrMissingDatasource, className)
	}
	cfg := maps.Clone(e.config)
	delete(cfg, "className")
	c, err := f(cfg)
	if err != nil {
		return nil, fmt.Errorf("connection %q: %w", name, err)
	}
	return c, nil
}
