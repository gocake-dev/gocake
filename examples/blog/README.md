# GoCake Blog — Full CMS Tutorial Application

A complete multi-user blog/CMS application porting the official CakePHP 5 CMS tutorial to Go. It demonstrates **authentication**, **per-account login rate limiting**, **`BelongsToMany` tags**, **slug generation**, **pagination**, **`.json` content negotiation**, and **production security headers (strict CSP + CSRF)**.

## What You'll Learn Here

- **Authentication (`authentication`)** — user registration with bcrypt password hashing, session + form login, `?redirect=` return URLs, `IdentityHelper` in templates (`{{(identity)...}}`), and POST-only logout
- **Brute-Force Login Rate Limiting (`cakehttp.RateLimitMiddleware`)** — per-account login throttling keyed by resolved user ID / normalized email, reset automatically on successful login
- **ORM Associations, Finders & Lifecycle Events** — `Articles` belong to `Users` and `BelongsToMany` `Tags` (parsed from comma-separated tag strings in `Model.beforeSave`), auto-generated unique URL slugs, and custom `FindTagged(tags)` finder
- **Dual HTML + JSON Responses** — `view.JSONView` serves `/articles.json` and `/articles/view/<slug>.json` from the exact same controller actions
- **Defense-in-Depth Middleware Stack** — `SecurityHeadersMiddleware` (same-origin CSP, `nosniff`, `X-Frame-Options`, `Referrer-Policy`), error pages, static assets, routing, body parsing, CSRF protection, rate limiting, and authentication

---

## Run It in 3 Commands

From the repository root:

```bash
cd examples/blog
go run ./cmd/cake migrations migrate
go run ./cmd/cake server
```

Open **http://localhost:8765** in your browser. By default it creates `tmp/blog.sqlite` automatically.

### Walkthrough in the Browser

1. Browse public articles at **http://localhost:8765/** (and try **http://localhost:8765/articles.json** for JSON output).
2. Click **Register** (`/users/add`) to create an account, then sign in at `/users/login`.
3. Create an article at `/articles/add` with comma-separated tags (e.g. `go, web, cakephp`) — GoCake generates the URL slug automatically and links the tags.
4. Click any tag to filter via `/articles/tagged/<tag>` (or combine tags: `/articles/tagged/go/web`).
5. Edit or delete your articles, and log out via the CSRF-protected POST logout button.

---

## Project Layout

| Path | Purpose |
|---|---|
| [`cmd/cake/main.go`](cmd/cake/main.go) | CLI entrypoint (`server`, `routes`, `migrations migrate/status/rollback`, `version`) |
| [`app/application.go`](app/application.go) | Routes, controllers, `IdentityHelper`, authentication provider, login rate limiter, and full middleware pipeline |
| [`config/routes.go`](config/routes.go) | Home route (`/`), `/articles/tagged/*`, `.json` extension support, and dashed fallbacks |
| [`config/migrations/`](config/migrations) | Creates `users`, `articles`, `tags`, and `articles_tags` tables |
| [`model/`](model) | `User`, `Article`, `Tag` entities and tables (validation, `IsUnique` rules, `TimestampBehavior`, `beforeSave` slug & tag parsing, `FindTagged`) |
| [`controller/articles_controller.go`](controller/articles_controller.go) | Public `Index`, `View`, `Tags` + authenticated `Add`, `Edit`, `Delete` with `JSONView` serialization |
| [`controller/users_controller.go`](controller/users_controller.go) | User registration (`Add`), `Login` (with rate-limit reset), and POST-only `Logout` |
| [`templates/`](templates) | Bootstrap 5 layouts (`default.html`, `error.html`), flash elements, and `Articles/` & `Users/` views |

---

## Key Patterns Explained

### 1. Public Read, Authenticated Write ([`controller/articles_controller.go`](controller/articles_controller.go))

`BeforeFilter` enables `view.JSONView` and opens only `index`, `view`, and `tags` to anonymous visitors. Any unauthenticated request to `add`, `edit`, or `delete` automatically redirects to `/users/login?redirect=...`:

```go
func (c *ArticlesController) BeforeFilter(_ context.Context) error {
	c.AddViewClasses(view.JSONView)
	auth, err := authentication.NewComponent(c, authentication.ComponentConfig{})
	if err != nil {
		return err
	}
	return auth.AllowUnauthenticated("index", "view", "tags").CheckIdentity()
}
```

### 2. Pagination + `.json` Negotiation ([`controller/articles_controller.go`](controller/articles_controller.go))

One action serves both HTML (`templates/Articles/index.html`) and JSON (`/articles.json` or `Accept: application/json`):

```go
func (c *ArticlesController) Index(ctx context.Context) error {
	articles, err := controller.Paginate(ctx, c, c.Articles.Find(), paging.Settings{
		Order: []paging.Order{
			{Field: "Articles.created", Direction: paging.Desc},
			{Field: "Articles.id", Direction: paging.Desc},
		},
	})
	if err != nil {
		return err
	}
	c.Set("articles", articles)
	c.ViewBuilder().SetOption("serialize", []string{"articles"})
	return nil
}
```

### 3. Production Security Middleware Stack ([`app/application.go`](app/application.go))

`Middleware` layers security headers (including strict same-origin CSP), error rendering, assets, routing, body parsing, CSRF, login rate limiting, and authentication in explicit order:

```go
func (a *Application) Middleware(queue *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return queue.Add(
		cakehttp.NewSecurityHeadersMiddleware().
			NoSniff().
			SetXFrameOptions(cakehttp.FrameSameOrigin, "").
			SetReferrerPolicy(cakehttp.ReferrerStrictOriginWhenCrossOrigin).
			SetContentSecurityPolicy(cakehttp.ContentSecurityPolicySelf),
		cakeerror.NewMiddleware(cakeerror.Config{Templates: a.templates, Debug: a.debug}),
		routing.NewAssetMiddleware(view.Assets(), routing.AssetOptions{CacheTime: view.AssetCacheTime}),
		routing.NewAssetMiddleware(a.webroot.FS(), routing.AssetOptions{}),
		routing.NewRoutingMiddleware(a.routes),
		cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
		cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{HTTPOnly: true}),
		a.loginLimit,
		authentication.NewMiddleware(a.AuthenticationService),
	)
}
```

---

## Configuration & Tests

| Environment Variable | Default | Description |
|---|---|---|
| `DATABASE_URL` | `sqlite:///.../tmp/blog.sqlite` | SQLite, PostgreSQL, or MySQL DSN |
| `SECURITY_SALT` | Random per run | Signing key for CSRF tokens |
| `LOGIN_MAX_ATTEMPTS` | `5` | Max failed login attempts per account per 15-minute window |
| `APP_BASE_URL` | *(empty)* | Optional public base URL for absolute redirects |
| `DEBUG` | `false` | Set `true` to reload templates on every request and show detailed errors |

```bash
# Run unit tests
go test ./examples/blog/...

# Run black-box acceptance suite (flows, auth, CSRF, hostile input, UI)
(cd ../../acceptance/blog && ACCEPTANCE_DB=sqlite go test -count=1 .)
```

See also: [`docs/content/tutorial.md`](../../docs/content/tutorial.md) · [`examples/quickstart`](../quickstart) · [`examples/depot`](../depot)
