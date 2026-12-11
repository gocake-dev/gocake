---
title: "Rate limiting"
linkTitle: "Rate limiting"
group: "Security"
weight: 10
description: "RateLimitMiddleware and the ratelimit package: how many requests a client may make in a window, answered with 429 past the limit, and the pattern that keeps a login limit from being sidestepped."
---

`cakehttp.RateLimitMiddleware` counts the requests of each client and
refuses those past a limit with `429 Too Many Requests` and a
`Retry-After` header. The counting itself is done by the limiters of
`github.com/gocake-dev/gocake/cakehttp/ratelimit`, which keep their
counters in a cache. It is the counterpart of CakePHP's
`RateLimitMiddleware` and `Cake\Http\RateLimit`.

| CakePHP | gocake |
|---|---|
| `new RateLimitMiddleware([...])` | `cakehttp.NewRateLimitMiddleware(cakehttp.RateLimitConfig{...})`, which returns an error for a bad configuration |
| `'limit'`, `'window'` (seconds) | `Limit`, `Window` (a `time.Duration`, at least a second) |
| `'identifier' => 'ip'`, `'user'`, `'route'`, `'api_key'` | `Identifier: []string{cakehttp.RateLimitByIP}` and its siblings |
| `'identifierCallback'`, `'limitCallback'`, `'costCallback'` | `IdentifierFunc`, `LimitFunc`, `Cost` |
| `'skipCheck'` | `SkipCheck func(*cakehttp.ServerRequest) bool` |
| `'strategy' => 'sliding_window'`, `'fixed_window'`, `'token_bucket'` | `Strategy`, or `Limiter` for a limiter of your own |
| `'headers' => false`, `'includeRetryAfter' => false` | `NoHeaders`, `NoRetryAfter` |
| `'cache' => 'rate_limit'` | `Cache`: any `ratelimit.Cache`; every cache engine is one. The default is an in-memory `cache.NewArrayEngine(0)` |
| `'limiters'`, `'limiterResolver'` | `Limiters map[string]cakehttp.RateLimiterOptions`, `LimiterResolver` |
| (none) | `RateLimitMiddleware.Reset(req)` forgets the count of the request's client |

The zero `RateLimitConfig` is CakePHP's default: 60 requests a minute
per client address, with a sliding window. The middleware goes after
routing when it needs the route (`RateLimitByRoute`, `SkipCheck` on the
action), and after authentication when it limits by user.

Behind a reverse proxy every request comes from the proxy's address, so
a limit by address counts all clients as one. Trust the proxy in the
server configuration and set `IPHeader: []string{cakehttp.ClientIPAddr}`.

## Limiting logins

A login limit is only as good as its weakest way around. The blog limits
the passwords tried on one account to five in fifteen minutes, and its
configuration closes three ways around such a limit:

- It counts every request that carries credentials, whatever its method.
  The form authenticator checks the email and password in the body of
  any request to the login URL, so a limit that counted only `POST`
  would let a `PUT`, a `PATCH` or a `POST` overridden by `_method` guess
  without limit.
- It counts per account, not per text sent. The key is the primary key
  of the user the address finds, looked up the way the password
  identifier looks it up. On MySQL, whose collations ignore case,
  accents and trailing spaces, `René@example.com` and
  `rene@example.com` reach the same row; keyed on the text, each
  spelling would get a fresh set of attempts on the same password.
- Only a successful login by the form resets the count, using the same
  key. A visitor already logged in through the session who posts
  somebody else's address must not wipe that address's count.

The middleware sits after CSRF protection and before authentication, so
a refused attempt never reaches the password check:

```go
// newLoginLimit limits the logins tried on one account to maxAttempts per
// LoginAttemptWindow; past that the login is refused with 429 and
// Retry-After, even with the right password. Attempts are counted per
// account the users lookup resolves the address to (loginLimitKey). A
// successful login resets the count (UsersController.Login), so only
// failures add up.
//
// Every request to the login action that carries credentials is counted,
// whatever its method: the form authenticator checks the email and
// password it finds in the body of any request to /users/login, so a
// limiter that counted only POSTs let a PUT, a PATCH or a POST
// overridden by _method try passwords without limit (REV-83). Requests
// without both fields are not counted, as the authenticator does not
// check them.
func newLoginLimit(maxAttempts int, users authentication.Resolver) (*cakehttp.RateLimitMiddleware, error) {
	return cakehttp.NewRateLimitMiddleware(cakehttp.RateLimitConfig{
		Limit:     maxAttempts,
		Window:    LoginAttemptWindow,
		NoHeaders: true,
		SkipCheck: func(req *cakehttp.ServerRequest) bool {
			params, ok := routing.RequestParams(req)
			return !ok || params.Controller != "Users" || params.Action != "login" || !postsCredentials(req)
		},
		IdentifierFunc: func(req *cakehttp.ServerRequest) string {
			return loginLimitKey(req, users)
		},
	})
}
```

The key asks the same resolver the password identifier uses. An address
that finds nobody cannot log in, so its key only has to be stable:

```go
// loginLimitKey is the counter a login attempt is charged to: the
// primary key of the user the posted address finds, looked up exactly as
// the password identifier looks it up, else the address without case or
// surrounding spaces. Keying on the text sent would give each spelling
// that reaches the same row its own counter: on MySQL, whose collations
// ignore case, accents and trailing spaces, "René@example.com" and
// "rene@example.com " find the same user, and an attacker could spend a
// fresh limit on each variant (REV-83b). An address that finds no user
// cannot log in, so its key only needs to be stable.
//
// When the lookup fails, the attempt is charged to the address key: the
// authenticator's own lookup then fails too, so no password is checked
// on that request and the limit is not weakened.
func loginLimitKey(req *cakehttp.ServerRequest, users authentication.Resolver) string {
	email := req.DataString("email")
	found, err := users.Find(req.Context(), map[string]any{"email": email}, authentication.ResolverOr)
	if user, ok := found.(*model.User); err == nil && ok && user != nil {
		return "login:user:" + strconv.Itoa(user.ID)
	}
	return "login:email:" + strings.ToLower(strings.TrimSpace(email))
}
```

The login action resets the count only when the form authenticator
logged the visitor in. `Reset` asks the middleware's `IdentifierFunc`
again, so the reset reaches the counter the failures were charged to:

```go
// Login shows the login form. The authentication middleware has already
// checked a posted form: a valid login forgets the failed attempts on the
// account and goes to the page the visitor came from (?redirect=) or the
// articles; a failed one shows the form again with an error.
func (c *UsersController) Login(_ context.Context) error {
	auth, err := authentication.NewComponent(c, authentication.ComponentConfig{})
	if err != nil {
		return err
	}
	if result := auth.Result(); result != nil && result.IsValid() {
		// Only a login by the form forgets the attempts: a visitor
		// already logged in through the session who posts another
		// address must not wipe that address's count.
		_, byForm := auth.Service().AuthenticationProvider().(*authentication.FormAuthenticator)
		if c.LoginAttempts != nil && byForm {
			if err := c.LoginAttempts.Reset(c.Request()); err != nil {
				return err
			}
		}
		return c.Redirect(auth.LoginRedirect("/articles"))
	}
	if c.Request().IsMethod("post") {
		c.Flash().Error("Invalid email or password")
	}
	return nil
}
```

The tests in `internal/blogtest` drive the blog over HTTP on SQLite,
MySQL and PostgreSQL: each method form is counted, every spelling MySQL
resolves to one account shares its counter, and a login by any of them
resets it.
