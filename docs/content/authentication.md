---
title: "Authentication"
linkTitle: "Authentication"
group: "Security"
weight: 15
description: "Authenticating requests with AuthenticationService, identifiers, authenticators (Session, Form, Token, JWT, HTTP Basic/Digest, Cookie, OAuth2/OIDC + PKCE), and middleware."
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

`NewBearerProvider` enforces `Authorization: Bearer <token>` (`RequirePrefix: true`).
To support multiple revocable hashed API tokens per user without adding a token
column on the users table, set `UseTokenStore: true` on `BearerAuthConfig` (backed
by `CreateAuthTokens` / `TokenStore.Verify`):

```go
// NewMultiTokenBearerProvider authenticates multiple revocable hashed API tokens
// per user against TokenStore (gocake_auth_tokens) with Authorization: Bearer <token>.
func NewMultiTokenBearerProvider(users *orm.Table[User]) authentication.ServiceProvider {
	return authentication.NewBearerProvider(users, authentication.BearerAuthConfig{
		UseTokenStore: true,
		Finder:        "active",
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

## OAuth2 and OIDC Social Login (PKCE)

`authentication` provides pure-Go Authorization Code + PKCE (`S256`) login via
`OAuth2Client` and `OAuth2Authenticator`, with built-in provider presets
(`GoogleOAuth2Provider`, `GitHubOAuth2Provider`, `DiscordOAuth2Provider`,
`GenericOIDCProvider`, and `DiscoverOIDCProvider`).

- **Trusted redirect URLs**: Relative callback paths (such as `"/auth/google/callback"`)
  are resolved against `routing.SetFullBaseURL` / `App.fullBaseUrl`, never from an
  untrusted request `Host` header.
- **CSRF & replay protection**: `BeginAuth` stores a CSPRNG `state`, `nonce`, and PKCE
  `code_verifier` inside an HMAC-signed `HttpOnly`, `SameSite=Lax` cookie;
  `HandleCallback` and `OAuth2Authenticator` clear the state cookie immediately
  on callback and reject replayed, tampered, or expired states.
- **Account linking & verified email safety**: Register `CreateUserIdentities` to
  create the `gocake_user_identities` table and wire `SQLAccountLinker`.
  `AutoLinkByVerifiedEmail` defaults to `false`, and unverified OAuth emails
  (`EmailVerified == false`) **never** auto-link to an existing account, returning
  `authentication.ErrUnverifiedEmailCollision`.

```go
// OAuth2Migrations registers the gocake_user_identities migration so
// SQLAccountLinker can store linked OAuth2 and OIDC accounts.
func OAuth2Migrations() *migrations.Source {
	return migrations.NewSource().Add(20260101000001, &authentication.CreateUserIdentities{})
}

// NewOAuth2ServiceProvider configures session persistence alongside OAuth2 + PKCE
// login using Google and GitHub providers and SQLAccountLinker.
func NewOAuth2ServiceProvider(users *orm.Table[User], clientID, clientSecret string) (authentication.ServiceProvider, *authentication.OAuth2Client, error) {
	linker, err := authentication.NewSQLAccountLinker(authentication.SQLAccountLinkerConfig[User]{
		UsersTable:              users,
		AutoLinkByVerifiedEmail: false,
		CreateUser: func(_ context.Context, profile *authentication.OAuth2Profile) (*User, error) {
			return &User{Email: profile.Email}, nil
		},
	})
	if err != nil {
		return nil, nil, err
	}
	client, err := authentication.NewOAuth2Client(authentication.OAuth2ClientConfig{
		Linker: linker,
		Providers: []authentication.OAuth2Provider{
			authentication.GoogleOAuth2Provider(clientID, clientSecret, "/auth/google/callback"),
			authentication.GitHubOAuth2Provider(clientID, clientSecret, "/auth/github/callback"),
		},
	})
	if err != nil {
		return nil, nil, err
	}
	provider := func(_ *cakehttp.ServerRequest) *authentication.Service {
		sessionID := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{
			TokenField: "id",
			DataField:  "key",
			Resolver:   authentication.NewOrmResolver(users),
		})
		svc := authentication.NewService(authentication.ServiceConfig{})
		svc.AddAuthenticator(authentication.NewPrimaryKeySessionAuthenticator(sessionID, authentication.PrimaryKeySessionAuthenticatorConfig{}))
		svc.AddAuthenticator(authentication.NewOAuth2Authenticator(client, authentication.OAuth2AuthenticatorConfig{
			CallbackURL: []string{"/auth/google/callback", "/auth/github/callback"},
		}))
		return svc
	}
	return provider, client, nil
}
```

## Hashed Tokens, Email Verification, and Password Reset

`authentication` provides `TokenStore` (backed by the `CreateAuthTokens`
migration / `gocake_auth_tokens` table across SQLite, PostgreSQL, and
MySQL/MariaDB), login timing equalization in `PasswordIdentifier`, and
turnkey `FlowService` workflows for email verification and password reset:

- **Hashed single-use, refresh & API tokens (`TokenStore`)**: Generates 32-byte
  CSPRNG raw tokens, persists only their 64-character SHA-256 hex digest
  (`token_hash`), atomically consumes single-use tokens (`Consume`), verifies
  long-lived `api_token` tokens (`Verify`), rotates refresh tokens
  (`TokenPurposeRefresh` via `Rotate`, atomically claiming the old token and
  issuing a successor in the same `family_id`, or revoking the entire family
  with `ErrRefreshTokenReused` on replay), revokes per user (`RevokeForUser`)
  or per family (`RevokeFamily`), and registers `"gocake.auth.prune_tokens"`
  via `RegisterTokenCleanupJob`.
- **JWT `token_version` revocation**: Set `TokenVersionClaim` (e.g. `"ver"`)
  and `TokenVersionField` (e.g. `"token_version"`) on `JwtAuthenticatorConfig`
  with `UseIdentifier: true` to reject any JWT whose version claim no longer
  matches the loaded user entity (instant revocation on logout, password
  change, or deactivation).
- **Login timing equalization**: `PasswordIdentifier` checks missing users and
  empty password hashes against a precomputed dummy hash using the configured
  `PasswordHasher` so invalid-username logins do not short-circuit.
- **Account recovery & verification (`FlowService`)**: Uses `routing.FullBaseURL()`
  (or `App.fullBaseUrl` / `FlowConfig.BaseURL`) and never reads untrusted `Host`
  headers, equalizes `RequestPasswordReset` against unknown emails (neutral `nil`
  return + dummy work), supports sync `Mailer`/`Transport` or async `*jobs.Queue`
  delivery, and invokes `SessionInvalidator` on `CompletePasswordReset`.

```go
// AccountUser is an ORM-backed user entity supporting email verification and password reset.
type AccountUser struct {
	orm.Entity
	ID              int        `json:"id" orm:"id"`
	Email           string     `json:"email" orm:"email"`
	PasswordHash    string     `json:"-" orm:"password_hash"`
	EmailVerifiedAt *time.Time `json:"email_verified_at" orm:"email_verified_at"`
}

// SetupAccountFlows configures the hashed token store, cleanup job, and turnkey
// email verification and password reset FlowService backed by jobs and mailer.
func SetupAccountFlows(
	ctx context.Context,
	conn *database.Connection,
	users *orm.Table[AccountUser],
	transport mailer.Transport,
	reg *jobs.Registry,
	invalidate func(context.Context, string) error,
) (*authentication.TokenStore, *authentication.FlowService, error) {
	if err := authentication.EnsureTokenSchema(ctx, conn); err != nil {
		return nil, nil, err
	}
	store := authentication.NewTokenStore(conn)
	authentication.RegisterTokenCleanupJob(reg, store)

	flows := authentication.NewFlowService(authentication.FlowConfig{
		Tokens:             store,
		Users:              authentication.NewORMFlowUserAdapter(users, authentication.ORMFlowUserConfig{}),
		Transport:          transport,
		FromEmail:          "noreply@example.com",
		Queue:              jobs.NewQueue(conn),
		SessionInvalidator: authentication.SessionInvalidatorFunc(invalidate),
	})
	flows.RegisterEmailJob(reg)
	return store, flows, nil
}
```

## Headless JWT + Rotating Refresh Token Flow (`NewJWTFlow`)

For pure JSON API backends (such as SPA or mobile clients),
`authentication.NewJWTFlow[U]` combines HS256 Bearer JWT authentication
(requiring `Authorization: Bearer <token>` and disabling `?token=` query tokens
by default unless `AllowQueryToken: true` is set, while checking live user state
and `token_version` revocation on every request), single-use rotating refresh
tokens with family replay detection via `TokenStore`, and optional revocable
per-user API keys (`EnableAPIKeys: true`):

```go
// NewHeadlessJWTFlow configures HS256 access tokens, rotating hashed refresh
// tokens, instant token_version logout, and optional per-user API keys.
func NewHeadlessJWTFlow(users *orm.Table[User], secret []byte) *authentication.JWTFlow[User] {
	return authentication.NewJWTFlow(users, authentication.JWTFlowConfig{
		Secret:        secret,
		EnableAPIKeys: true,
	})
}
```
