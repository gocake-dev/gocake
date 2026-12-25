package authentication

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/orm"
)

// WebAuthConfig configures a session + login-form ServiceProvider built by
// NewWebProvider. Zero values pick sensible defaults from the users table.
type WebAuthConfig struct {
	// LoginURL is the path the login form posts to; "/login" when empty.
	LoginURL string
	// LoginURLs optionally adds extra login paths alongside LoginURL.
	LoginURLs []string
	// UsernameField is the database column (and default form field) for the
	// username; defaults to "email" when the entity has an email column,
	// otherwise "username".
	UsernameField string
	// FormUsernameField optionally overrides the login form input name
	// (defaults to UsernameField).
	FormUsernameField string
	// PasswordField is the database column storing the password hash; defaults
	// to "password_hash" when the entity has that column, otherwise "password".
	PasswordField string
	// FormPasswordField optionally overrides the login form password input
	// name; "password" when empty.
	FormPasswordField string
	// IDField is the primary key column stored in the session; defaults to the
	// table's primary key ("id").
	IDField string
	// Redirect is the URL unauthenticated visitors are redirected to; defaults
	// to LoginURL unless DisableRedirect is true.
	Redirect string
	// DisableRedirect leaves UnauthenticatedRedirect empty so unauthenticated
	// requests receive ErrUnauthenticated instead of a redirect.
	DisableRedirect bool
	// QueryParam is the query parameter carrying the return URL; "redirect"
	// when empty.
	QueryParam string
	// PasswordHasher optionally overrides DefaultPasswordHasher.
	PasswordHasher PasswordHasher
	// Finder optionally applies a named ORM finder on the OrmResolver.
	Finder string
}

// NewWebProvider returns a ServiceProvider configured for browser session +
// login form authentication using PrimaryKeySessionAuthenticator and
// FormAuthenticator. Each request receives a fresh Service and fresh
// identifiers so ErrServiceReused cannot occur while the stateless OrmResolver
// is shared safely across requests.
func NewWebProvider[E any](usersTable *orm.Table[E], cfg WebAuthConfig) ServiceProvider {
	if usersTable == nil {
		panic("authentication: NewWebProvider needs a non-nil users table")
	}
	probe := new(E)
	loginURL := cfg.LoginURL
	if loginURL == "" {
		loginURL = "/login"
	}
	loginURLs := []string{loginURL}
	for _, u := range cfg.LoginURLs {
		if u != "" && !slices.Contains(loginURLs, u) {
			loginURLs = append(loginURLs, u)
		}
	}
	usernameCol := cfg.UsernameField
	if usernameCol == "" {
		if orm.HasColumn(probe, "email") {
			usernameCol = "email"
		} else {
			usernameCol = "username"
		}
	}
	formUsername := cfg.FormUsernameField
	if formUsername == "" {
		formUsername = usernameCol
	}
	passwordCol := cfg.PasswordField
	if passwordCol == "" {
		if orm.HasColumn(probe, "password_hash") {
			passwordCol = "password_hash"
		} else {
			passwordCol = "password"
		}
	}
	formPassword := cfg.FormPasswordField
	if formPassword == "" {
		formPassword = "password"
	}
	idField := cfg.IDField
	if idField == "" {
		if pk := usersTable.PrimaryKey(); len(pk) > 0 && pk[0] != "" {
			idField = pk[0]
		} else {
			idField = "id"
		}
	}
	redirect := cfg.Redirect
	if redirect == "" && !cfg.DisableRedirect {
		redirect = loginURL
	}
	queryParam := cfg.QueryParam
	if queryParam == "" && !cfg.DisableRedirect {
		queryParam = "redirect"
	}
	resolver := NewOrmResolver(usersTable)
	if cfg.Finder != "" {
		resolver = resolver.WithFinder(cfg.Finder)
	}
	hasher := cfg.PasswordHasher

	return func(_ *cakehttp.ServerRequest) *Service {
		sessionIdentifier := NewTokenIdentifier(TokenIdentifierConfig{
			TokenField: idField,
			DataField:  "key",
			Resolver:   resolver,
		})
		passIdentifier := NewPasswordIdentifier(PasswordIdentifierConfig{
			UsernameFields: []string{usernameCol},
			PasswordField:  passwordCol,
			Resolver:       resolver,
			PasswordHasher: hasher,
		})
		svc := NewService(ServiceConfig{
			UnauthenticatedRedirect: redirect,
			QueryParam:              queryParam,
		})
		svc.AddAuthenticator(NewPrimaryKeySessionAuthenticator(sessionIdentifier, PrimaryKeySessionAuthenticatorConfig{
			IDField: idField,
		}))
		svc.AddAuthenticator(NewFormAuthenticator(passIdentifier, FormAuthenticatorConfig{
			LoginURL:      loginURLs,
			UsernameField: formUsername,
			PasswordField: formPassword,
		}))
		return svc
	}
}

// BearerAuthConfig configures a stateless Bearer token ServiceProvider built by
// NewBearerProvider.
type BearerAuthConfig struct {
	// TokenField is the database column storing the token; defaults to
	// "api_token" when the entity has that column, otherwise "token".
	TokenField string
	// Header is the HTTP header carrying the token; "Authorization" when empty.
	Header string
	// TokenPrefix is the prefix stripped from the header value; defaults to
	// "Bearer" when empty and Header is empty or "Authorization" (left empty
	// for custom headers such as "X-API-Key").
	TokenPrefix string
	// AllowUnprefixed disables the automatic RequirePrefix enforcement when
	// the effective TokenPrefix is "Bearer".
	AllowUnprefixed bool
	// QueryParam optionally also accepts the token from a query parameter.
	QueryParam string
	// HashAlgorithm optionally hashes incoming tokens before lookup (e.g. "sha256").
	HashAlgorithm string
	// Finder optionally applies a named ORM finder on the OrmResolver.
	Finder string
	// UseTokenStore verifies incoming Bearer tokens against TokenStore
	// (gocake_auth_tokens) instead of a column on usersTable, supporting
	// multiple revocable hashed API tokens per user.
	UseTokenStore bool
	// TokenPurpose is the TokenStore purpose verified when UseTokenStore is
	// true; defaults to TokenPurposeAPIToken.
	TokenPurpose string
	// IDField is the user primary key column matched against AuthToken.UserID
	// when UseTokenStore is true; defaults to usersTable's primary key ("id").
	IDField string
}

// NewBearerProvider returns a stateless ServiceProvider authenticating requests
// via Authorization: Bearer <token> against usersTable. Each request gets a
// fresh Service while sharing the stateless OrmResolver.
func NewBearerProvider[E any](usersTable *orm.Table[E], cfg BearerAuthConfig) ServiceProvider {
	if usersTable == nil {
		panic("authentication: NewBearerProvider needs a non-nil users table")
	}
	tokenField := cfg.TokenField
	if tokenField == "" {
		if orm.HasColumn(new(E), "api_token") {
			tokenField = "api_token"
		} else {
			tokenField = "token"
		}
	}
	idField := cfg.IDField
	if idField == "" {
		if pk := usersTable.PrimaryKey(); len(pk) > 0 && pk[0] != "" {
			idField = pk[0]
		} else {
			idField = "id"
		}
	}
	var idKind reflect.Kind
	if ft, ok := orm.ColumnType(new(E), idField); ok {
		idKind = ft.Kind()
	}
	purpose := cfg.TokenPurpose
	if purpose == "" {
		purpose = TokenPurposeAPIToken
	}
	header := cfg.Header
	if header == "" {
		header = "Authorization"
	}
	prefix := cfg.TokenPrefix
	if prefix == "" && strings.EqualFold(header, "Authorization") {
		prefix = "Bearer"
	}
	requirePrefix := !cfg.AllowUnprefixed && strings.EqualFold(strings.TrimSpace(prefix), "Bearer")
	resolver := NewOrmResolver(usersTable)
	if cfg.Finder != "" {
		resolver = resolver.WithFinder(cfg.Finder)
	}

	return func(_ *cakehttp.ServerRequest) *Service {
		var tokenIdentifier Identifier
		if cfg.UseTokenStore {
			tokenIdentifier = NewCallbackIdentifier(func(ctx context.Context, creds map[string]string) (any, error) {
				raw := creds[CredentialToken]
				if raw == "" {
					return nil, nil
				}
				conn, err := usersTable.Connection()
				if err != nil {
					return nil, err
				}
				tok, err := NewTokenStore(conn).Verify(ctx, purpose, raw)
				if err != nil {
					if errors.Is(err, ErrInvalidOrExpiredToken) {
						return nil, nil
					}
					return nil, err
				}
				lookupID, ok := coerceTokenUserID(idKind, tok.UserID)
				if !ok {
					return nil, nil
				}
				return resolver.Find(ctx, map[string]any{idField: lookupID}, ResolverAnd)
			})
		} else {
			tokenIdentifier = NewTokenIdentifier(TokenIdentifierConfig{
				TokenField:    tokenField,
				DataField:     CredentialToken,
				Resolver:      resolver,
				HashAlgorithm: cfg.HashAlgorithm,
			})
		}
		svc := NewService(ServiceConfig{})
		svc.AddAuthenticator(NewTokenAuthenticator(tokenIdentifier, TokenAuthenticatorConfig{
			Header:        header,
			QueryParam:    cfg.QueryParam,
			TokenPrefix:   prefix,
			RequirePrefix: requirePrefix,
		}))
		return svc
	}
}

func coerceTokenUserID(idKind reflect.Kind, rawID string) (any, bool) {
	switch idKind {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil {
			return nil, false
		}
		return n, true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(rawID, 10, 64)
		if err != nil {
			return nil, false
		}
		return n, true
	default:
		return rawID, rawID != ""
	}
}

type prefixRoute struct {
	prefix   string
	provider ServiceProvider
}

// NewPrefixRouterProvider dispatches authentication to the ServiceProvider
// whose path prefix matches req.Path(), checking longer prefixes first (for
// example "/api/" before "/" or ""). Panics when routes is empty or contains a
// nil ServiceProvider.
func NewPrefixRouterProvider(routes map[string]ServiceProvider) ServiceProvider {
	if len(routes) == 0 {
		panic("authentication: NewPrefixRouterProvider needs at least one route")
	}
	entries := make([]prefixRoute, 0, len(routes))
	for prefix, provider := range routes {
		if provider == nil {
			panic("authentication: NewPrefixRouterProvider route " + prefix + " has a nil ServiceProvider")
		}
		entries = append(entries, prefixRoute{prefix: prefix, provider: provider})
	}
	sort.Slice(entries, func(i, j int) bool {
		if len(entries[i].prefix) != len(entries[j].prefix) {
			return len(entries[i].prefix) > len(entries[j].prefix)
		}
		return entries[i].prefix < entries[j].prefix
	})

	return func(req *cakehttp.ServerRequest) *Service {
		path := ""
		if req != nil {
			path = req.Path()
		}
		for _, e := range entries {
			if matchAuthPrefix(path, e.prefix) {
				return e.provider(req)
			}
		}
		return nil
	}
}

func matchAuthPrefix(path, prefix string) bool {
	if prefix == "" {
		return true
	}
	if strings.HasSuffix(prefix, "/") {
		return strings.HasPrefix(path, prefix) || path == strings.TrimSuffix(prefix, "/")
	}
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}
