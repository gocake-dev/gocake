package core

import (
	"fmt"
	"path/filepath"
	"slices"
	"sync"
)

// Hook names one of the parts of the application a plugin can take part
// in. Each hook of a plugin can be enabled or disabled.
type Hook string

// The hooks of a plugin, CakePHP's PluginInterface::VALID_HOOKS plus
// gocake's HookJobs, HookRealtime, HookMigrations, HookTemplates, and
// HookPermissions extensions.
const (
	HookBootstrap   Hook = "bootstrap"
	HookConsole     Hook = "console"
	HookMiddleware  Hook = "middleware"
	HookRoutes      Hook = "routes"
	HookServices    Hook = "services"
	HookEvents      Hook = "events"
	HookJobs        Hook = "jobs"
	HookRealtime    Hook = "realtime"
	HookMigrations  Hook = "migrations"
	HookTemplates   Hook = "templates"
	HookPermissions Hook = "permissions"
)

var validHooks = [...]Hook{
	HookBootstrap,
	HookConsole,
	HookMiddleware,
	HookRoutes,
	HookServices,
	HookEvents,
	HookJobs,
	HookRealtime,
	HookMigrations,
	HookTemplates,
	HookPermissions,
}

// Hooks returns a copy of every valid hook, in CakePHP's order.
func Hooks() []Hook { return slices.Clone(validHooks[:]) }

// Valid reports whether h is one of Hooks.
func (h Hook) Valid() bool {
	for _, v := range validHooks {
		if h == v {
			return true
		}
	}
	return false
}

// mustValid panics for a hook that is not one of Hooks: hooks are named
// in code, with the constants above.
func (h Hook) mustValid() {
	if !h.Valid() {
		panic(fmt.Sprintf("core: `%s` is not a valid hook name. Must be one of `%v`", string(h), validHooks))
	}
}

// Plugin is a plugin of an application: a name, the directories of its
// files, and which of its hooks are enabled. It ports the state part of
// CakePHP's PluginInterface; the hooks themselves (bootstrap, routes,
// middleware, console, services, events, jobs, realtime, migrations,
// templates, permissions) are interfaces of the packages that call them.
// A plugin type embeds *BasePlugin.
type Plugin interface {
	// Name is the plugin's name, "Vendor/Name" for a vendored plugin.
	Name() string
	// Path is the plugin's root directory; "" when it has no files.
	Path() string
	// ConfigPath is the directory of its configuration files.
	ConfigPath() string
	// ClassPath is the directory of its source, CakePHP's src/.
	ClassPath() string
	// TemplatePath is the directory of its templates.
	TemplatePath() string
	// Enable and Disable switch a hook on and off. They panic for a hook
	// that is not one of Hooks.
	Enable(hook Hook)
	Disable(hook Hook)
	// IsEnabled reports whether a hook is on. It panics for a hook that
	// is not one of Hooks.
	IsEnabled(hook Hook) bool
}

// PluginOptions are the settings of one plugin, the options array of
// CakePHP's BasePlugin constructor. Empty paths are derived from Path.
type PluginOptions struct {
	Name         string
	Path         string
	ClassPath    string
	ConfigPath   string
	TemplatePath string
	// Hooks switches hooks on or off; hooks not listed are enabled.
	Hooks map[Hook]bool
}

// BasePlugin is CakePHP's BasePlugin without the hooks: the name, the
// paths and the enabled hooks of a plugin. It is safe for concurrent use.
type BasePlugin struct {
	name         string
	path         string
	classPath    string
	configPath   string
	templatePath string

	mu       sync.RWMutex
	disabled map[Hook]bool
}

// NewBasePlugin returns a plugin with opts. It panics when opts has no
// name (CakePHP derives one from the class's namespace, which a Go type
// does not have) or names an invalid hook.
func NewBasePlugin(opts PluginOptions) *BasePlugin {
	if opts.Name == "" {
		panic("core: a plugin needs a name")
	}
	p := &BasePlugin{
		name:         opts.Name,
		path:         opts.Path,
		classPath:    opts.ClassPath,
		configPath:   opts.ConfigPath,
		templatePath: opts.TemplatePath,
		disabled:     map[Hook]bool{},
	}
	for hook, on := range opts.Hooks {
		hook.mustValid()
		p.disabled[hook] = !on
	}
	return p
}

// Name returns the plugin's name.
func (p *BasePlugin) Name() string { return p.name }

// Path returns the plugin's root directory.
func (p *BasePlugin) Path() string { return p.path }

// ConfigPath returns the configured config path, or "config" under Path.
func (p *BasePlugin) ConfigPath() string { return p.under(p.configPath, "config") }

// ClassPath returns the configured class path, or "src" under Path.
func (p *BasePlugin) ClassPath() string { return p.under(p.classPath, "src") }

// TemplatePath returns the configured template path, or "templates"
// under Path.
func (p *BasePlugin) TemplatePath() string { return p.under(p.templatePath, "templates") }

// under returns set, or dir under the plugin's path; "" for a plugin
// without a path.
func (p *BasePlugin) under(set, dir string) string {
	if set != "" {
		return set
	}
	if p.path == "" {
		return ""
	}
	return filepath.Join(p.path, dir)
}

// Enable switches hook on.
func (p *BasePlugin) Enable(hook Hook) { p.set(hook, true) }

// Disable switches hook off.
func (p *BasePlugin) Disable(hook Hook) { p.set(hook, false) }

func (p *BasePlugin) set(hook Hook, on bool) {
	hook.mustValid()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.disabled[hook] = !on
}

// IsEnabled reports whether hook is on.
func (p *BasePlugin) IsEnabled(hook Hook) bool {
	hook.mustValid()
	p.mu.RLock()
	defer p.mu.RUnlock()
	return !p.disabled[hook]
}
