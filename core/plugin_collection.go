package core

import (
	"errors"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// ErrPluginExists is returned by PluginCollection.Add for a name already
// in the collection.
var ErrPluginExists = errors.New("plugin already loaded")

// ErrPluginName is returned by PluginCollection.Create for an empty name.
var ErrPluginName = errors.New("plugin name cannot be empty")

// ErrPathType is returned by AppPath for a type of path a plugin does not
// have.
var ErrPathType = errors.New("invalid path type")

// PluginFactory makes a plugin from its options. Options always carry a
// name; Path is the plugin's directory when one was configured or found.
type PluginFactory func(opts PluginOptions) Plugin

var (
	factoriesMu sync.RWMutex
	factories   = map[string]PluginFactory{}
)

// RegisterPlugin makes the plugin type of name known to every
// PluginCollection, as CakePHP finds a plugin's class by its name. A
// plugin package calls it from an init function; registering a name twice
// panics.
func RegisterPlugin(name string, factory PluginFactory) {
	factoriesMu.Lock()
	defer factoriesMu.Unlock()
	if name == "" || factory == nil {
		panic("core: RegisterPlugin needs a name and a factory")
	}
	if _, ok := factories[name]; ok {
		panic(fmt.Sprintf("core: plugin `%s` registered twice", name))
	}
	factories[name] = factory
}

func pluginFactory(name string) (PluginFactory, bool) {
	factoriesMu.RLock()
	defer factoriesMu.RUnlock()
	f, ok := factories[name]
	return f, ok
}

// PluginCollection is the set of an application's plugins, in the order
// they were added, which is the order their hooks run in. It ports
// CakePHP's PluginCollection and the static Plugin class: Plugin::path(x)
// is Get(x) and then Path(). It is safe for concurrent use.
type pluginCall struct {
	done   chan struct{}
	plugin Plugin
	err    error
}

type PluginCollection struct {
	config        *Configure
	installerFile string

	mu       sync.RWMutex
	names    []string
	plugins  map[string]Plugin
	inflight map[string]*pluginCall
}

// NewPluginCollection returns an empty collection that finds plugin
// directories through config ("plugins.<Name>" and "App.paths.plugins").
func NewPluginCollection(config *Configure) *PluginCollection {
	return &PluginCollection{config: config, plugins: map[string]Plugin{}}
}

var appPlugins = NewPluginCollection(AppConfig())

// AppPlugins returns the application's plugin collection, CakePHP's
// Plugin::getCollection(). It finds directories through AppConfig, and
// the file config engines resolve "Plugin.key" keys through it.
func AppPlugins() *PluginCollection { return appPlugins }

// SetInstallerFile names the installer's plugin list FindPath reads (see
// LoadInstallerConfig); "" is DefaultInstallerFile. Call it before the
// collection is used.
func (c *PluginCollection) SetInstallerFile(file string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.installerFile = file
}

// Add adds plugin. A nil plugin or a plugin of the same name already in the
// collection returns an error.
func (c *PluginCollection) Add(plugin Plugin) error {
	if plugin == nil {
		return fmt.Errorf("%w: plugin cannot be nil", ErrPluginName)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	name := plugin.Name()
	if _, ok := c.plugins[name]; ok {
		return fmt.Errorf("%w: plugin named `%s` is already loaded", ErrPluginExists, name)
	}
	c.plugins[name] = plugin
	c.names = append(c.names, name)
	return nil
}

// Remove removes the plugin of name, if there is one.
func (c *PluginCollection) Remove(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.plugins[name]; !ok {
		return
	}
	delete(c.plugins, name)
	c.names = slices.DeleteFunc(c.names, func(n string) bool { return n == name })
}

// Clear removes every plugin.
func (c *PluginCollection) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.plugins = map[string]Plugin{}
	c.names = nil
}

// Has reports whether the plugin of name is in the collection, CakePHP's
// Plugin::isLoaded.
func (c *PluginCollection) Has(name string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.plugins[name]
	return ok
}

// Len returns the number of plugins.
func (c *PluginCollection) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.names)
}

// Loaded returns the names of the plugins, sorted.
func (c *PluginCollection) Loaded() []string {
	c.mu.RLock()
	names := slices.Clone(c.names)
	c.mu.RUnlock()
	slices.Sort(names)
	return names
}

// Get returns the plugin of name. A plugin not in the collection yet is
// made with Create and added, as CakePHP loads it on first use. Concurrent
// calls for the same name share a single Create invocation so a registered
// factory runs at most once.
func (c *PluginCollection) Get(name string) (Plugin, error) {
	c.mu.RLock()
	plugin, ok := c.plugins[name]
	c.mu.RUnlock()
	if ok {
		return plugin, nil
	}
	c.mu.Lock()
	if plugin, ok := c.plugins[name]; ok {
		c.mu.Unlock()
		return plugin, nil
	}
	if call, ok := c.inflight[name]; ok {
		c.mu.Unlock()
		<-call.done
		return call.plugin, call.err
	}
	if c.inflight == nil {
		c.inflight = map[string]*pluginCall{}
	}
	call := &pluginCall{done: make(chan struct{})}
	c.inflight[name] = call
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.inflight, name)
		c.mu.Unlock()
		close(call.done)
	}()

	plugin, err := c.Create(name, PluginOptions{})
	if err != nil {
		call.err = err
		return nil, err
	}
	c.mu.Lock()
	if existing, ok := c.plugins[name]; ok {
		c.mu.Unlock()
		call.plugin = existing
		return existing, nil
	}
	pName := plugin.Name()
	if existing, ok := c.plugins[pName]; ok {
		c.mu.Unlock()
		call.plugin = existing
		return existing, nil
	}
	c.plugins[pName] = plugin
	c.names = append(c.names, pName)
	c.mu.Unlock()
	call.plugin = plugin
	return plugin, nil
}

// Create makes the plugin of name with opts, without adding it. opts.Name
// defaults to name, and an empty opts.Path to the directory FindPath
// finds. A name registered with RegisterPlugin is made by its factory;
// any other name is a BasePlugin of the plugin's directory, which must
// exist (an error wrapping ErrMissingPlugin otherwise).
func (c *PluginCollection) Create(name string, opts PluginOptions) (Plugin, error) {
	if name == "" {
		return nil, ErrPluginName
	}
	if opts.Name == "" {
		opts.Name = name
	}
	factory, registered := pluginFactory(name)
	if opts.Path == "" {
		path, err := c.FindPath(name)
		switch {
		case err == nil:
			opts.Path = path
		case !registered:
			return nil, err
		}
	}
	for hook := range opts.Hooks {
		if !hook.Valid() {
			return nil, fmt.Errorf("plugin `%s`: `%s` is not a valid hook name. Must be one of `%v`", name, string(hook), validHooks)
		}
	}
	if registered {
		return factory(opts), nil
	}
	return NewBasePlugin(opts), nil
}

// FindPath returns the directory of the plugin of name: the setting
// "plugins.<name>" when there is one, else the first directory of the
// setting "App.paths.plugins" holding a directory of that name. Not
// finding one is an error wrapping ErrMissingPlugin. Without the setting
// "plugins", the installer's plugin list is read into it first
// (LoadInstallerConfig), so that installed plugins are found.
func (c *PluginCollection) FindPath(name string) (string, error) {
	c.mu.RLock()
	file := c.installerFile
	c.mu.RUnlock()
	if err := LoadInstallerConfig(c.config, file); err != nil {
		return "", err
	}
	if path, ok := ToString(c.config.Read("plugins." + name)); ok && path != "" {
		return path, nil
	}
	for _, dir := range c.configPaths("App.paths.plugins") {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path, nil
		}
	}
	return "", missingPlugin(name)
}

func missingPlugin(name string) error {
	return fmt.Errorf("%w: plugin `%s` could not be found", ErrMissingPlugin, name)
}

// configPaths reads a setting holding one path or a list of them, as
// PHP's (array) cast does.
func (c *PluginCollection) configPaths(key string) []string {
	switch v := c.config.Read(key).(type) {
	case nil:
		return nil
	case []string:
		return slices.Clone(v)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := ToString(item); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		if s, ok := ToString(v); ok {
			return []string{s}
		}
		return nil
	}
}

// PluginLoad is one plugin an application loads, an entry of CakePHP's
// config/plugins.php. Entries are a slice because their order is the
// order of the plugins' hooks.
type PluginLoad struct {
	Name    string
	Options PluginOptions
	// OnlyDebug loads the plugin only when the setting "debug" is true.
	OnlyDebug bool
	// OnlyCLI loads the plugin only in a console command.
	OnlyCLI bool
	// Optional skips the plugin when it cannot be found.
	Optional bool
}

// AddFromConfig creates and adds the plugins of entries, in order. cli
// says whether the program runs a console command. A plugin that cannot
// be found is an error unless its entry is optional; the plugins added
// before it stay.
func (c *PluginCollection) AddFromConfig(entries []PluginLoad, cli bool) error {
	debug, _ := ToBool(c.config.Read("debug"))
	for _, e := range entries {
		if (e.OnlyDebug && !debug) || (e.OnlyCLI && !cli) {
			continue
		}
		plugin, err := c.Create(e.Name, e.Options)
		if err != nil {
			if e.Optional && errors.Is(err, ErrMissingPlugin) {
				continue
			}
			return err
		}
		if err := c.Add(plugin); err != nil {
			return err
		}
	}
	return nil
}

// All yields the plugins in the order they were added. Like CakePHP's
// iterator it reads the collection as it goes: a plugin added during the
// loop (a plugin's bootstrap adding another) is yielded too. Each loop
// keeps its own position, so loops may be nested.
func (c *PluginCollection) All() iter.Seq[Plugin] {
	return func(yield func(Plugin) bool) {
		for i := 0; ; i++ {
			c.mu.RLock()
			if i >= len(c.names) {
				c.mu.RUnlock()
				return
			}
			p := c.plugins[c.names[i]]
			c.mu.RUnlock()
			if !yield(p) {
				return
			}
		}
	}
}

// With yields the plugins whose hook is enabled, in order. It panics for
// a hook that is not one of Hooks.
func (c *PluginCollection) With(hook Hook) iter.Seq[Plugin] {
	hook.mustValid()
	all := c.All()
	return func(yield func(Plugin) bool) {
		for p := range all {
			if p.IsEnabled(hook) && !yield(p) {
				return
			}
		}
	}
}

// AppPath returns the directories of a type of file, CakePHP's
// App::path. Without a plugin they are the setting "App.paths.<typ>".
// A plugin has "templates" (its TemplatePath) and "locales"
// (resources/locales under its Path); any other type is an error
// wrapping ErrPathType.
func (c *PluginCollection) AppPath(typ, plugin string) ([]string, error) {
	if plugin == "" {
		return c.configPaths("App.paths." + typ), nil
	}
	if typ != "templates" && typ != "locales" {
		return nil, fmt.Errorf("%w `%s`: only path types `templates` and `locales` are supported for plugins", ErrPathType, typ)
	}
	p, err := c.Get(plugin)
	if err != nil {
		return nil, err
	}
	if typ == "templates" {
		return []string{p.TemplatePath()}, nil
	}
	return []string{filepath.Join(p.Path(), "resources", "locales")}, nil
}

// AppClassPath returns the source directory of a type of class, CakePHP's
// App::classPath: typ under the plugin's ClassPath, or without a plugin
// under the application's source directory, the setting "App.dir"
// ("src" when unset).
func (c *PluginCollection) AppClassPath(typ, plugin string) ([]string, error) {
	if plugin == "" {
		dir, ok := ToString(c.config.Read("App.dir"))
		if !ok || dir == "" {
			dir = "src"
		}
		return []string{filepath.Join(dir, typ)}, nil
	}
	p, err := c.Get(plugin)
	if err != nil {
		return nil, err
	}
	return []string{filepath.Join(p.ClassPath(), typ)}, nil
}
