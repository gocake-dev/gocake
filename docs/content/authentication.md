---
title: "Authentication"
linkTitle: "Authentication"
group: "Security"
weight: 15
description: "Authenticating requests with AuthenticationService, identifiers, authenticators (Session, Form, Token, JWT, HTTP Basic/Digest, Cookie), and middleware."
---

The package `github.com/gocake-dev/gocake/authentication` ports CakePHP's
Authentication plugin (`Service`, `Middleware`, `Component`, `IdentityHelper`,
identifiers, password hashers, and authenticators).

| CakePHP | gocake |
|---|---|
| `AuthenticationService` | `authentication.NewService(config)` |
| `SessionAuthenticator` / `FormAuthenticator` | `authentication.NewSessionAuthenticator` / `NewFormAuthenticator` |
| `TokenAuthenticator` / `JwtAuthenticator` | `authentication.NewTokenAuthenticator` / `NewJwtAuthenticator` |
| `PasswordIdentifier` / `CallbackIdentifier` | `authentication.NewPasswordIdentifier` / `NewCallbackIdentifier` |
| `AuthenticationMiddleware` | `authentication.NewMiddleware(provider)` |
| `IdentityHelper` | `authentication.NewIdentityHelper(v, config)` |

## Configuring a service with an identifier and authenticator

Wire one or more authenticators onto `authentication.Service` and attach
`authentication.NewMiddleware` to your middleware queue:

```go
// NewTokenService constructs an AuthenticationService backed by a Token authenticator
// and a Callback identifier.
func NewTokenService(users map[string]map[string]any) *authentication.Service {
	id := authentication.NewCallbackIdentifier(func(_ context.Context, creds map[string]string) (any, error) {
		if user, ok := users[creds["token"]]; ok {
			return user, nil
		}
		return nil, nil
	})
	svc := authentication.NewService(authentication.ServiceConfig{})
	svc.AddAuthenticator(authentication.NewTokenAuthenticator(id, authentication.TokenAuthenticatorConfig{
		Header:      "Authorization",
		TokenPrefix: "Bearer",
	}))
	return svc
}
```

Pair authentication with [Authorization](/authorization/) for policy-based
access control.

## Web, Bearer, and Prefix-Routed Presets

For typical web + API applications, use `NewWebProvider` (which combines
`PrimaryKeySessionAuthenticator` and `FormAuthenticator` with fresh
per-request services and identifiers), `NewBearerProvider`, and
`NewPrefixRouterProvider`:

```go
// NewAppAuthProvider splits /api/ bearer authentication from browser session +
// login-form authentication with fresh per-request services.
func NewAppAuthProvider(users *orm.Table[User]) authentication.ServiceProvider {
	return authentication.NewPrefixRouterProvider(map[string]authentication.ServiceProvider{
		"/api/": authentication.NewBearerProvider(users, authentication.BearerAuthConfig{
			TokenField: "api_token",
		}),
		"/": authentication.NewWebProvider(users, authentication.WebAuthConfig{
			LoginURL:      "/login",
			UsernameField: "email",
			PasswordField: "password_hash",
			Redirect:      "/login",
		}),
	})
}
```

## Sessions with ORM entities (`PrimaryKeySessionAuthenticator` vs `SessionAuthenticator`)

`cakehttp.Session` JSON-encodes stored session values, so persisting a typed Go
entity (e.g. `*model.User`) directly with `SessionAuthenticator` deserializes
it back as `map[string]any` on subsequent requests—breaking type assertions
like `identity.OriginalData().(*model.User)` in controllers and authorization
policies and keeping non-hidden fields in the session payload.

For ORM-backed GoCake applications, prefer **`PrimaryKeySessionAuthenticator`**
(`authentication.NewPrimaryKeySessionAuthenticator`): it stores only the
record's primary key in the session and re-loads the fresh, typed Go entity
through your identifier on every request (and immediately invalidates sessions
for deleted or deactivated users). If you use `SessionAuthenticator` directly,
mark sensitive fields with `json:"-"` (baked automatically by `cake bake model`)
or set `Identify: true`.
