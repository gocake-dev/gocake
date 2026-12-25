---
title: "Configuration"
linkTitle: "Configuration"
group: "Architecture"
weight: 10
description: "The core package: application settings read from JSON and INI files or Go code, held by dotted paths, dumped back and kept in a cache."
---

The package `github.com/gocake-dev/gocake/core` holds what every other
package builds on. This page covers its settings store, `core.Configure`.

## Settings by dotted path

A `*core.Configure` holds nested settings. `Write("App.pageSize", 20)`
creates the maps on the way; `Read("App.pageSize")` returns the value, or
`nil` when there is none. `ReadOr(key, def)` returns a default instead,
`Check(key)` reports whether a key holds anything but `nil` (so `0`,
`"0"` and `false` count as set), and `Delete(key)` removes a key with
everything under it. `All()` returns the whole tree.

`core.NewConfigure()` starts with `debug` set to `false`. `core.AppConfig()`
returns the one store the whole application shares; a `Configure` is safe
to use from every request's goroutine. Values it hands out are shared with
it, so treat them as read-only and change them with `Write`.

```go
// PageSize returns how many rows a listing shows: "App.pageSize", or 20
// when it is not set or not a positive whole number. JSON gives the
// setting as a number and INI as a string; core.ToInt takes both.
func PageSize(config *core.Configure) int {
	n, ok := core.ToInt(config.Read("App.pageSize"))
	if !ok || n < 1 || n > 1000 {
		return 20
	}
	return int(n)
}
```

Settings that the application cannot run without are read with
`ReadOrFail`, whose error wraps `core.ErrConfigKeyNotFound` and names the
key. `Consume` and `ConsumeOrFail` read a value and delete it, for
settings used once at start-up.

```go
// MailFrom returns the sender of the application's e-mail, a setting the
// application cannot run without.
func MailFrom(config *core.Configure) (string, error) {
	from, err := config.ReadOrFail("Email.default.from")
	if err != nil {
		return "", err
	}
	return fmt.Sprint(from), nil
}
```

## Loading files

Settings come from files through engines. `core.NewJSONConfig(dir)` reads
`<dir>/<key>.json`: objects become `map[string]any`, arrays `[]any`,
integers `int64` and other numbers `float64`. Register an engine under a
name with `SetEngine`, then `Load(ctx, key, engine, merge)` reads a key and
writes what it holds. With `merge`, nested maps are merged into the
settings already held; without it, each top-level key in the file replaces
the one held. Keys the file does not mention are kept either way.

```go
// Load reads config/app.json, then config/app_local.json over it when
// the deployment has one: nested settings of the second file are merged
// into those of the first.
func Load(ctx context.Context, dir string) (*core.Configure, error) {
	config := core.NewConfigure()
	config.SetEngine("files", core.NewJSONConfig(dir))
	if err := config.Load(ctx, "app", "files", true); err != nil {
		return nil, err
	}
	if err := config.Load(ctx, "app_local", "files", true); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return config, nil
}
```

A missing, unreadable or invalid file is an error wrapping
`core.ErrConfigFile`; a missing one also wraps `fs.ErrNotExist`, so an
optional file can be told from a broken one. A key containing `..` is
refused. An engine name
nobody registered is `core.ErrMissingEngine`, except `core.DefaultEngine`
("default"), which is configured on first use as a JSON engine for the
`config` directory of the working directory.

`Dump(ctx, key, engine, keys...)` writes the settings back through an
engine: all of them, or only the top-level keys named. The JSON engine
writes the file indented, keys sorted, readable by its owner only.

`Configured()`, `IsConfigured(name)` and `Drop(name)` list, test and remove
engines. Any type with `Read` and `Dump` methods (`core.ConfigEngine`) can
be registered.

## INI files and settings in Go code

`core.NewIniConfig(dir, section)` reads `<dir>/<key>.ini`. Each
`[section]` becomes a map, and a key with dots inside a section
(`default.from = ...`) becomes nested maps. The words `on`, `yes` and
`true` (and the value `1`) read as `true`; `off`, `no`, `false`, `none`,
`null` and an empty value as `false`; every other value is a string,
numbers included. Values may be quoted, `key[] = ...` builds a list, and
`${NAME}` is replaced by the environment variable `NAME`. With a section
name, `Read` returns only that section. Its `Dump` writes one section per
top-level key, nested keys joined by dots.

`core.NewGoConfig(dir, pkg)` holds settings written in Go: `Add(key, fn)`
registers a function returning them, and `Load` calls it. Its `Dump`
writes `<dir>/<key>.go`, a formatted Go file of package `pkg` declaring
such a function, so that settings can be dumped once and compiled into
the program. Defaults in code with a deployment's file laid over them:

```go
// LoadLayered starts from defaults compiled into the program and lays
// the INI file site.ini over them when the deployment has one. A file
// that is there but does not parse is an error, not a silent default.
func LoadLayered(ctx context.Context, dir string) (*core.Configure, error) {
	defaults := core.NewGoConfig(dir, "settings")
	defaults.Add("defaults", func() map[string]any {
		return map[string]any{
			"App":   map[string]any{"name": "Blog", "pageSize": int64(20)},
			"Email": map[string]any{"default": map[string]any{"from": "noreply@example.com"}},
		}
	})
	config := core.NewConfigure()
	config.SetEngine("defaults", defaults)
	config.SetEngine("ini", core.NewIniConfig(dir, ""))
	if err := config.Load(ctx, "defaults", "defaults", false); err != nil {
		return nil, err
	}
	if err := config.Load(ctx, "site", "ini", true); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return config, nil
}
```

## Values from the environment and loose types

Settings arrive with whatever type their source gives them: a number from
JSON is an `int64`, the same number from an INI file a string. The
converters take any value and report whether it has the type asked for:

- `core.ToInt(v)` accepts integers, whole floats (truncated), booleans and
  strings holding a decimal integer (spaces around it and leading zeros
  allowed). `"5.0"`, `"0x1F"`, `"1_000"` and `"5 €"` are refused.
- `core.ToFloat(v)` also accepts a fraction and an exponent (`"1.2e+2"`).
- `core.ToBool(v)` accepts only `true`, `false`, `1`, `0`, `1.0`, `0.0`,
  `"1"` and `"0"`; `"true"` and `"yes"` are refused rather than guessed.
- `core.ToString(v)` gives strings, integers, floats (shortest form, no
  exponent), booleans (`"1"`, `"0"`) and any `fmt.Stringer` as text.

`PageSize` above reads its setting with `core.ToInt`, so it works with a
JSON file and an INI file alike.

`core.Env(name)` reads an environment variable and reports whether it is
set, so that an empty value is told from a missing one; `core.EnvOr(name,
def)` gives a default instead. For a program run behind a CGI server it
also derives what the server may leave out: `HTTPS` is `"1"` when the
request came over TLS (from `HTTPS` or `SCRIPT_URI`) and `""` otherwise,
and `DOCUMENT_ROOT` and `PHP_SELF` are worked out from `SCRIPT_FILENAME`.

```go
// ApplyEnvironment lets the deployment's environment override settings:
// DEBUG ("1" or "0") switches debug mode, and an unset variable leaves the
// setting as the files gave it.
func ApplyEnvironment(config *core.Configure) error {
	raw, ok := core.Env("DEBUG")
	if !ok {
		return nil
	}
	debug, ok := core.ToBool(raw)
	if !ok {
		return fmt.Errorf("DEBUG must be 1 or 0, not %q", raw)
	}
	return config.Write("debug", debug)
}
```

The package also has the small string helpers the rest of gocake uses:
`core.H(s)` escapes text for HTML (quotes included, invalid UTF-8
replaced), `core.PluginSplit("Blog.Posts", false, "")` splits a plugin
name from the rest at the first dot, and `core.PathCombine` joins path
pieces without doubling or losing a separator.

## Keeping settings in a cache

`Store(ctx, name, cache, data)` keeps settings (all of them when `data` is
`nil`) in a cache, and `Restore(ctx, name, cache)` writes them back and
reports whether there were any, so that a process can start without
reading its files again. The cache is any `core.ConfigCache`, a type with
`Get` and `Set`; every engine of package
`github.com/gocake-dev/gocake/cache` is one, such as
`cache.NewArrayEngine(0)` or the engine `cache.Pool(name)` returns for a
cache configured with `cache.SetConfig(name, engine)`.

## Settings of one object

A type whose values each carry their own settings embeds a
`*core.InstanceConfig`. `core.NewInstanceConfig(defaults)` starts from a
copy of the type's defaults; `GetConfig`, `GetConfigOr` and
`GetConfigOrFail` read dotted paths, and the writes return an error:

- `SetConfig(key, value)` merges one value in (`nil` deletes the key);
- `MergeConfig(map)` merges a map whose keys may be dotted paths, keeping
  the nested defaults it does not name;
- `ConfigShallow(map)` replaces each top-level key it names whole;
- `ReplaceConfig(map)` sets each path without merging, and fails with
  `core.ErrConfigPath` when a path runs through a value that is not a map;
- `DeleteConfig(key)` removes a key.

`Freeze()` makes the settings read-only (`core.ErrConfigReadOnly`). A view
is such a type: the options set on its builder are its settings, and view
classes read them with `GetConfig`.

Named configurations, such as those of connections, are kept in a
`core.Registry[C]`. `Set(name, config)` refuses a name that is already
configured (`core.ErrConfigExists`) until it is `Drop`ped; `Get`,
`GetOrFail` and `Configured` read it.

```go
// Notifier sends alerts. Its settings start from the type's defaults,
// and each notifier may change them.
type Notifier struct {
	*core.InstanceConfig
}

// NewNotifier returns a Notifier whose defaults are merged with config:
// nested maps keep the defaults config does not name.
func NewNotifier(config map[string]any) (*Notifier, error) {
	n := &Notifier{InstanceConfig: core.NewInstanceConfig(map[string]any{
		"retries":  3,
		"channels": map[string]any{"mail": true, "sms": false},
	})}
	if err := n.MergeConfig(config); err != nil {
		return nil, err
	}
	return n, nil
}

// Notifiers holds the configured notifiers' settings by name.
var Notifiers core.Registry[map[string]any]

// NotifierNamed builds the notifier configured under name.
func NotifierNamed(name string) (*Notifier, error) {
	config, err := Notifiers.GetOrFail(name)
	if err != nil {
		return nil, err
	}
	return NewNotifier(config)
}
```

## Plugins

A plugin is a named part of an application with its own directory of
settings, templates and source. A `*core.PluginCollection` holds an
application's plugins in the order they were added; `core.AppPlugins()`
is the application's own, which finds plugin directories through
`core.AppConfig()`.

A plugin type embeds `*core.BasePlugin` and registers itself with
`core.RegisterPlugin(name, factory)` from an `init` function. A name
nobody registered is still a plugin when its directory exists: the
collection makes a `*core.BasePlugin` of it. Directories are found from
the setting `plugins.<Name>` when there is one, and otherwise by looking
for `<Name>` in each directory of `App.paths.plugins` (`Vendor/Name` for
a vendored plugin). From the directory come `ConfigPath()` (`config`),
`TemplatePath()` (`templates`) and `ClassPath()` (`src`), unless the
plugin's options set them.

`AddFromConfig` adds a list of `core.PluginLoad` entries: `OnlyDebug`
loads a plugin only when the setting `debug` is true, `OnlyCLI` only in a
console command, and `Optional` skips a plugin that is not installed
instead of failing with `core.ErrMissingPlugin`. Each plugin can switch
its hooks (`core.HookBootstrap`, `HookRoutes`, `HookMiddleware`,
`HookConsole`, `HookServices`, `HookEvents`, `HookJobs`, `HookRealtime`,
`HookMigrations`, `HookTemplates`, `HookPermissions`) on and
off; `With(hook)` yields the plugins that have that hook on.

```go
// AuditPlugin is a plugin with a type of its own. Registering it makes it
// what a plugin collection creates for the name "Audit".
type AuditPlugin struct {
	*core.BasePlugin
}

func init() {
	core.RegisterPlugin("Audit", func(opts core.PluginOptions) core.Plugin {
		return &AuditPlugin{BasePlugin: core.NewBasePlugin(opts)}
	})
}

// Plugins are the application's plugins, in the order their hooks run:
// Audit without its routes, and DebugKit, a directory of templates and
// settings under App.paths.plugins, only in debug mode and only when it
// is installed.
var Plugins = []core.PluginLoad{
	{Name: "Audit", Options: core.PluginOptions{Hooks: map[core.Hook]bool{core.HookRoutes: false}}},
	{Name: "DebugKit", OnlyDebug: true, Optional: true},
}

// LoadPlugins adds Plugins to the collection of a web server.
func LoadPlugins(plugins *core.PluginCollection) error {
	return plugins.AddFromConfig(Plugins, false)
}
```

### Plugin hooks

A plugin takes part in the application through methods of its type, each
run only while its hook is on. CakePHP's plugins keep their bootstrap and
routes in PHP files; a Go plugin has the methods instead, and a plugin
without a method has nothing to do for that hook.

| Hook | Method | Run by |
|---|---|---|
| bootstrap | `Bootstrap(ctx, *core.PluginCollection) error` (`core.BootstrapPlugin`) | `PluginCollection.Bootstrap` |
| routes | `Routes(*routing.RouteBuilder)` (`routing.RoutesPlugin`) | `routing.PluginRoutes` |
| middleware | `Middleware(*cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue` (`cakehttp.MiddlewarePlugin`) | `cakehttp.PluginMiddleware` |
| console | `Console(*console.CommandCollection) *console.CommandCollection` (`console.ConsolePlugin`), or `Commands() map[string]console.Command` (`console.CommandsPlugin`) | `console.PluginConsole` |
| migrations | `Migrations(*migrations.Source)` (`migrations.MigrationsPlugin`) | `migrations.PluginMigrations` (auto-wired by `command.AddDefaultCommands`; isolated `<plugin>_phinxlog` schema tables via `Migrations.MigrateAll` or CLI `cake migrations migrate --all` / `status --all`) |
| templates | `Templates() fs.FS` (`view.TemplatesPlugin`), optional `Cells(*view.Templates)` (`view.CellsPlugin`), `Slots(*view.Templates)` (`view.SlotsPlugin`) | `view.PluginTemplates` |
| permissions | `Permissions(*authorization.PermissionRegistry)` (`authorization.PermissionsPlugin`) | `authorization.PluginPermissions` |
| jobs | `Jobs(*jobs.Registry)` (`jobs.JobsPlugin`) | `jobs.PluginJobs` |
| realtime | `Realtime(*realtime.Hub)` (`realtime.RealtimePlugin`) | `realtime.PluginRealtime` |

Use `command.WirePlugins(ctx, app.Plugins(), command.PluginTargets{...})` to
fan out all enabled plugin hooks (bootstrap, services, events, routes,
templates/cells/slots, migrations, permissions, jobs, realtime, middleware, and
console) in a
single startup call, and `command.AddDefaultCommands` automatically wires
`migrations.PluginMigrations` and `console.PluginConsole` whenever `app`
implements `core.PluginApplication`.

An application that has a `Plugins() *core.PluginCollection` method is a
`core.PluginApplication`: the command runner bootstraps its plugins after
the application and adds their commands after its own, and
`cakehttp.NewServer` puts their middleware after the application's. The
application connects its plugins' routes itself, by calling
`routing.PluginRoutes` after its own routes. A plugin's commands are
added under their names, unless the application has taken a name, and
always under the long name `<plugin_name>.<command>`
(`audit.report` for the command `report` of `Audit`).

```go
// Bootstrap gives the plugin's setting its default, unless the
// application set it already.
func (p *AuditPlugin) Bootstrap(_ context.Context, _ *core.PluginCollection) error {
	if core.AppConfig().Check("Audit.header") {
		return nil
	}
	return core.AppConfig().Write("Audit.header", "X-Audited")
}

// Middleware adds a middleware that marks every response with the
// header the setting Audit.header names.
func (p *AuditPlugin) Middleware(queue *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return queue.Add(cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		resp, err := next.Handle(req)
		if err != nil {
			return nil, err
		}
		if name, ok := core.AppConfig().Read("Audit.header").(string); ok {
			resp.Header().Set(name, "yes")
		}
		return resp, nil
	}))
}
```

The events and services hooks are not run yet.

### Installed plugins

A plugin installed outside `App.paths.plugins`, in the module cache say,
is found through the installer's list: a JSON file
`{"plugins": {"<Name>": "<directory>"}}`, by default
`gocake-plugins.json` in the working directory (`core.DefaultInstallerFile`;
`PluginCollection.SetInstallerFile` names another). `FindPath` reads it
into the setting `plugins` the first time it is needed, unless that
setting is already there.

`core.PluginConfig` puts the two lists side by side: `InstalledPlugins`
returns a `core.InstalledPlugin` for each plugin of the installer's list
(sorted by name), saying whether the application loads it and with which
options and hooks, followed by the plugins the application loads that
nobody installed (`IsUnknown`). `AppConfig(goMod)` adds each plugin's
module path, read from the `go.mod` in its directory, and the version
the application's `go.mod` requires of it (`Indirect` when that
requirement is marked `// indirect`; Go modules have no development-only
requirements). `core.ModuleVersions` reads those requirements.

```go
// PluginReport describes each plugin in a line: whether the application
// loads it, and whether the installer's list has it.
func PluginReport(config *core.Configure, installerFile string) ([]string, error) {
	installed, err := core.PluginConfig{Config: config, InstallerFile: installerFile, Load: Plugins}.InstalledPlugins()
	if err != nil {
		return nil, err
	}
	lines := make([]string, 0, len(installed))
	for _, p := range installed {
		switch {
		case p.IsUnknown:
			lines = append(lines, p.Name+": loaded, not installed")
		case p.IsLoaded:
			lines = append(lines, p.Name+": loaded from "+p.Path)
		default:
			lines = append(lines, p.Name+": installed, not loaded")
		}
	}
	return lines, nil
}
```

A configuration key `"Plugin.key"` reads the file `key` of the plugin's
config directory, so `Load(ctx, "DebugKit.settings", "files", true)`
reads `DebugKit/config/settings.json` and loads the plugin on first use.
For `core.GoConfig`, a plugin registers its settings under the full key.

## Services

A `core.Container` holds the application's services by id. `Add` takes
a factory, `func(ctx context.Context, c *core.Container) (any, error)`,
called on every `Get`, or a ready value; `AddShared` builds the service
once. `GetNew` always builds a new one, `Service[T]` gets a service as
its type, and a tag (`Add(...).AddTag("t")`) makes `Get("t")` return
every tagged service.

A service provider groups services. Its `Services` runs the first time
one of the ids in `Provides` is asked for; a provider with a
`Bootstrap(ctx, c)` method has it run as soon as it is added.
`core.Autowire[T]` builds a struct, filling fields tagged `service:"id"`
from the container and `configure:"Path.key"` from the container's
settings; a missing setting for a field that cannot be nil is an error.

```go
// Mailer sends the shop's mail through an API.
type Mailer struct {
	APIKey string `configure:"Mail.apiKey"`
	Sender string `configure:"Mail.sender"`
}

// Newsletter needs a Mailer, which the container hands it.
type Newsletter struct {
	Mailer *Mailer `service:"mailer"`
}

// MailProvider defines the mail services. The container calls Services
// the first time one of the ids in Provides is asked for.
type MailProvider struct{}

// Provides names the services MailProvider defines.
func (MailProvider) Provides() []string { return []string{"mailer", "newsletter"} }

// Services defines one shared Mailer, its settings read from the
// configuration, and a Newsletter built with it.
func (MailProvider) Services(_ context.Context, c *core.Container) error {
	c.AddShared("mailer", func(ctx context.Context, c *core.Container) (any, error) {
		return core.Autowire[Mailer](ctx, c)
	})
	c.Add("newsletter", func(ctx context.Context, c *core.Container) (any, error) {
		return core.Autowire[Newsletter](ctx, c)
	})
	return nil
}
```

Ids the container does not know are asked of the containers added with
`Delegate`. A service that needs itself, directly or through others,
fails with `core.ErrCircularService`. `core.NewServiceConfig(config)`
gives a service read-only access to settings (`Get` with a default,
`Has`).

For compile-time-safe registration and plugin decoration without untyped
`any` casts, use `core.Provide[T]`, `core.ProvideShared[T]`, and
`core.Decorate[T]`: `Decorate[T]` resolves the existing definition via
`Extend` (triggering lazy `ServiceProvider` registration if needed), wraps
the previous concrete/factory in registration order so multiple plugins can
compose decorators on the same service ID, preserves `shared` caching, and
returns an error wrapping `core.ErrContainer` on type mismatch (or
`core.ErrServiceNotFound` when the ID is missing). When running under
`cakehttp.Server` or `cakehttp.BaseApplication`, the application container is
automatically attached to each request and context so middleware, controllers,
scaffold hooks, and view cells can resolve services via
`cakehttp.ContainerFromRequest(req)`, `cakehttp.ContainerFromContext(ctx)`, or
`c.Container()` on any `controller.BaseController`.

### Plugin services and event listeners

A plugin implementing `core.ServicesPlugin` registers bindings in the
application's container when `plugins.Services(ctx, c)` runs. A plugin
implementing `event.EventsPlugin` or `event.EventListenersPlugin` hooks
listeners into the application's event manager during start-up (HTTP
servers via `cakehttp.NewServer` also dispatch `Server.buildMiddleware`,
and `console.CommandRunner` runs the plugin service, bootstrap and event
hooks automatically):

```go
// StartPlugins runs plugin services, bootstrap, and event hooks together.
func StartPlugins(ctx context.Context, plugins *core.PluginCollection, c *core.Container, em *event.Manager) error {
	if err := plugins.Services(ctx, c); err != nil {
		return err
	}
	if err := plugins.Bootstrap(ctx); err != nil {
		return err
	}
	event.PluginEvents(plugins, em)
	return event.RegisterPluginEventListeners(ctx, plugins, em, c)
}
```

## Version

`Version()` returns the setting `Cake.version` when it is set, and
otherwise the version of gocake the program was built with
(`core.Version()`), or `unknown` when the build does not record it.
