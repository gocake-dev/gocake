package authentication

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
)

// Sentinel errors returned by JWTFlow.
var (
	ErrInvalidCredentials  = errors.New("invalid email or password")
	ErrInvalidRefreshToken = errors.New("refresh token is invalid, expired, or revoked")
)

// RequireAuthController is an embeddable base controller for protected API
// controllers. Its BeforeFilter runs RequireIdentity before any scaffold or
// custom action executes, returning 401 Unauthorized (ErrUnauthenticated) when
// no authenticated identity is present.
type RequireAuthController struct {
	controller.BaseController
}

// BeforeFilter enforces that the request carries an authenticated identity.
func (c *RequireAuthController) BeforeFilter(_ context.Context) error {
	return RequireIdentity(c)
}

// RequireIdentity verifies that ctrl's request carries an authenticated
// identity unless the routed action is listed in allowUnauthenticated.
func RequireIdentity(ctrl Controller, allowUnauthenticated ...string) error {
	comp, err := NewComponent(ctrl, ComponentConfig{})
	if err != nil {
		return err
	}
	if len(allowUnauthenticated) > 0 {
		comp.AllowUnauthenticated(allowUnauthenticated...)
	}
	return comp.CheckIdentity()
}

// IdentityFromRequest returns the authenticated Identity attached to req, or nil.
func IdentityFromRequest(req *cakehttp.ServerRequest) Identity {
	if req == nil {
		return nil
	}
	v, ok := req.Attribute("identity")
	if !ok || v == nil {
		return nil
	}
	id, _ := v.(Identity)
	return id
}

// IdentityEntity extracts the typed user entity *E from req's authenticated identity.
func IdentityEntity[E any](req *cakehttp.ServerRequest) (*E, bool) {
	id := IdentityFromRequest(req)
	if id == nil {
		return nil, false
	}
	u, ok := id.OriginalData().(*E)
	if !ok || u == nil {
		return nil, false
	}
	return u, true
}

// JWTTokenPair is the standard JSON response payload returned by JWTFlow
// Login, Refresh, and IssueTokenPair.
type JWTTokenPair[E any] struct {
	User         *E     `json:"user"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

// JWTFlowConfig configures NewJWTFlow. Zero fields pick sensible defaults from E.
type JWTFlowConfig struct {
	// Secret is the HS256 signing key. When empty, utility.Salt() is used.
	Secret []byte
	// AccessTTL is the access JWT lifetime; defaults to 15 minutes.
	AccessTTL time.Duration
	// RefreshTTL is the rotating refresh token lifetime; defaults to 7 days.
	RefreshTTL time.Duration
	// Finder optionally applies a named ORM finder (e.g. "active") on user lookups.
	Finder string
	// Column overrides; auto-detected from E when empty.
	IDField           string
	EmailField        string
	PasswordField     string
	RoleField         string
	TokenVersionField string
	// PasswordHasher overrides DefaultPasswordHasher (bcrypt cost 10).
	PasswordHasher PasswordHasher
	// AllowQueryToken opts into accepting JWTs from the `?token=` query
	// parameter in addition to `Authorization: Bearer <token>`. Defaults to
	// false so tokens are not accepted in URLs.
	AllowQueryToken bool
	// EnableAPIKeys adds a TokenStore-backed authenticator accepting
	// `Authorization: ApiKey <token>` or `X-API-Key: <token>` for TokenPurposeAPIToken.
	EnableAPIKeys bool
	// ExtraAuthenticators optionally appends additional authenticators (for
	// example an API-key TokenAuthenticator) to each per-request Service.
	ExtraAuthenticators func(req *cakehttp.ServerRequest) []Authenticator
}

// JWTFlow provides headless HS256 JWT issuance, TokenStore refresh-token family
// rotation with replay revocation, and token_version-backed immediate logout.
type JWTFlow[E any] struct {
	table             *orm.Table[E]
	secret            []byte
	accessTTL         time.Duration
	refreshTTL        time.Duration
	finder            string
	idField           string
	emailField        string
	passwordField     string
	roleField         string
	tokenVersionField string
	hasRole           bool
	hasTokenVersion   bool
	allowQueryToken   bool
	enableAPIKeys     bool
	hasher            PasswordHasher
	extraAuths        func(req *cakehttp.ServerRequest) []Authenticator
}

// NewJWTFlow constructs a JWTFlow bound to usersTable.
func NewJWTFlow[E any](usersTable *orm.Table[E], cfg JWTFlowConfig) *JWTFlow[E] {
	if usersTable == nil {
		panic("authentication: NewJWTFlow requires a non-nil users table")
	}
	probe := new(E)
	idField := cfg.IDField
	if idField == "" {
		if pk := usersTable.PrimaryKey(); len(pk) > 0 && pk[0] != "" {
			idField = pk[0]
		} else {
			idField = "id"
		}
	}
	emailField := cfg.EmailField
	if emailField == "" {
		emailField = "email"
	}
	passwordField := cfg.PasswordField
	if passwordField == "" {
		if orm.HasColumn(probe, "password_hash") {
			passwordField = "password_hash"
		} else {
			passwordField = "password"
		}
	}
	roleField := cfg.RoleField
	if roleField == "" {
		roleField = "role"
	}
	tvField := cfg.TokenVersionField
	if tvField == "" {
		tvField = "token_version"
	}
	accessTTL := cfg.AccessTTL
	if accessTTL <= 0 {
		accessTTL = 15 * time.Minute
	}
	refreshTTL := cfg.RefreshTTL
	if refreshTTL <= 0 {
		refreshTTL = 7 * 24 * time.Hour
	}
	hasher := cfg.PasswordHasher
	if hasher == nil {
		h, err := NewDefaultPasswordHasher(10)
		if err != nil {
			panic(err)
		}
		hasher = h
	}
	return &JWTFlow[E]{
		table:             usersTable,
		secret:            append([]byte(nil), cfg.Secret...),
		accessTTL:         accessTTL,
		refreshTTL:        refreshTTL,
		finder:            cfg.Finder,
		idField:           idField,
		emailField:        emailField,
		passwordField:     passwordField,
		roleField:         roleField,
		tokenVersionField: tvField,
		hasRole:           orm.HasColumn(probe, roleField),
		hasTokenVersion:   orm.HasColumn(probe, tvField),
		allowQueryToken:   cfg.AllowQueryToken,
		enableAPIKeys:     cfg.EnableAPIKeys,
		hasher:            hasher,
		extraAuths:        cfg.ExtraAuthenticators,
	}
}

func (f *JWTFlow[E]) signingKey() []byte {
	if len(f.secret) > 0 {
		return f.secret
	}
	salt, _ := utility.Salt()
	return []byte(salt)
}

func (f *JWTFlow[E]) tokenStore() (*TokenStore, error) {
	conn, err := f.table.Connection()
	if err != nil {
		return nil, err
	}
	return NewTokenStore(conn), nil
}

// ServiceProvider returns a ServiceProvider for authentication.NewMiddleware
// validating HS256 Bearer JWTs against live users (and token_version when present).
func (f *JWTFlow[E]) ServiceProvider() ServiceProvider {
	resolver := NewOrmResolver(f.table)
	if f.finder != "" {
		resolver = resolver.WithFinder(f.finder)
	}
	return func(req *cakehttp.ServerRequest) *Service {
		ident := NewTokenIdentifier(TokenIdentifierConfig{
			TokenField: f.idField,
			DataField:  "sub",
			Resolver:   resolver,
		})
		jwtCfg := JwtAuthenticatorConfig{
			SecretKey:         f.signingKey(),
			UseIdentifier:     true,
			SubjectKey:        "sub",
			DisableQueryParam: !f.allowQueryToken,
			RequirePrefix:     true,
		}
		if f.hasTokenVersion {
			jwtCfg.TokenVersionClaim = "ver"
			jwtCfg.TokenVersionField = f.tokenVersionField
		}
		jwtAuth, err := NewJwtAuthenticator(ident, jwtCfg)
		if err != nil {
			panic(err)
		}
		svc := NewService(ServiceConfig{})
		svc.AddAuthenticator(jwtAuth)
		if f.enableAPIKeys {
			svc.AddAuthenticator(&apiKeyAuthenticator[E]{flow: f, resolver: resolver})
		}
		if f.extraAuths != nil {
			for _, a := range f.extraAuths(req) {
				if a != nil {
					svc.AddAuthenticator(a)
				}
			}
		}
		return svc
	}
}

// HashPassword hashes plain using the configured PasswordHasher.
func (f *JWTFlow[E]) HashPassword(plain string) (string, error) {
	return f.hasher.Hash(plain)
}

// CheckPassword verifies plain against hash.
func (f *JWTFlow[E]) CheckPassword(plain, hash string) bool {
	return f.hasher.Check(plain, hash)
}

// SignAccessToken signs a short-lived HS256 JWT carrying sub (and ver/role if present).
func (f *JWTFlow[E]) SignAccessToken(user *E) (string, error) {
	idVal, ok := orm.ColumnValue(user, f.idField)
	if !ok || idVal == nil {
		return "", errors.New("authentication: user entity missing id field")
	}
	now := time.Now().UTC()
	claims := jwt.MapClaims{
		"sub": fmt.Sprint(idVal),
		"iat": now.Unix(),
		"exp": now.Add(f.accessTTL).Unix(),
	}
	if f.hasTokenVersion {
		if ver, ok := orm.ColumnValue(user, f.tokenVersionField); ok && ver != nil {
			claims["ver"] = ver
		}
	}
	if f.hasRole {
		if role, ok := orm.ColumnValue(user, f.roleField); ok && role != nil {
			claims["role"] = role
		}
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return tok.SignedString(f.signingKey())
}

// IssueTokenPair signs an access JWT and issues a new rotating refresh token.
func (f *JWTFlow[E]) IssueTokenPair(ctx context.Context, user *E) (*JWTTokenPair[E], error) {
	idVal, ok := orm.ColumnValue(user, f.idField)
	if !ok || idVal == nil {
		return nil, errors.New("authentication: user entity missing id field")
	}
	access, err := f.SignAccessToken(user)
	if err != nil {
		return nil, err
	}
	store, err := f.tokenStore()
	if err != nil {
		return nil, err
	}
	refresh, _, err := store.Issue(ctx, fmt.Sprint(idVal), TokenPurposeRefresh, f.refreshTTL, nil)
	if err != nil {
		return nil, err
	}
	return &JWTTokenPair[E]{
		User:         user,
		AccessToken:  access,
		RefreshToken: refresh,
		TokenType:    "Bearer",
		ExpiresIn:    int(f.accessTTL.Seconds()),
	}, nil
}

// Login verifies email/password against the users table (applying Finder if set)
// and issues an access/refresh token pair.
func (f *JWTFlow[E]) Login(ctx context.Context, email, password string) (*JWTTokenPair[E], error) {
	normalized := strings.ToLower(strings.TrimSpace(email))
	if normalized == "" || password == "" {
		return nil, ErrInvalidCredentials
	}
	q := f.table.Find()
	if f.finder != "" {
		q = q.Find(f.finder)
	}
	col := f.table.Alias() + "." + f.emailField
	user, err := q.Where(map[string]any{col: normalized}).First(ctx)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrInvalidCredentials
	}
	hashRaw, _ := orm.ColumnValue(user, f.passwordField)
	hash, _ := hashRaw.(string)
	if hash == "" || !f.hasher.Check(password, hash) {
		return nil, ErrInvalidCredentials
	}
	return f.IssueTokenPair(ctx, user)
}

// Refresh rotates a single-use refresh token via TokenStore.Rotate (revoking
// the entire token family on replay) and mints a fresh JWT for the active user.
func (f *JWTFlow[E]) Refresh(ctx context.Context, rawRefreshToken string) (*JWTTokenPair[E], error) {
	rawRefreshToken = strings.TrimSpace(rawRefreshToken)
	if rawRefreshToken == "" {
		return nil, ErrInvalidRefreshToken
	}
	store, err := f.tokenStore()
	if err != nil {
		return nil, err
	}
	newRefresh, rec, err := store.Rotate(ctx, rawRefreshToken, f.refreshTTL)
	if err != nil {
		if errors.Is(err, ErrInvalidOrExpiredToken) || errors.Is(err, ErrRefreshTokenReused) {
			return nil, ErrInvalidRefreshToken
		}
		return nil, err
	}
	var lookupID any = rec.UserID
	if n, err := strconv.Atoi(rec.UserID); err == nil && n > 0 {
		lookupID = n
	}
	q := f.table.Find()
	if f.finder != "" {
		q = q.Find(f.finder)
	}
	col := f.table.Alias() + "." + f.idField
	user, err := q.Where(map[string]any{col: lookupID}).First(ctx)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrInvalidRefreshToken
	}
	access, err := f.SignAccessToken(user)
	if err != nil {
		return nil, err
	}
	return &JWTTokenPair[E]{
		User:         user,
		AccessToken:  access,
		RefreshToken: newRefresh,
		TokenType:    "Bearer",
		ExpiresIn:    int(f.accessTTL.Seconds()),
	}, nil
}

// Logout increments the user's token_version (when present) inside a locked
// transaction and revokes all active refresh tokens for userID.
func (f *JWTFlow[E]) Logout(ctx context.Context, userID any) error {
	store, err := f.tokenStore()
	if err != nil {
		return err
	}
	return f.table.Transactional(ctx, func(txCtx context.Context) error {
		if f.hasTokenVersion {
			user, err := f.table.GetForUpdate(txCtx, userID)
			if err != nil {
				return err
			}
			cur, _ := orm.ColumnValue(user, f.tokenVersionField)
			nextVer := incrementInt(cur)
			if err := orm.SetColumnValue(user, f.tokenVersionField, nextVer); err != nil {
				return err
			}
			if err := f.table.SaveOrFail(txCtx, user); err != nil {
				return err
			}
		}
		return store.RevokeForUser(txCtx, fmt.Sprint(userID), TokenPurposeRefresh)
	})
}

// IssueAPIKey creates a revocable hashed API key in TokenStore (max 365 days)
// and returns the one-time plaintext token alongside its stored metadata record.
func (f *JWTFlow[E]) IssueAPIKey(ctx context.Context, userID any, name string, ttl time.Duration) (string, *AuthToken, error) {
	if ttl <= 0 || ttl > 365*24*time.Hour {
		ttl = 365 * 24 * time.Hour
	}
	store, err := f.tokenStore()
	if err != nil {
		return "", nil, err
	}
	meta := map[string]any{"name": strings.TrimSpace(name)}
	return store.Issue(ctx, fmt.Sprint(userID), TokenPurposeAPIToken, ttl, meta)
}

// ListAPIKeys returns active (non-revoked, non-expired) API keys for userID.
func (f *JWTFlow[E]) ListAPIKeys(ctx context.Context, userID any) ([]*AuthToken, error) {
	store, err := f.tokenStore()
	if err != nil {
		return nil, err
	}
	return store.ListForUser(ctx, fmt.Sprint(userID), TokenPurposeAPIToken)
}

// RevokeAPIKey revokes one API key belonging to userID.
func (f *JWTFlow[E]) RevokeAPIKey(ctx context.Context, userID any, tokenID int64) (bool, error) {
	store, err := f.tokenStore()
	if err != nil {
		return false, err
	}
	return store.RevokeByID(ctx, fmt.Sprint(userID), tokenID)
}

type apiKeyAuthenticator[E any] struct {
	flow     *JWTFlow[E]
	resolver Resolver
}

func (a *apiKeyAuthenticator[E]) Identifier() Identifier { return nil }
func (a *apiKeyAuthenticator[E]) Stateless()             {}

func (a *apiKeyAuthenticator[E]) Authenticate(req *cakehttp.ServerRequest) (*Result, error) {
	raw := strings.TrimSpace(req.HeaderLine("X-API-Key"))
	if raw == "" {
		if auth := strings.TrimSpace(req.HeaderLine("Authorization")); len(auth) > 7 && strings.EqualFold(auth[:7], "ApiKey ") {
			raw = strings.TrimSpace(auth[7:])
		}
	}
	if raw == "" {
		return NewResult(nil, StatusFailureOther), nil
	}
	store, err := a.flow.tokenStore()
	if err != nil {
		return nil, err
	}
	tok, err := store.Verify(req.Context(), TokenPurposeAPIToken, raw)
	if err != nil {
		return NewResult(nil, StatusFailureCredentialsInvalid), nil
	}
	var lookupID any = tok.UserID
	if n, err := strconv.Atoi(tok.UserID); err == nil && n > 0 {
		lookupID = n
	}
	user, err := a.resolver.Find(req.Context(), map[string]any{a.flow.idField: lookupID}, ResolverAnd)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return NewResult(nil, StatusFailureIdentityNotFound), nil
	}
	return NewResult(user, StatusSuccess), nil
}

func incrementInt(v any) any {
	switch x := v.(type) {
	case int:
		return x + 1
	case int64:
		return x + 1
	case int32:
		return x + 1
	default:
		return 1
	}
}
