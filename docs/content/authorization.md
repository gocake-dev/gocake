---
title: "Authorization"
linkTitle: "Authorization"
group: "Security"
weight: 20
description: "The authorization package: policies, MapResolver and OrmResolver, AuthorizationService, IdentityDecorator, middleware, unauthorized handlers, and AuthorizationComponent."
---

The package `github.com/gocake-dev/gocake/authorization` ports the
CakePHP 5 Authorization plugin. Policies implement typed Go interfaces
(`Policy`, `BeforePolicy`, `ScopePolicy`, `RequestPolicy`) and are
resolved per resource via `MapResolver`, `OrmResolver` or
`ResolverCollection`.

| CakePHP | gocake |
|---|---|
| `AuthorizationService` | `authorization.NewAuthorizationService(resolver)` |
| `MapResolver`, `OrmResolver`, `ResolverCollection` | `NewMapResolver`, `NewOrmResolver`, `NewResolverCollection` |
| `IdentityDecorator` | `authorization.Identity` / `NewIdentityDecorator` |
| `AuthorizationMiddleware` | `authorization.NewAuthorizationMiddleware(provider, cfg...)` |
| `RequestAuthorizationMiddleware` | `authorization.NewRequestAuthorizationMiddleware(cfg...)` |
| `AuthorizationComponent` | `authorization.NewComponent(ctrl, cfg...)` |
| `ExceptionHandler`, `RedirectHandler`, `CakeRedirectHandler` | `ExceptionHandler`, `RedirectHandler`, `CakeRedirectHandler` |

## Writing a policy and wiring middleware

A policy returns an `authorization.Result` carrying the decision and an
optional reason. `AuthorizationMiddleware` attaches the per-request
`AuthorizationService`, decorates the authenticated `identity` attribute
with `Can`/`CanResult`/`ApplyScope`, and verifies authorization was
checked unless skipped:

```go
// DocumentPolicy checks whether a user may edit a Document.
type DocumentPolicy struct{}

// Can allows a user to edit only their own documents.
func (DocumentPolicy) Can(_ context.Context, user authentication.Identity, action string, resource any, _ ...any) (authorization.Result, error) {
	doc, ok := resource.(*Document)
	if !ok {
		return authorization.NewResult(false, "unexpected resource"), nil
	}
	if action == "edit" && user != nil && user.Identifier() == doc.OwnerID {
		return authorization.NewResult(true), nil
	}
	return authorization.NewResult(false, "only the owner may edit"), nil
}

// NewAuthzMiddleware wires an AuthorizationMiddleware backed by a MapResolver.
func NewAuthzMiddleware() (*authorization.AuthorizationMiddleware, error) {
	resolver := authorization.NewMapResolver()
	if err := resolver.Map(reflect.TypeFor[*Document](), DocumentPolicy{}); err != nil {
		return nil, err
	}
	return authorization.NewAuthorizationMiddleware(authorization.ServiceProviderFunc(func(_ *cakehttp.ServerRequest) (*authorization.AuthorizationService, error) {
		return authorization.NewAuthorizationService(resolver), nil
	})), nil
}
```

## Combined Web & JSON Unauthorized Handler

`authorization.DefaultUnauthorizedHandler("/login")` handles both browser
and API requests cleanly: JSON or `/api/` requests receive `401` (unauthenticated)
or `403` (authenticated forbidden) JSON responses, unauthenticated web
requests redirect (`302`) to the login URL, and authenticated forbidden web
requests return a `403` error page:

```go
// NewDefaultUnauthorizedMiddleware wires AuthorizationMiddleware with
// DefaultUnauthorizedHandler (401/403 JSON on /api/ or JSON requests,
// 302 login redirect for unauthenticated web requests, 403 for forbidden web).
func NewDefaultUnauthorizedMiddleware(resolver authorization.Resolver) *authorization.AuthorizationMiddleware {
	return authorization.NewAuthorizationMiddleware(
		authorization.ServiceProviderFunc(func(_ *cakehttp.ServerRequest) (*authorization.AuthorizationService, error) {
			return authorization.NewAuthorizationService(resolver), nil
		}),
		authorization.MiddlewareConfig{
			UnauthorizedHandler: authorization.DefaultUnauthorizedHandler("/login"),
		},
	)
}
```

## Declarative RBAC permission catalogue and scaffold helpers

Complement resource policies with a declarative permission catalogue when
managing multi-role applications and plugins:

- **`PermissionDef` & `PermissionRegistry`**: Register dotted permission keys
  (`Key`, `Group`, `Label`, `Scopes`), or collect them from plugins
  implementing `authorization.PermissionsPlugin` via
  `authorization.PluginPermissions(plugins, reg)` (gated by `core.HookPermissions`).
- **`RolePermissionPolicy`**: Map roles to permission grants with `"all"` or
  `"own"` scopes (including `<group>.*` and `"*"` wildcards), and optionally
  attach `authorization.WithScopeResolver(...)` (evaluated via `ResolveScope` /
  `CheckContext`) to load runtime-editable custom roles from a database or cache
  while keeping static built-in roles as a fallback.
- **`RequirePermission` & `ScopePermission`**: Plug directly into
  `scaffold.Scaffold[E].Authorize` and `scaffold.Scaffold[E].ScopeQuery` to
  enforce role checks and `all` vs `own` record scoping by `ownerField` in two
  declarative lines.
- **`BindScaffold` & `RequireAction`**: Wire `ScopeQuery`, `ScopeMember`,
  `Authorize`, and server-owned `ownerField` stamping on `add` onto a
  `*scaffold.Scaffold[E]` in one call (`authorization.BindScaffold`). A
  `ScopeQuery` or `ScopeMember` already on the scaffold, such as a tenant
  filter, is kept and runs first. The index requires the `index` permission;
  a member request (view, edit, delete, `LoadAuthorized`) requires the
  permission of its own action, so a role without `index` can still reach the
  records its permissions cover. A record the caller has no sight of is the
  same 404 as a missing one; a record the caller may view but not change is a
  403. Scope `own` needs something to tell the caller's records by: an
  `ownerField`, a `WithCustomScope` function, or a scope already on the
  scaffold. With none of them every request of an `own` role is a 403, the
  index and `LoadAuthorized` included. `BindScaffold` authorizes and does not
  enable writes: set `Writes` and
  the field list on the scaffold, as below. Protect custom controller actions
  declaratively via `c.Middleware(authorization.RequireAction(policy, "perm"), controller.MiddlewareOnly("..."))`
  (reading the resolved scope via `authorization.RequestScope` / `RequestOwnerInt`):

```go
// DocumentsAPIController embeds *scaffold.Scaffold[Document] bound to RBAC
// via authorization.BindScaffold and guards custom actions with RequireAction.
type DocumentsAPIController struct {
	authentication.RequireAuthController
	*scaffold.Scaffold[Document]
}

// NewDocumentsAPIController binds RBAC scoping, entity authorization, and
// owner_id stamping onto a headless scaffold controller in one call. The
// binding authorizes; the scaffold still names the writes it serves and
// the fields a request may set.
func NewDocumentsAPIController(docs *orm.Table[Document], policy *authorization.RolePermissionPolicy) *DocumentsAPIController {
	s := scaffold.NewAPI(docs)
	s.Writes = scaffold.AllowAllWrites
	s.FormFields = []string{"title"}
	authorization.BindScaffold(s, policy, "documents", "owner_id")
	c := &DocumentsAPIController{Scaffold: s}
	c.Middleware(authorization.RequireAction(policy, "documents.view"), controller.MiddlewareOnly("Summary"))
	return c
}

// Summary reuses ScopedFind for a custom RBAC-scoped collection endpoint.
func (c *DocumentsAPIController) Summary(ctx context.Context) error {
	q, err := c.ScopedFind(ctx, c)
	if err != nil {
		return err
	}
	rows, err := q.All(ctx)
	if err != nil {
		return err
	}
	return c.RespondJSON(200, map[string]any{"count": len(rows), "owner": authorization.RequestOwnerInt(c.Request())})
}
```
