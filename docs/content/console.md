---
title: "Console & Built-in Commands"
linkTitle: "Console"
group: "The Basics"
weight: 30
description: "Building CLI commands with console.OptionParser, Arguments, ConsoleIo, built-in framework commands, and consoletest."
---

The packages `github.com/gocake-dev/gocake/console`,
`github.com/gocake-dev/gocake/command`, and
`github.com/gocake-dev/gocake/console/consoletest` port CakePHP 5's
`Cake\Console` and `Cake\Command` layers.

| CakePHP | gocake |
|---|---|
| `class GreetCommand extends Command` | `type GreetCommand struct { console.BaseCommand }` |
| `ConsoleOptionParser` | `console.OptionParser` |
| `Arguments` / `ConsoleIo` | `console.Arguments` / `console.ConsoleIo` |
| `CommandRunner` | `console.NewCommandRunner(app, "cake")` |
| `Cake\Command\*` | `github.com/gocake-dev/gocake/command` |
| `StubConsoleOutput` / `StubConsoleInput` | `github.com/gocake-dev/gocake/console/consoletest` |

## Writing and registering a command

Embed `console.BaseCommand`, declare arguments and options in
`BuildOptionParser`, implement `Execute`, and register both custom and built-in
commands (`command.NewServerCommand`, `command.NewRoutesCommand`,
`command.NewCacheClearCommand`, `command.NewI18nCommand`, `command.NewPlugin*Command`)
in `Console(*console.CommandCollection)`:

```go
// GreetCommand greets the named user from the command line.
type GreetCommand struct {
	console.BaseCommand
}

// BuildOptionParser registers the required name argument and --loud option.
func (c *GreetCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	p.SetDescription("Greet a user.")
	p.AddArgument(console.ArgumentConfig{Name: "name", Help: "Person to greet", Required: true})
	p.AddOption(console.OptionConfig{Name: "loud", Short: "l", Boolean: true, Help: "Uppercase greeting"})
	return p
}

// Execute writes the greeting to io.
func (c *GreetCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	name, _ := args.Argument("name")
	msg := "Hello, " + name
	if loud, _ := args.BooleanOption("loud"); loud {
		msg += "!"
	}
	io.Out(msg)
	return console.CodeSuccess, nil
}

// App registers GreetCommand alongside built-in framework commands.
type App struct{}

// Console attaches GreetCommand and the built-in plugin list command.
func (App) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("greet", &GreetCommand{}).
		Add("plugin loaded", command.NewPluginLoadedCommand(core.NewPluginCollection(nil)))
}
```

## Registering All Default Application Commands

Use `command.AddDefaultCommands` to register `version`, `inspect`,
`capabilities show`, `server`, `dev`, `routes`, `migrations migrate`/`status`/`rollback`/`create`, and every
`bake *` command in a single call:

```go
// RegisterDefaultCommands registers version, inspect, server, dev, routes,
// migrations, and all bake * commands alongside application commands in one call.
func RegisterDefaultCommands(c *console.CommandCollection, app cakehttp.Application, routes *routing.RouteCollection, src *migrations.Source) *console.CommandCollection {
	return command.AddDefaultCommands(c, app, routes, src).
		Add("greet", &GreetCommand{})
}
```

## Inspecting Topology (`cake inspect`)

`cake inspect` reports loaded plugins and enabled hooks (`core.PluginApplication`),
registered routes and collisions (`routing.RouteCollection`), controllers and
declarative `*scaffold.Scaffold[E]` metadata (discovered via
`controller.FactoryProvider`, `cakehttp.BaseApplication.Handler()`, or
`core.Container`), and migration status (applied vs. pending when the database
is reachable, or declared migration versions cleanly when offline):

- `cake inspect --json`: machine-readable JSON topology report.
- `cake inspect --summary`: compact summary bounded under 1,500 tokens.
- `cake inspect --openapi`: the OpenAPI 3.1 description (JSON) of the routed
  scaffold APIs: one operation per route and method, the entity, request and
  envelope schemas, `204` without content where `DeleteNoContent` is set and
  closed request schemas where `StrictJSON` is set. Disabled writes are left
  out; an action the controller overrides, and any other routed action, is
  marked `x-gocake-untyped: true`. Routes that name no concrete operation
  (wildcards, no HTTP method) are reported on stderr.
- `cake inspect --ts-types`: TypeScript interfaces for the same entities,
  requests and envelopes (`Item`, `ItemCreate`, `ItemUpdate`, `ItemResponse`,
  `ItemListResponse`, `Paging`, `ValidationErrors`).

Both exports are deterministic, read no database, write only to stdout
(redirect them to a file), and cannot be combined with each other or with
`--json`, `--summary` or `--connection`.

### One resource (`cake inspect --resource`)

`cake inspect --resource <name>` (short `-r`) reports a single controller
instead of the whole application:

```bash
cake inspect --resource Items --json
cake inspect -r Items
cake inspect --resource Admin/Suppliers --json
cake inspect --resource Billing.Admin/Subscriptions --json
cake inspect -r Items --openapi
```

The name is resolved in this order, and never guessed:

1. the exact registered name (`controller.Factory.Names()`);
2. the full or final controller name without regard to case (`items`);
3. a unique alias of a registered name: its singular or plural, with or
   without its plugin and prefix, in snake, kebab, camel or lower case
   (`item`, `admin/supplier`, `line-items`).

The name is resolved from the registered names alone. Only the selected
controller is constructed, once (`controller.Factory.InspectOne`); an
unknown or ambiguous name constructs none, exits with `console.CodeError`,
prints nothing on stdout and lists the sorted candidates on stderr.

With `--json` the command prints a `command.InspectResource`:
`schemaVersion`, `gocakeVersion`, `name`, `type`, `entity` (name, table,
alias, primary key and the serialized fields in declaration order, each with
the write actions that may set it), `routes` (one record per method, sorted
by URI; a route whose controller or action comes from the URL keeps its
placeholder and is marked `dynamic`), `customActions`, `scaffold` (the
effective `addFields`, `editFields`, `writes`, filters, installed hooks,
`allowPublicWrites`, `readAssociations`, `deleteNoContent`, `strictJSON`,
`hasScopeMember`), `associations` and `warnings`. `writes` are the actions
the scaffold really serves: an add or edit that `Writes` names is left out
when it has no `Authorize` or `AllowPublicWrites`, no field a request can
set, or a writable association without `AssociationOptions`. The fields of
an action that is not served are empty, and a field the entity's
`Accessible()` closes is never among them. A controller without a scaffold has
`"entity": null` and `"scaffold": null`; empty collections are `[]`.

| Warning | Meaning |
|---|---|
| `writes_disabled` | No write action is served: the scaffold is read-only. |
| `public_writes` | `AllowPublicWrites` serves writes without `Authorize`. Not reported when `Authorize` is set, which `AllowPublicWrites` does not bypass. |
| `missing_association_options` | The field allowlist of an add or edit names an association and the scaffold has no `AssociationOptions`: the action answers 403. |
| `dynamic_fields` | Custom fields or a `BeforeScaffold` hook may change the fields per request. |
| `custom_action_override` | The controller declares a scaffold action itself. |

Without `--json` the output is a compact text form of under 800 tokens.
`--resource` composes with `--openapi` and `--ts-types`, which then describe
that resource only. It reads routes and controllers alone: no datasource is
looked up, no connection is opened and no database file is created, so it
works while the database is down. It cannot be combined with `--summary` or
`--connection`.

## Framework Reference (`cake capabilities show`)

`cake capabilities show` prints the framework API that matches the installed
GoCake version, from data embedded in the binary: no source is scanned and
no network or database is used, and the command works without an
application.

```bash
cake capabilities show            # the seven topics, one line each
cake capabilities show scaffold   # one topic
cake capabilities show all        # every declared name, by topic
cake capabilities show auth --json
```

| Topic | Covers |
|---|---|
| `scaffold` | `scaffold.NewAPI`, `Writes`, `FormFields`, `StrictJSON`, `DeleteNoContent`, the hook signatures, `ScopedFind`, `LoadAuthorized`, `authorization.BindScaffold` |
| `orm` | `orm.Table[E]`, `Find`, `Where`, `Get`, `NewEntity`, `PatchEntity`, `Save`, `SaveOrFail`, `orm.WriteZero`, hydration snapshots |
| `auth` | `authentication.NewJWTFlow`, `Login`, `Refresh`, `Logout`, `IdentityEntity`, `RequireIdentity`, `RequireAuthController`, `EnsureTokenSchema`, `authorization.NewRolePermissionPolicy` |
| `migrations` | `migrations.NewSource`, `BaseMigration`, `Table`, `AddColumn`, `AddTimestamps`, `Create` |
| `client` | `github.com/gocake-dev/gocake/cakehttp/client`: `DefaultEgressPolicy`, `ValidateURL`, `NewSafeHTTPClient`, `WithTimeout`, `ErrEgressBlocked` |
| `jobs` | `EnsureSchema`, `NewRegistry`, `Register`, `NewQueue`, `Enqueue`, `EnqueueTx`, `RunAllPending`, `RunEmbedded` |
| `errors` | `RespondJSON`, `RespondJSONError`, `cakehttp.BindJSON`, `WithDisallowUnknownFields`, `validation.NewFailedError`, `NewFieldError` |

A topic lists its imports, the exact Go declarations, a usage example and
the defaults worth knowing, in under 800 tokens; `--json` prints the same as
`schemaVersion`, `gocakeVersion`, `topic`, `summary`, `imports`,
`signatures`, `example` and `notes`. An unknown topic exits with
`console.CodeError` and names the valid topics on stderr. The declarations
are checked against the framework source with `go/parser`, and the examples
are quoted from compiled samples, on every test run.

## Hot-Reload Development Server (`cake dev`)

`cake dev` watches `.go`, `.html`, `.tmpl`, `.css`, and `.js` files under the
application root (skipping `.git`, `.cache`, `tmp`, `node_modules`, `vendor`,
and `reference`), debounces edits, rebuilds, and restarts the server cleanly:

- **Auto-port fallback**: defaults to `localhost:8765` (`-H`/`--host`,
  `-p`/`--port`) and increments to the next free port when occupied (disable
  with `--auto-port=false` or `--no-auto-port`).
- **Runtime state file**: writes `tmp/dev-server.json` (`url`, `host`, `port`,
  `pid`, `worktree`) while listening and removes it on shutdown.
- **Parallel worktree isolation**: `command.WorktreeEnv(root, port)` sets
  worktree-scoped defaults when unset — `DATABASE_URL` (`tmp/dev-<slug>.sqlite`),
  a persistent salt in `tmp/security-salt`, and `GOCAKE_DEV_COOKIE_SUFFIX` for
  CSRF and session cookie isolation across parallel `localhost` servers:

```go
// DevCSRFMiddleware builds CSRF protection that automatically isolates its
// cookie name per worktree when running under `cake dev` (`GOCAKE_DEV_COOKIE_SUFFIX`).
func DevCSRFMiddleware() cakehttp.Middleware {
	return cakehttp.NewCsrfProtectionMiddleware(cakehttp.DevCsrfConfig(cakehttp.CsrfConfig{HTTPOnly: true}))
}
```
