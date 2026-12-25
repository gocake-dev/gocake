---
name: gocake
description: Official GoCake web and JSON API framework skill — anti-reinvention rules, topology-first workflow, idiomatic CRUD scaffolding, ORM, auth/OAuth2/tokens, jobs/cron, mailer, realtime SSE/WebSockets, and zero-lock-in deployment.
metadata:
  version: "0.6.0"
  framework: "github.com/gocake-dev/gocake"
---

# GoCake Coding Agent Skill

GoCake (`github.com/gocake-dev/gocake`) is a batteries-included, convention-over-configuration web and JSON REST API framework for Go (CakePHP 5 port).

## Core Philosophy (Anti-Reinvention Rules)

1. **NEVER hand-roll CRUD boilerplate** when `*scaffold.Scaffold[E]` (`scaffold.New` / `scaffold.NewAPI`) covers index/view/add/edit/delete, pagination, validation, associations, and JSON negotiation.
2. **NEVER hand-roll auth/session/CSRF plumbing** — use `authentication` presets (`NewPrefixRouterProvider`, `NewWebProvider`, `NewBearerProvider`, `NewPrimaryKeySessionAuthenticator`, `OAuth2Client`, `TokenStore`, `FlowService`), `authorization.DefaultUnauthorizedHandler`, and `cakehttp` security middleware.
3. **NEVER spawn untracked background goroutines** for durable/scheduled work or `net/smtp` — use `jobs.Queue`/`Worker`/`Scheduler` and `mailer` transports + `DeliverLater`.
4. **NEVER roll raw `http.Hijacker` or custom SSE loops** — use `realtime.Hub` (`ServeSSE`, `ServeWebSocket`, `MemoryBroker`/`PostgresBroker`/`DBPollBroker`) built on `cakehttp`'s streaming/upgrade handoff.
5. **NEVER probe routes or DB health ad-hoc** — mount `cakehttp.NewHealthMiddleware` (`/healthz`, `/readyz`), configure `TrustedProxies`, and gate releases with `cake deploy check --strict`.
6. **Keep business logic concise** and 3-DB portable (SQLite, PostgreSQL, MySQL/MariaDB) with `context.Context` propagation.

## Agent Workflow

1. **Discover first (2 commands, not 20 greps)**:
   - One resource: `go run ./cmd/cake inspect --resource Items --json` (or `-r Admin/Suppliers`, `-r Billing.Admin/Subscriptions`, or a unique alias of the controller name such as `-r item`) reports the entity fields and which actions may write them, the routes, the effective scaffold configuration (`writes`, `addFields`, `editFields`, hooks, `strictJSON`, `deleteNoContent`), associations and warnings (`writes_disabled`, `public_writes`, `missing_association_options`, `dynamic_fields`, `custom_action_override`). It reads no database; an unknown or ambiguous name lists the candidates on stderr.
   - Framework API, offline and matching the installed version: `go run ./cmd/cake capabilities show <scaffold|orm|auth|migrations|client|jobs|errors>` prints the imports, exact Go signatures, a compiled example and the defaults of one topic (under 800 tokens; `--json` for machines); `capabilities show` lists the topics and `capabilities show all` indexes every name. Read it before opening module-cache source.
   - Frontend contract: `go run ./cmd/cake inspect --openapi` (OpenAPI 3.1 JSON) and `go run ./cmd/cake inspect --ts-types` (TypeScript interfaces) of the routed scaffold APIs; add `--resource Items` for one resource.
   - Whole application: `go run ./cmd/cake inspect --json` (full plugins, hooks, routes, collisions, controllers, `*scaffold.Scaffold[E]` config, applied/pending migrations) or `go run ./cmd/cake inspect --summary` (<1,500 tokens).
   - `go run ./cmd/cake routes` and `go run ./cmd/cake routes check /path` to verify route matching and collisions.
2. **Scaffold greenfield apps & schema-driven artifacts**:
   - New app: `go run github.com/gocake-dev/gocake/cmd/gocake new [--api] <app>` (`--api` creates a template-free headless JSON API with `cakeerror.Config{RenderJSON: true}` and `scaffold.NewAPI`).
   - Standard artifacts: `go run ./cmd/cake bake <model|controller|template|migration|all|command|middleware|component|helper|behavior|form> [Name]` (or `go run github.com/gocake-dev/gocake/cmd/bake --dsn <url> ...`).
3. **Run isolated local dev**:
   - `go run ./cmd/cake dev`: hot-reloads `.go`/`.html`/`.tmpl`/`.css`/`.js`, auto-selects free port from `8765`, writes `tmp/dev-server.json`, and isolates `DATABASE_URL` (`tmp/dev-<slug>.sqlite`), `tmp/security-salt` (`utility.LoadOrCreateDevSalt`), and cookies (`GOCAKE_DEV_COOKIE_SUFFIX` + `cakehttp.DevCsrfConfig`).
4. **Load docs by topic slice (skip `llms-full.txt`)**:
   - Read `llms.txt` (<1,500 tokens), then load ONLY the relevant slice. Resolve every feed name below against one of:
     - **Online**: `https://gocake-dev.github.io/gocake/` (e.g. `https://gocake-dev.github.io/gocake/llms.txt`, `https://gocake-dev.github.io/gocake/llms-orm.txt`). Links inside the feeds that start with `/` are relative to that same base.
     - **Offline (application or module cache)**: the Go module ships `llms.txt` but no `llms-<topic>.txt` slice. Use the application's `AGENTS.md` and `go run ./cmd/cake capabilities show <topic>`; do not look for slices.
     - **Offline (framework checkout)**: `llms.txt` is committed at the repository root; generate the slices with `hugo -s docs && go run ./scripts/docscheck/main.go llms docs/public`, then read `docs/public/llms-*.txt`.
   - Topic slices:
     - `llms-scaffold.txt` — `gocake new`, `scaffold`, `bake`, routing, controllers, views, forms, validation
     - `llms-orm.txt` — `orm`, `database`, query builder, associations, behaviors, rules, migrations, pagination
     - `llms-auth.txt` — `authentication`, `OAuth2`, `TokenStore`, `FlowService`, `authorization`, CSRF, rate limiting
     - `llms-jobs.txt` — `jobs` queue, cron `Scheduler`, `RunEmbedded`, `mailer` HTTP transports & `DeliverLater`
     - `llms-realtime.txt` — `realtime.Hub`, Memory/Postgres/DBPoll brokers, SSE, hardened `coder/websocket`
     - `llms-deploy.txt` — `deploy check/init/run`, `/healthz` & `/readyz`, `TrustedProxies`, `cake inspect`, `cake dev`

## Canonical Primitives & Decision Table

| Need | Canonical GoCake Primitive | Doc Slice |
|---|---|---|
| HTML + JSON CRUD controller | `*scaffold.Scaffold[E]` (`scaffold.New`, `scaffold.NewAPI`, `ScopedFind`, `LoadAuthorized`) | `llms-scaffold.txt` |
| Typed form/JSON input & responses | `cakehttp.BindJSON[T]`, `BaseController.WantsJSON`/`RespondJSON`/`RespondJSONError`, `req.DataString`/`ParamInt` | `llms-scaffold.txt` |
| ORM table, query, dirty tracking | `*orm.Table[E]`, `Find().Contain().ForUpdate()`, `Save(..., orm.WriteZero(...))`, `Transactional`, `GetForUpdate` | `llms-orm.txt` |
| Schema migrations | `migrations.BaseMigration` + `Change(ctx)` + `migrations.NewSource()` | `llms-orm.txt` |
| Split Web + API / headless JWT auth | `authentication.NewJWTFlow[U]`, `NewPrefixRouterProvider`, `NewWebProvider`, `NewBearerProvider` | `llms-auth.txt` |
| OAuth2 + PKCE & account link | `NewOAuth2Client`, `NewOAuth2Authenticator`, `NewSQLAccountLinker`, `CreateUserIdentities` | `llms-auth.txt` |
| Hashed tokens & recovery flows | `NewTokenStore`, `CreateAuthTokens`, `RegisterTokenCleanupJob`, `NewFlowService` | `llms-auth.txt` |
| RBAC / resource policies | `authorization.BindScaffold`, `RequireAction`, `RolePermissionPolicy`, `Policy`, `DefaultUnauthorizedHandler` | `llms-auth.txt` |
| Outbound HTTP & SSRF egress guard | `client.New(...)`, `client.EgressPolicy` (`AllowedSchemes`, `ValidateURL`), `client.NewSafeHTTPClient` | `llms-scaffold.txt` |
| Modular vertical slice plugin | `*core.BasePlugin` + `Bootstrap`/`Services`/`Routes`/`Middleware`/`Console`/`Events`/`Jobs`/`Realtime` | `llms-deploy.txt` |
| Background jobs, cron & server runner | `jobs.NewRegistry`, `jobs.Register`, `NewQueue`, `NewWorker`, `NewScheduler`, `RunEmbedded`, `command.BackgroundRunner` | `llms-jobs.txt` |
| Email + async delivery | `mailer.NewResendTransport`/`SendGrid`/`Postmark`/`Memory`, `RegisterJob`, `DeliverLaterTx` | `llms-jobs.txt` |
| Live SSE & WebSockets | `realtime.NewHub`, `NewMemoryBroker`/`NewPostgresBroker`/`NewDBPollBroker`, `ServeSSE`, `ServeWebSocket` | `llms-realtime.txt` |
| Health, proxies & deploy | `cakehttp.NewHealthMiddleware`, `ParseTrustedProxies`, `deploy.Check`/`Init`/`Run` | `llms-deploy.txt` |

### 1. Declarative Multi-Tenant CRUD (`scaffold`)

**v0.6.0 scaffolds fail closed.** A new scaffold is read-only: add, edit and delete answer `403` until `s.Writes` names them, a field allowlist (`s.FormFields`, or `s.AddFields` / `s.EditFields`) says what a request may set, and `s.Authorize` (or the explicit, demo-only `s.AllowPublicWrites`) says who may write; `LoadAuthorized` enforces the same write policy and requires `Authorize` (or `AllowPublicWrites`) on custom member mutations. Associations are opt-in too: reads load only `s.ReadAssociations`, a writable foreign key or belongsToMany property needs `s.AssociationOptions` (no fallback to the whole target table), and member lookups never fall back to an unscoped query (`s.ScopeMember`, `s.ScopeQuery`). `s.StrictJSON` refuses unknown or unwritable JSON properties with `422`, and `s.DeleteNoContent` answers deletes with `204`. `authorization.BindScaffold(s, policy, "items", "owner_id")` wires the scopes, `Authorize` and owner stamping but does not enable writes. Check the result with `cake inspect --resource <Name>`.

```go
s := scaffold.NewAPI(tables.Tickets.Table) // or scaffold.New(...) for HTML + Accept/ext JSON
s.Writes = scaffold.AllowAllWrites            // read-only (403 on writes) until set; needs s.Authorize
s.AddFields = []string{"subject", "priority", "tags"} // explicit writable fields are required
s.ScopeQuery = func(_ context.Context, ctrl controller.Controller, q *orm.Query[Ticket]) (*orm.Query[Ticket], error) {
	return q.Where(map[string]any{"Tickets.organization_id": ctrl.(*TicketsController).OrgID}), nil
}
s.Authorize = func(ctx context.Context, ctrl controller.Controller, action string, t *Ticket) error {
	return ctrl.(*TicketsController).Authz.Authorize(ctx, t, action)
}
s.BeforeMarshal = func(_ context.Context, ctrl controller.Controller, action string, data map[string]any) error {
	if action == "add" { data["organization_id"] = ctrl.(*TicketsController).OrgID }
	return nil
}
s.AssociationOptions = func(ctx context.Context, ctrl controller.Controller, assoc string) ([]view.Option, error) {
	// Return the request's choices; submitted FK/_ids must be among them (422 otherwise).
	// (nil, nil) offers no choices; there is no fallback to the whole target table.
	return nil, nil
}
```

Override any action method on the outer controller (`func (c *TicketsController) Edit(...) error`) or add `templates/Tickets/scaffold.view.html` incrementally; everything else stays scaffolded. Use `scaffold.OptionsFromList(entries)` and `s.Filters` (`scaffold.FilterExact`, `scaffold.FilterSearch`).

### 2. Generic ORM, Dirty Tracking & Transactions (`orm`, `migrations`)

```go
err := conn.Transactional(ctx, func(txCtx context.Context) error {
	tier, err := tables.Tiers.Find().Where(map[string]any{"Tiers.id": id}).ForUpdate().First(txCtx)
	if err != nil { return err }
	tier.ReservedCount += qty // auto dirty-tracked against hydrated snapshot
	_, err = tables.Tiers.Save(txCtx, tier)
	return err
})
```

Entities embed `orm.Entity` (tag secret columns `json:"-"` so scaffolds and JSON responses never leak them). Migrations embed `migrations.BaseMigration` and implement reversible `Change(ctx context.Context) error`.

### 3. AuthN, AuthZ, Policies & Security (`authentication`, `authorization`, `cakehttp`)

```go
authProvider := authentication.NewPrefixRouterProvider(map[string]authentication.ServiceProvider{
	"/api/": authentication.NewBearerProvider(users, authentication.BearerAuthConfig{TokenField: "api_token"}),
	"/":     authentication.NewWebProvider(users, authentication.WebAuthConfig{LoginURL: "/login"}),
})
authzMw := authorization.NewAuthorizationMiddleware(svcProvider, authorization.MiddlewareConfig{
	UnauthorizedHandler: authorization.DefaultUnauthorizedHandler("/login"), // 401/403 JSON on /api/, 302 web redirect
})
```

- **ORM sessions**: Prefer `authentication.NewPrimaryKeySessionAuthenticator` with `authentication.NewOrmResolver(users)` so sessions store only the primary key and reload typed `*User` entities.
- **OAuth2 + PKCE (`S256`)**: Use `authentication.NewOAuth2Client` (`GoogleOAuth2Provider`, `GitHubOAuth2Provider`, `DiscordOAuth2Provider`, `GenericOIDCProvider`, `DiscoverOIDCProvider`) + `NewOAuth2Authenticator` + `NewSQLAccountLinker` + `&authentication.CreateUserIdentities{}`. Set `routing.SetFullBaseURL(...)`; `AutoLinkByVerifiedEmail` defaults to `false`.
- **Hashed tokens & account flows**: `authentication.EnsureTokenSchema` / `&authentication.CreateAuthTokens{}`, `authentication.NewTokenStore(conn)` (SHA-256 digests only), `authentication.RegisterTokenCleanupJob(reg, store)`, and `authentication.NewFlowService(authentication.FlowConfig{Users: authentication.NewORMFlowUserAdapter(...), ...})`.
- **Policies**: Implement `authorization.Policy` (`Can`), `BeforePolicy`, `ScopePolicy`, or `RequestPolicy`, resolved via `authorization.NewMapResolver()` or `authorization.NewOrmResolver(cfg)`.
- **Browser defenses**: Layer `cakehttp.NewSecurityHeadersMiddleware()`, `cakehttp.NewCrossOriginProtectionMiddleware(...)`, `cakehttp.NewCsrfProtectionMiddleware(cakehttp.DevCsrfConfig(cakehttp.CsrfConfig{HostPrefix: true}))`, and `cakehttp/ratelimit`.

### 4. Modular Vertical Slices (`core.Plugin`)

Embed `*core.BasePlugin` via `core.NewBasePlugin(core.PluginOptions{Name: "Billing", Hooks: ...})` and implement only the hook interfaces you need:
- `core.BootstrapPlugin` (`Bootstrap`), `core.ServicesPlugin` (`Services`), `routing.RoutesPlugin` (`Routes`), `cakehttp.MiddlewarePlugin` (`Middleware`), `console.ConsolePlugin` (`Console`), `event.EventsPlugin` (`Events`), `jobs.JobsPlugin` (`Jobs`), and `realtime.RealtimePlugin` (`Realtime`).

### 5. Pure-Go Background Jobs, Cron & Mailer (`jobs`, `mailer`)

```go
_ = jobs.EnsureSchema(ctx, conn) // or register jobs.MigrationSource()
reg := jobs.NewRegistry()
jobs.Register(reg, "email.welcome", func(ctx context.Context, p WelcomeEmail) error { return send(ctx, p) })
mailer.RegisterJob(reg, mailer.NewResendTransport(map[string]any{"apiKey": key}))
_, _ = mailer.DeliverLaterTx(ctx, jobs.NewQueue(conn), tx, msg) // commits atomically with tx; 4xx calls jobs.Discard
```

- **Cron with DB lease locks**: `sched := jobs.NewScheduler(conn, queue)` -> `sched.Schedule("digest", "0 9 * * *", "digest.send", payload, jobs.WithTimezone(ny))` (claims `gocake_cron_locks` atomically across instances).
- **Run modes**: CLI `jobs.AddCommands(c, conn, reg, sched)` / `command.AddJobsCommands(...)` (`cake jobs work|status|retry-dead`), single-binary `jobs.RunEmbedded(ctx, conn, reg, sched)`, or deterministic test drain `jobs.RunAllPending(ctx, conn, reg)`.
- **Mailer transports**: `NewResendTransport` (`resend://`), `NewSendGridTransport` (`sendgrid://`), `NewPostmarkTransport` (`postmark://`), and `NewMemoryTransport` (`memory://`, `AssertSent`, `AssertSentTo`, `AssertCount`).

### 6. Realtime SSE & Hardened WebSockets (`realtime`, `cakehttp`)

```go
hub := realtime.NewHub() // or realtime.WithBroker(postgresBroker / dbPollBroker)
_ = hub.ServeSSE(req, resp, "rooms:"+id, realtime.SSEOptions{Retry: 3 * time.Second, Replay: replayFn})
_ = hub.ServeWebSocket(req, resp, realtime.WebSocketOptions{AllowedOrigins: origins}, func(ctx context.Context, conn *realtime.Conn) error {
	return conn.ForwardTopic(ctx, "rooms:"+id) // subscribes, serializes writes, 64 KiB read limit, ping/pong keepalive
})
```

- **Brokers**: `realtime.NewMemoryBroker` (default), `realtime.NewPostgresBroker` (`LISTEN`/`NOTIFY`), `realtime.NewDBPollBroker` (`EnsureSchema` / `MigrationSource`, 3-DB portable).
- **CSWSH defense**: Keep `InsecureSkipOriginVerify: false` (default). `ServeWebSocket` enforces `AllowedOrigins`, `FullBaseURL`, or same-origin `Host` checks pre-upgrade.
- **HTTP streaming handoff**: `realtime` builds on `cakehttp.Response` `SetStreamHandler`, `SetUpgrade`, and `SetDisableWriteTimeout(true)` (`cakehttp.NewStreamResponse` for custom JSON/NDJSON streams) so auth/CSRF/rate-limit middleware run before hijacking.

### 7. Production Hardening & Zero-Lock-In Deploy (`cakehttp`, `deploy`)

```go
prefixes, _ := cakehttp.ParseTrustedProxies(os.Getenv("TRUSTED_PROXIES"))
queue.Add(cakehttp.NewHealthMiddleware(cakehttp.HealthConfig{Checks: map[string]cakehttp.HealthCheck{"db": pingDB}}))
cfg, _ := cakehttp.ServerConfigFromEnv(os.LookupEnv)
cfg.TrustProxy, cfg.TrustedProxies = true, prefixes
srv := cakehttp.NewServer(app, cfg, logger)
```

- `go run ./cmd/cake deploy check --strict` (`deploy.Check`): validates `DEBUG=false`, `SECURITY_SALT` (>=32 bytes, non-placeholder), `https://` `APP_FULL_BASE_URL`, DB ping, pending migrations, and production mailer transport.
- `go run ./cmd/cake deploy init --target <docker|fly|railway|render|systemd> [--worker]` (`deploy.Init`): writes plain editable `Dockerfile`, `fly.toml`, `railway.json`, `render.yaml`, or hardened `systemd` + `Caddyfile`.
- `go run ./cmd/cake deploy run --target <docker|fly|railway> [--dry-run] [--strict]` (`deploy.Run`).

## Two-Repo Discipline

- Keep `github.com/gocake-dev/gocake` core lean, domain-agnostic, and free of SaaS/business vertical bloat.
- Put reusable vertical/business plugins (billing, multi-tenant kits, CRM, admin UI) in separate downstream Go modules that import `github.com/gocake-dev/gocake` and expose a `core.Plugin` (plus `core.HookJobs` / `core.HookRealtime` hooks).

## Anti-Patterns (Never Write Manually)

| Never write this manually | Use this GoCake primitive instead |
|---|---|
| Custom `Index`/`View`/`Add`/`Edit`/`Delete` handlers + forms | `*scaffold.Scaffold[E]` (`scaffold.New` / `scaffold.NewAPI`) |
| `r.Context().Value(...)` + custom session/cookie auth | `authentication.NewPrefixRouterProvider` + `NewPrimaryKeySessionAuthenticator` |
| Hand-rolled `authorization` checks returning mixed HTML/JSON | `authorization.NewAuthorizationMiddleware` + `DefaultUnauthorizedHandler` |
| Custom SHA-256 reset/verify token tables & mail loops | `authentication.NewTokenStore` + `authentication.NewFlowService` |
| Untracked `go func() { ... }()` for background tasks | `jobs.Queue.Enqueue` / `EnqueueTx` + `jobs.NewWorker` / `RunEmbedded` |
| Custom `time.Ticker` cron loops across instances | `jobs.NewScheduler` (`gocake_cron_locks` distributed DB lease) |
| Direct `net/smtp` or custom HTTP email clients | `mailer` HTTP transports (`Resend`/`SendGrid`/`Postmark`) + `DeliverLaterTx` |
| Custom `http.Flusher` SSE loops or raw WebSocket upgrades | `realtime.Hub` (`ServeSSE` / `ServeWebSocket`) |
| Manual `X-Forwarded-For` parsing or ad-hoc `/health` | `cakehttp.ParseTrustedProxies` + `cakehttp.NewHealthMiddleware` |
| Hand-written Dockerfiles/units bypassing preflight | `cake deploy init` + `cake deploy check --strict` |

## Verification Gate (Run Before Finishing)

```bash
go test -race ./...
golangci-lint run ./...
go run ./cmd/cake routes
go run ./cmd/cake inspect --summary
go run ./cmd/cake inspect --resource <Name>   # per touched resource: writes, fields, warnings
go run ./cmd/cake deploy check --strict
```
