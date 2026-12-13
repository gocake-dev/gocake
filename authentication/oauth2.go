package authentication

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
)

const (
	// OAuth2ProfileAttribute is the request attribute where Middleware stores
	// the normalized *OAuth2Profile when OAuth2Authenticator runs a callback.
	OAuth2ProfileAttribute = "oauth2Profile"
	// OAuth2RedirectAttribute is the request attribute where Middleware stores
	// the sanitized local redirect target preserved in the OAuth2 state cookie.
	OAuth2RedirectAttribute = "oauth2Redirect"

	// DefaultOAuth2StateCookieName is the default cookie storing signed PKCE/state state.
	DefaultOAuth2StateCookieName = "gocake_oauth2_state"
	// DefaultOAuth2StateTTL is the default lifetime of the OAuth2 state cookie.
	DefaultOAuth2StateTTL = 10 * time.Minute
	// DefaultOAuth2HTTPTimeout is the default timeout for outbound OAuth2 HTTP requests.
	DefaultOAuth2HTTPTimeout = 15 * time.Second

	oauth2MetaProfileKey  = "oauth2_profile"
	oauth2MetaRedirectKey = "oauth2_redirect"

	oauth2StateDomainSep   = "gocake-oauth2-state-v1."
	oauth2MaxResponseBytes = 1 << 20 // 1 MiB cap for token/userinfo responses
	githubDefaultUserURL   = "https://api.github.com/user"
	githubDefaultEmailsURL = "https://api.github.com/user/emails"
)

// Errors returned by OAuth2 configuration, state validation, token exchange,
// and userinfo normalization.
var (
	ErrMissingRedirectURL     = errors.New("authentication: OAuth2 redirect URL or App.fullBaseUrl is required")
	ErrInvalidRedirectURL     = errors.New("authentication: invalid OAuth2 redirect URL")
	ErrMissingSigningSecret   = errors.New("authentication: OAuth2 signing secret or utility.Salt() is required")
	ErrUnknownOAuth2Provider  = errors.New("authentication: unknown OAuth2 provider")
	ErrInvalidOAuth2Provider  = errors.New("authentication: invalid OAuth2 provider configuration")
	ErrInvalidOAuth2Request   = errors.New("authentication: OAuth2 request is required")
	ErrMissingOAuth2State     = errors.New("authentication: OAuth2 state cookie or parameter is missing")
	ErrInvalidOAuth2State     = errors.New("authentication: OAuth2 state cookie is invalid")
	ErrExpiredOAuth2State     = errors.New("authentication: OAuth2 state cookie has expired")
	ErrOAuth2StateMismatch    = errors.New("authentication: OAuth2 state parameter mismatch")
	ErrOAuth2StateReused      = errors.New("authentication: OAuth2 state has already been used")
	ErrOAuth2ProviderMismatch = errors.New("authentication: OAuth2 provider mismatch")
	ErrMissingOAuth2Code      = errors.New("authentication: OAuth2 authorization code is missing")
	ErrOAuth2TokenExchange    = errors.New("authentication: OAuth2 token exchange failed")
	ErrOAuth2UserInfo         = errors.New("authentication: OAuth2 userinfo request failed")
	ErrOAuth2NonceMismatch    = errors.New("authentication: OIDC id_token nonce mismatch")
	ErrOAuth2SubjectMismatch  = errors.New("authentication: OIDC id_token subject does not match userinfo")
	ErrInvalidOAuth2Profile   = errors.New("authentication: OAuth2 profile is missing required user identifier")
)

// OAuth2Error represents an error returned by an OAuth2 authorization or token endpoint.
type OAuth2Error struct {
	Code        string
	Description string
	URI         string
	StatusCode  int
	Cause       error
}

// Error implements error.
func (e *OAuth2Error) Error() string {
	var b strings.Builder
	if e.Cause != nil {
		b.WriteString(e.Cause.Error())
	} else {
		b.WriteString("authentication: OAuth2 error")
	}
	if e.Code != "" {
		b.WriteString(": ")
		b.WriteString(e.Code)
	}
	if e.Description != "" {
		b.WriteString(" (")
		b.WriteString(e.Description)
		b.WriteString(")")
	}
	return b.String()
}

// Unwrap returns the underlying sentinel cause, if any.
func (e *OAuth2Error) Unwrap() error { return e.Cause }

// OAuth2Profile holds the normalized user attributes returned by an OAuth2 or OIDC provider.
type OAuth2Profile struct {
	Provider       string         `json:"provider"`
	ProviderUserID string         `json:"provider_user_id"`
	Email          string         `json:"email"`
	EmailVerified  bool           `json:"email_verified"`
	Name           string         `json:"name"`
	AvatarURL      string         `json:"avatar_url"`
	Raw            map[string]any `json:"raw,omitempty"`
}

// OAuth2Provider configures an OAuth2 (Authorization Code + PKCE) or OIDC identity provider.
type OAuth2Provider struct {
	// Name identifies the provider (e.g. "google", "github", "discord", "oidc").
	Name string
	// ClientID is the OAuth2 client identifier.
	ClientID string
	// Issuer optionally specifies the expected OIDC "iss" claim for id_token validation.
	Issuer string
	// ClientSecret is the OAuth2 client secret (optional for public PKCE clients).
	ClientSecret string
	// AuthURL is the provider's authorization endpoint.
	AuthURL string
	// TokenURL is the provider's token exchange endpoint.
	TokenURL string
	// UserInfoURL is the provider's user profile endpoint.
	UserInfoURL string
	// EmailsURL optionally specifies a secondary endpoint (such as GitHub's
	// /user/emails) queried when UserInfoURL does not return a verified email.
	EmailsURL string
	// Scopes lists the OAuth2 scopes requested during authorization.
	Scopes []string
	// RedirectURL is the callback URL registered with the provider. It may be
	// an absolute http(s) URL or a local path (such as "/auth/google/callback")
	// resolved against routing.FullBaseURL() or App.fullBaseUrl — never from an
	// untrusted request Host header.
	RedirectURL string
	// ExtraAuthParams appends optional static query parameters to AuthURL.
	ExtraAuthParams map[string]string
	// HTTPClient performs outbound token and userinfo requests; defaults to a
	// client with a finite timeout (DefaultOAuth2HTTPTimeout) when nil.
	HTTPClient *http.Client
	// ProfileParser optionally overrides how token and userinfo response bytes
	// are normalized into an *OAuth2Profile.
	ProfileParser func(tokenResp, userInfoBody []byte) (*OAuth2Profile, error)
}

// GoogleOAuth2Provider returns an OAuth2Provider preconfigured for Google OIDC login.
func GoogleOAuth2Provider(clientID, clientSecret, redirectURL string) OAuth2Provider {
	return OAuth2Provider{ //nolint:gosec // TokenURL is Google's public OAuth2 endpoint, not a credential
		Name:          "google",
		ClientID:      clientID,
		ClientSecret:  clientSecret,
		AuthURL:       "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:      "https://oauth2.googleapis.com/token",
		UserInfoURL:   "https://openidconnect.googleapis.com/v1/userinfo",
		Scopes:        []string{"openid", "email", "profile"},
		RedirectURL:   redirectURL,
		ProfileParser: parseGoogleProfile,
	}
}

// GitHubOAuth2Provider returns an OAuth2Provider preconfigured for GitHub OAuth2 login.
func GitHubOAuth2Provider(clientID, clientSecret, redirectURL string) OAuth2Provider {
	return OAuth2Provider{ //nolint:gosec // TokenURL is GitHub's public OAuth2 endpoint, not a credential
		Name:          "github",
		ClientID:      clientID,
		ClientSecret:  clientSecret,
		AuthURL:       "https://github.com/login/oauth/authorize",
		TokenURL:      "https://github.com/login/oauth/access_token",
		UserInfoURL:   githubDefaultUserURL,
		EmailsURL:     githubDefaultEmailsURL,
		Scopes:        []string{"read:user", "user:email"},
		RedirectURL:   redirectURL,
		ProfileParser: parseGitHubProfile,
	}
}

// DiscordOAuth2Provider returns an OAuth2Provider preconfigured for Discord OAuth2 login.
func DiscordOAuth2Provider(clientID, clientSecret, redirectURL string) OAuth2Provider {
	return OAuth2Provider{ //nolint:gosec // TokenURL is Discord's public OAuth2 endpoint, not a credential
		Name:          "discord",
		ClientID:      clientID,
		ClientSecret:  clientSecret,
		AuthURL:       "https://discord.com/oauth2/authorize",
		TokenURL:      "https://discord.com/api/oauth2/token",
		UserInfoURL:   "https://discord.com/api/users/@me",
		Scopes:        []string{"identify", "email"},
		RedirectURL:   redirectURL,
		ProfileParser: parseDiscordProfile,
	}
}

// OIDCProviderConfig configures a generic OpenID Connect provider.
type OIDCProviderConfig struct {
	// Name identifies the provider; "oidc" when empty.
	Name         string
	ClientID     string
	ClientSecret string
	// Issuer is used by DiscoverOIDCProvider to fetch /.well-known/openid-configuration.
	Issuer      string
	AuthURL     string
	TokenURL    string
	UserInfoURL string
	RedirectURL string
	// Scopes defaults to ["openid", "profile", "email"] when empty.
	Scopes        []string
	HTTPClient    *http.Client
	ProfileParser func(tokenResp, userInfoBody []byte) (*OAuth2Profile, error)
}

// GenericOIDCProvider returns an OAuth2Provider configured for a standard OIDC provider.
func GenericOIDCProvider(cfg OIDCProviderConfig) OAuth2Provider {
	name := cfg.Name
	if name == "" {
		name = "oidc"
	}
	scopes := slices.Clone(cfg.Scopes)
	if len(scopes) == 0 {
		scopes = []string{"openid", "profile", "email"}
	}
	parser := cfg.ProfileParser
	if parser == nil {
		parser = func(tokenResp, userInfoBody []byte) (*OAuth2Profile, error) {
			return parseOIDCProfile(name, tokenResp, userInfoBody)
		}
	}
	return OAuth2Provider{
		Name:          name,
		ClientID:      cfg.ClientID,
		Issuer:        strings.TrimRight(strings.TrimSpace(cfg.Issuer), "/"),
		ClientSecret:  cfg.ClientSecret,
		AuthURL:       cfg.AuthURL,
		TokenURL:      cfg.TokenURL,
		UserInfoURL:   cfg.UserInfoURL,
		Scopes:        scopes,
		RedirectURL:   cfg.RedirectURL,
		HTTPClient:    cfg.HTTPClient,
		ProfileParser: parser,
	}
}

// DiscoverOIDCProvider fetches the OIDC discovery document at
// <Issuer>/.well-known/openid-configuration and returns a GenericOIDCProvider.
func DiscoverOIDCProvider(ctx context.Context, cfg OIDCProviderConfig) (OAuth2Provider, error) {
	issuer := strings.TrimRight(strings.TrimSpace(cfg.Issuer), "/")
	u, err := validateEndpointURL(issuer)
	if err != nil {
		return OAuth2Provider{}, fmt.Errorf("%w: invalid OIDC issuer %q: %w", ErrInvalidOAuth2Provider, cfg.Issuer, err)
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: DefaultOAuth2HTTPTimeout}
	}
	discURL := u.String() + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discURL, nil)
	if err != nil {
		return OAuth2Provider{}, fmt.Errorf("%w: build OIDC discovery request: %w", ErrInvalidOAuth2Provider, err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return OAuth2Provider{}, fmt.Errorf("%w: OIDC discovery failed: %w", ErrInvalidOAuth2Provider, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, oauth2MaxResponseBytes))
	if err != nil {
		return OAuth2Provider{}, fmt.Errorf("%w: read OIDC discovery response: %w", ErrInvalidOAuth2Provider, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return OAuth2Provider{}, fmt.Errorf("%w: OIDC discovery returned HTTP %d", ErrInvalidOAuth2Provider, resp.StatusCode)
	}
	var doc struct {
		Issuer                string `json:"issuer"`
		AuthorizationEndpoint string `json:"authorization_endpoint"`
		TokenEndpoint         string `json:"token_endpoint"`
		UserinfoEndpoint      string `json:"userinfo_endpoint"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return OAuth2Provider{}, fmt.Errorf("%w: invalid OIDC discovery JSON: %w", ErrInvalidOAuth2Provider, err)
	}
	if strings.TrimRight(doc.Issuer, "/") != issuer {
		return OAuth2Provider{}, fmt.Errorf("%w: OIDC discovery issuer %q does not match %q", ErrInvalidOAuth2Provider, doc.Issuer, issuer)
	}
	cfg.Issuer = issuer
	if cfg.AuthURL == "" {
		cfg.AuthURL = doc.AuthorizationEndpoint
	}
	if cfg.TokenURL == "" {
		cfg.TokenURL = doc.TokenEndpoint
	}
	if cfg.UserInfoURL == "" {
		cfg.UserInfoURL = doc.UserinfoEndpoint
	}
	return GenericOIDCProvider(cfg), nil
}

// OAuth2StateStore tracks single-use OAuth2 state nonces to prevent callback
// replay across requests (and across instances when backed by shared storage).
// Consume records state for ttl and reports true only if state was unused.
type OAuth2StateStore interface {
	Consume(ctx context.Context, state string, ttl time.Duration) (bool, error)
}

type memoryOAuth2StateStore struct {
	now  func() time.Time
	mu   sync.Mutex
	used map[string]int64
}

func (s *memoryOAuth2StateStore) Consume(_ context.Context, state string, ttl time.Duration) (bool, error) {
	now := s.now().UTC().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, exp := range s.used {
		if now > exp {
			delete(s.used, k)
		}
	}
	if _, seen := s.used[state]; seen {
		return false, nil
	}
	ttlSec := max(int64(ttl.Seconds()), 1)
	s.used[state] = now + ttlSec
	return true, nil
}

// OAuth2ClientConfig configures an OAuth2Client.
type OAuth2ClientConfig struct {
	// Providers registers the configured OAuth2 providers.
	Providers []OAuth2Provider
	// Linker resolves or creates local users from verified OAuth2 profiles.
	// When nil, successful callbacks return the normalized *OAuth2Profile as
	// Result.Data().
	Linker AccountLinker
	// SigningSecret is the HMAC-SHA256 key used to authenticate state cookies.
	// Falls back to utility.Salt() when empty.
	SigningSecret string
	// StateCookieName overrides the state cookie name; DefaultOAuth2StateCookieName when empty.
	StateCookieName string
	// StateCookiePath overrides the state cookie path; "/" when empty.
	StateCookiePath string
	// StateCookieDomain sets the state cookie Domain attribute.
	StateCookieDomain string
	// StateTTL sets how long the state cookie stays valid; DefaultOAuth2StateTTL when <= 0.
	StateTTL time.Duration
	// CookieSecure forces the Secure flag on the state cookie even on non-HTTPS requests.
	CookieSecure bool
	// RedirectQueryParam names the query parameter read by BeginAuth for an optional
	// safe local post-login redirect; "redirect" when empty.
	RedirectQueryParam string
	// HTTPClient overrides the default finite-timeout client for providers whose
	// HTTPClient field is nil.
	HTTPClient *http.Client
	// Now overrides the clock for state issuance and expiry checks; time.Now when nil.
	Now func() time.Time
	// StateStore optionally overrides the single-use state replay store;
	// defaults to an in-memory map bounded by StateTTL when nil.
	StateStore OAuth2StateStore
}

// OAuth2CallbackResult holds the outcome of HandleCallback, embedding *Result so
// callers can pass Result.Data() directly to Service.PersistIdentity while also
// inspecting the normalized Profile and sanitized local Redirect target.
type OAuth2CallbackResult struct {
	*Result
	Profile  *OAuth2Profile
	Provider string
	Redirect string
}

// OAuth2Client handles OAuth2 Authorization Code + PKCE (S256) flows across one
// or more configured providers.
type OAuth2Client struct {
	config     OAuth2ClientConfig
	mu         sync.RWMutex
	providers  map[string]OAuth2Provider
	stateStore OAuth2StateStore
}

// NewOAuth2Client validates config and constructs an OAuth2Client.
func NewOAuth2Client(config OAuth2ClientConfig) (*OAuth2Client, error) {
	if config.StateCookieName == "" {
		config.StateCookieName = DefaultOAuth2StateCookieName
	}
	if config.StateCookiePath == "" {
		config.StateCookiePath = "/"
	}
	if config.StateTTL <= 0 {
		config.StateTTL = DefaultOAuth2StateTTL
	}
	if config.RedirectQueryParam == "" {
		config.RedirectQueryParam = "redirect"
	}
	if config.HTTPClient == nil {
		config.HTTPClient = &http.Client{Timeout: DefaultOAuth2HTTPTimeout}
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	stateStore := config.StateStore
	if stateStore == nil {
		stateStore = &memoryOAuth2StateStore{
			now:  config.Now,
			used: map[string]int64{},
		}
	}
	c := &OAuth2Client{
		config:     config,
		providers:  make(map[string]OAuth2Provider, len(config.Providers)),
		stateStore: stateStore,
	}
	for _, p := range config.Providers {
		if err := c.AddProvider(p); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// AddProvider validates and registers an OAuth2Provider by Name.
func (c *OAuth2Client) AddProvider(p OAuth2Provider) error {
	if err := validateProvider(p); err != nil {
		return err
	}
	cp := p
	cp.Scopes = slices.Clone(p.Scopes)
	cp.ExtraAuthParams = maps.Clone(p.ExtraAuthParams)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.providers[cp.Name] = cp
	return nil
}

// Provider returns the named provider configuration, if registered.
func (c *OAuth2Client) Provider(name string) (OAuth2Provider, bool) {
	c.mu.RLock()
	p, ok := c.providers[name]
	c.mu.RUnlock()
	if !ok {
		return OAuth2Provider{}, false
	}
	p.Scopes = slices.Clone(p.Scopes)
	p.ExtraAuthParams = maps.Clone(p.ExtraAuthParams)
	return p, true
}

// Providers returns the registered provider names in sorted order.
func (c *OAuth2Client) Providers() []string {
	c.mu.RLock()
	names := slices.Sorted(maps.Keys(c.providers))
	c.mu.RUnlock()
	return names
}

type oauth2StatePayload struct {
	State        string `json:"state"`
	Nonce        string `json:"nonce"`
	CodeVerifier string `json:"code_verifier"`
	Provider     string `json:"provider"`
	IssuedAt     int64  `json:"issued_at"`
	Redirect     string `json:"redirect,omitempty"`
}

// AuthorizeURL generates a PKCE S256 authorization URL and a signed, HttpOnly,
// SameSite=Lax state cookie for providerName without writing to a Response.
func (c *OAuth2Client) AuthorizeURL(req *cakehttp.ServerRequest, providerName string, redirect ...string) (string, *http.Cookie, error) {
	p, ok := c.Provider(providerName)
	if !ok {
		return "", nil, fmt.Errorf("%w: %q", ErrUnknownOAuth2Provider, providerName)
	}
	redirectURL, err := resolveProviderRedirectURL(p)
	if err != nil {
		return "", nil, err
	}
	key, err := c.signingKey()
	if err != nil {
		return "", nil, err
	}

	state, err := randomBase64URL(32)
	if err != nil {
		return "", nil, err
	}
	nonce, err := randomBase64URL(32)
	if err != nil {
		return "", nil, err
	}
	codeVerifier, err := randomBase64URL(48)
	if err != nil {
		return "", nil, err
	}

	rawRedirect := ""
	if len(redirect) > 0 && redirect[0] != "" {
		rawRedirect = redirect[0]
	} else if req != nil && c.config.RedirectQueryParam != "" {
		rawRedirect = req.Query().Get(c.config.RedirectQueryParam)
	}
	safeRedirect := sanitizeLocalRedirect(rawRedirect)

	now := c.config.Now().UTC()
	payload := oauth2StatePayload{
		State:        state,
		Nonce:        nonce,
		CodeVerifier: codeVerifier,
		Provider:     p.Name,
		IssuedAt:     now.Unix(),
		Redirect:     safeRedirect,
	}
	cookieVal, err := signStatePayload(payload, key)
	if err != nil {
		return "", nil, err
	}

	authURL, err := buildAuthorizationURL(p, redirectURL, state, nonce, pkceChallengeS256(codeVerifier))
	if err != nil {
		return "", nil, err
	}
	cookie := c.buildStateCookie(cookieVal, now.Add(c.config.StateTTL), int(c.config.StateTTL.Seconds()), c.isCookieSecure(req, redirectURL))
	return authURL, cookie, nil
}

// BeginAuth initiates an OAuth2 Authorization Code + PKCE flow for providerName,
// writes the signed state cookie onto resp, and returns the provider authorization URL.
func (c *OAuth2Client) BeginAuth(req *cakehttp.ServerRequest, resp *cakehttp.Response, providerName string, redirect ...string) (string, error) {
	if req == nil || resp == nil {
		return "", ErrInvalidOAuth2Request
	}
	authURL, cookie, err := c.AuthorizeURL(req, providerName, redirect...)
	if err != nil {
		return "", err
	}
	if err := resp.SetCookie(cookie); err != nil {
		return "", err
	}
	return authURL, nil
}

// ClearStateCookie writes an expired state cookie onto resp to invalidate any
// existing OAuth2 state cookie in the browser.
func (c *OAuth2Client) ClearStateCookie(req *cakehttp.ServerRequest, resp *cakehttp.Response, providerName ...string) error {
	if resp == nil {
		return nil
	}
	resolvedProvider := ""
	if len(providerName) > 0 && providerName[0] != "" {
		resolvedProvider = providerName[0]
	} else if req != nil {
		if rawCookie, ok := req.Cookie(c.config.StateCookieName); ok && rawCookie != "" {
			if key, err := c.signingKey(); err == nil {
				if payload, err := verifyStatePayload(rawCookie, key); err == nil {
					resolvedProvider = payload.Provider
				}
			}
		}
	}
	redirectURL := ""
	if resolvedProvider != "" {
		if p, ok := c.Provider(resolvedProvider); ok {
			redirectURL, _ = resolveProviderRedirectURL(p)
		}
	}
	cookie := c.buildStateCookie("", time.Unix(1, 0).UTC(), -1, c.isCookieSecure(req, redirectURL))
	return resp.SetCookie(cookie)
}

// HandleCallback validates the signed state cookie and CSRF state, clears the
// state cookie on resp immediately to prevent replay, exchanges the authorization
// code with PKCE code_verifier, fetches and normalizes the provider profile, and
// resolves/links the local user via AccountLinker.
func (c *OAuth2Client) HandleCallback(ctx context.Context, req *cakehttp.ServerRequest, resp *cakehttp.Response, expectedProvider ...string) (*OAuth2CallbackResult, error) {
	if req == nil {
		return nil, ErrInvalidOAuth2Request
	}
	expected := resolveExpectedProvider(req, expectedProvider...)
	if resp != nil {
		if err := c.ClearStateCookie(req, resp, expected); err != nil {
			return nil, err
		}
	}
	return c.executeCallback(ctx, req, expected)
}

func (c *OAuth2Client) executeCallback(ctx context.Context, req *cakehttp.ServerRequest, expectedProvider string) (*OAuth2CallbackResult, error) {
	payload, provider, err := c.validateCallbackState(ctx, req, expectedProvider)
	if err != nil {
		return nil, err
	}
	query := req.Query()
	if errCode := query.Get("error"); errCode != "" {
		return nil, &OAuth2Error{
			Code:        errCode,
			Description: query.Get("error_description"),
			URI:         query.Get("error_uri"),
			Cause:       ErrOAuth2TokenExchange,
		}
	}
	code := query.Get("code")
	if code == "" {
		return nil, ErrMissingOAuth2Code
	}
	redirectURL, err := resolveProviderRedirectURL(provider)
	if err != nil {
		return nil, err
	}

	tokenRaw, tokenData, err := c.exchangeCode(ctx, provider, code, redirectURL, payload.CodeVerifier)
	if err != nil {
		return nil, err
	}

	var idTokenClaims map[string]any
	if tokenData.IDToken != "" {
		idTokenClaims, err = parseUnverifiedJWTClaims(tokenData.IDToken)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid id_token: %w", ErrOAuth2TokenExchange, err)
		}
		if err := validateIDTokenClaims(idTokenClaims, provider, payload.Nonce, c.config.Now()); err != nil {
			return nil, err
		}
	}

	var userInfoBody []byte
	if provider.UserInfoURL != "" {
		userInfoBody, err = c.fetchUserInfo(ctx, provider, tokenData.AccessToken)
		if err != nil {
			return nil, err
		}
	}

	profile, err := c.normalizeProfile(ctx, provider, tokenData.AccessToken, tokenRaw, userInfoBody, idTokenClaims)
	if err != nil {
		return nil, err
	}

	safeRedirect := sanitizeLocalRedirect(payload.Redirect)
	if c.config.Linker == nil {
		res := NewResult(profile, StatusSuccess).
			withMeta(oauth2MetaProfileKey, profile).
			withMeta(oauth2MetaRedirectKey, safeRedirect)
		return &OAuth2CallbackResult{
			Result:   res,
			Profile:  profile,
			Provider: provider.Name,
			Redirect: safeRedirect,
		}, nil
	}

	user, err := c.config.Linker.LinkOrCreateUser(ctx, profile)
	if err != nil {
		return nil, err
	}
	if isEmpty(user) {
		res := NewResult(nil, StatusFailureIdentityNotFound).
			withMeta(oauth2MetaProfileKey, profile).
			withMeta(oauth2MetaRedirectKey, safeRedirect)
		return &OAuth2CallbackResult{
			Result:   res,
			Profile:  profile,
			Provider: provider.Name,
			Redirect: safeRedirect,
		}, nil
	}

	res := NewResult(user, StatusSuccess).
		withMeta(oauth2MetaProfileKey, profile).
		withMeta(oauth2MetaRedirectKey, safeRedirect)
	return &OAuth2CallbackResult{
		Result:   res,
		Profile:  profile,
		Provider: provider.Name,
		Redirect: safeRedirect,
	}, nil
}

func (c *OAuth2Client) validateCallbackState(ctx context.Context, req *cakehttp.ServerRequest, expectedProvider string) (oauth2StatePayload, OAuth2Provider, error) {
	rawCookie, ok := req.Cookie(c.config.StateCookieName)
	if !ok || rawCookie == "" {
		return oauth2StatePayload{}, OAuth2Provider{}, ErrMissingOAuth2State
	}
	key, err := c.signingKey()
	if err != nil {
		return oauth2StatePayload{}, OAuth2Provider{}, err
	}
	payload, err := verifyStatePayload(rawCookie, key)
	if err != nil {
		return oauth2StatePayload{}, OAuth2Provider{}, err
	}

	now := c.config.Now().UTC().Unix()
	ttlSec := int64(c.config.StateTTL.Seconds())
	if payload.IssuedAt <= 0 || payload.IssuedAt > now+60 || now-payload.IssuedAt > ttlSec {
		return oauth2StatePayload{}, OAuth2Provider{}, ErrExpiredOAuth2State
	}

	provider, ok := c.Provider(payload.Provider)
	if !ok {
		return oauth2StatePayload{}, OAuth2Provider{}, fmt.Errorf("%w: %q", ErrUnknownOAuth2Provider, payload.Provider)
	}
	if expectedProvider != "" && subtle.ConstantTimeCompare([]byte(payload.Provider), []byte(expectedProvider)) != 1 {
		return oauth2StatePayload{}, OAuth2Provider{}, fmt.Errorf("%w: got %q, want %q", ErrOAuth2ProviderMismatch, payload.Provider, expectedProvider)
	}
	if expectedProvider == "" && c.pathBelongsToOtherProvider(req.Path(), payload.Provider) {
		return oauth2StatePayload{}, OAuth2Provider{}, fmt.Errorf("%w: callback path %q does not match provider %q", ErrOAuth2ProviderMismatch, req.Path(), payload.Provider)
	}

	queryState := req.Query().Get("state")
	if queryState == "" {
		return oauth2StatePayload{}, OAuth2Provider{}, ErrMissingOAuth2State
	}
	if subtle.ConstantTimeCompare([]byte(payload.State), []byte(queryState)) != 1 {
		return oauth2StatePayload{}, OAuth2Provider{}, ErrOAuth2StateMismatch
	}
	remainingSec := max(payload.IssuedAt+ttlSec-now, 1)
	consumed, err := c.stateStore.Consume(ctx, payload.State, time.Duration(remainingSec)*time.Second)
	if err != nil {
		return oauth2StatePayload{}, OAuth2Provider{}, err
	}
	if !consumed {
		return oauth2StatePayload{}, OAuth2Provider{}, ErrOAuth2StateReused
	}
	return payload, provider, nil
}

func (c *OAuth2Client) pathBelongsToOtherProvider(reqPath, cookieProvider string) bool {
	if reqPath == "" {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	matchedCookieProvider := false
	matchedOther := false
	for name, p := range c.providers {
		rURL, err := resolveProviderRedirectURL(p)
		if err != nil {
			continue
		}
		parsed, err := url.Parse(rURL)
		if err != nil || parsed.Path == "" {
			continue
		}
		if parsed.Path == reqPath {
			if name == cookieProvider {
				matchedCookieProvider = true
			} else {
				matchedOther = true
			}
		}
	}
	return matchedOther && !matchedCookieProvider
}

type oauth2TokenResponse struct {
	AccessToken      string `json:"access_token"`
	TokenType        string `json:"token_type"`
	IDToken          string `json:"id_token"`
	RefreshToken     string `json:"refresh_token"`
	Scope            string `json:"scope"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
	ErrorURI         string `json:"error_uri"`
}

func (c *OAuth2Client) httpClientFor(p OAuth2Provider) *http.Client {
	if p.HTTPClient != nil {
		return p.HTTPClient
	}
	return c.config.HTTPClient
}

func (c *OAuth2Client) exchangeCode(ctx context.Context, p OAuth2Provider, code, redirectURL, codeVerifier string) ([]byte, oauth2TokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURL)
	form.Set("client_id", p.ClientID)
	form.Set("code_verifier", codeVerifier)
	if p.ClientSecret != "" {
		form.Set("client_secret", p.ClientSecret)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, oauth2TokenResponse{}, fmt.Errorf("%w: build token request: %w", ErrOAuth2TokenExchange, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClientFor(p).Do(req)
	if err != nil {
		return nil, oauth2TokenResponse{}, fmt.Errorf("%w: %w", ErrOAuth2TokenExchange, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, oauth2MaxResponseBytes))
	if err != nil {
		return nil, oauth2TokenResponse{}, fmt.Errorf("%w: read token response: %w", ErrOAuth2TokenExchange, err)
	}

	tok := parseTokenResponseBody(body, resp.Header.Get("Content-Type"))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || tok.Error != "" {
		return nil, oauth2TokenResponse{}, &OAuth2Error{
			Code:        tok.Error,
			Description: tok.ErrorDescription,
			URI:         tok.ErrorURI,
			StatusCode:  resp.StatusCode,
			Cause:       ErrOAuth2TokenExchange,
		}
	}
	if tok.AccessToken == "" && (tok.IDToken == "" || p.UserInfoURL != "") {
		return nil, oauth2TokenResponse{}, fmt.Errorf("%w: access_token missing in token response", ErrOAuth2TokenExchange)
	}
	return body, tok, nil
}

func parseTokenResponseBody(body []byte, contentType string) oauth2TokenResponse {
	var tok oauth2TokenResponse
	trimmed := bytes.TrimSpace(body)
	if strings.HasPrefix(string(trimmed), "{") {
		if err := json.Unmarshal(trimmed, &tok); err == nil {
			return tok
		}
	}
	if strings.Contains(strings.ToLower(contentType), "application/x-www-form-urlencoded") || bytes.Contains(trimmed, []byte("=")) {
		vals, err := url.ParseQuery(string(trimmed))
		if err == nil {
			tok.AccessToken = vals.Get("access_token")
			tok.TokenType = vals.Get("token_type")
			tok.IDToken = vals.Get("id_token")
			tok.RefreshToken = vals.Get("refresh_token")
			tok.Scope = vals.Get("scope")
			tok.Error = vals.Get("error")
			tok.ErrorDescription = vals.Get("error_description")
			tok.ErrorURI = vals.Get("error_uri")
			return tok
		}
	}
	_ = json.Unmarshal(trimmed, &tok)
	return tok
}

func (c *OAuth2Client) fetchUserInfo(ctx context.Context, p OAuth2Provider, accessToken string) ([]byte, error) {
	return c.fetchBearerJSON(ctx, p, p.UserInfoURL, accessToken, "application/json", ErrOAuth2UserInfo)
}

func (c *OAuth2Client) fetchBearerJSON(ctx context.Context, p OAuth2Provider, targetURL, accessToken, accept string, sentinel error) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %w", sentinel, err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("User-Agent", "gocake-oauth2/1.0")

	resp, err := c.httpClientFor(p).Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", sentinel, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, oauth2MaxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: read response: %w", sentinel, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: HTTP %d", sentinel, resp.StatusCode)
	}
	return body, nil
}

func (c *OAuth2Client) normalizeProfile(ctx context.Context, p OAuth2Provider, accessToken string, tokenRaw, userInfoBody []byte, idTokenClaims map[string]any) (*OAuth2Profile, error) {
	var profile *OAuth2Profile
	var err error
	if p.ProfileParser != nil {
		profile, err = p.ProfileParser(tokenRaw, userInfoBody)
	} else {
		profile, err = parseOIDCProfile(p.Name, tokenRaw, userInfoBody)
	}
	if err != nil {
		return nil, err
	}
	if profile == nil {
		return nil, ErrInvalidOAuth2Profile
	}
	if profile.Provider == "" {
		profile.Provider = p.Name
	}

	if sub, ok := idTokenClaims["sub"].(string); ok && sub != "" && profile.ProviderUserID != "" && sub != profile.ProviderUserID {
		return nil, ErrOAuth2SubjectMismatch
	}

	if shouldFetchProviderEmails(p, profile) {
		emailsBody, err := c.fetchBearerJSON(ctx, p, p.EmailsURL, accessToken, "application/vnd.github+json, application/json", ErrOAuth2UserInfo)
		if err != nil {
			return nil, err
		}
		if err := applyGitHubEmails(profile, emailsBody); err != nil {
			return nil, err
		}
	}

	if profile.ProviderUserID == "" {
		return nil, ErrInvalidOAuth2Profile
	}
	return profile, nil
}

func shouldFetchProviderEmails(p OAuth2Provider, profile *OAuth2Profile) bool {
	if p.EmailsURL == "" {
		return false
	}
	// Never contact github.com if UserInfoURL was pointed at a custom/mock host
	// while EmailsURL was left at the default GitHub endpoint.
	if p.EmailsURL == githubDefaultEmailsURL && p.UserInfoURL != githubDefaultUserURL {
		return false
	}
	return profile.Email == "" || !profile.EmailVerified
}

type githubEmailEntry struct {
	Email      string `json:"email"`
	Primary    bool   `json:"primary"`
	Verified   bool   `json:"verified"`
	Visibility string `json:"visibility,omitempty"`
}

func applyGitHubEmails(profile *OAuth2Profile, body []byte) error {
	var entries []githubEmailEntry
	if err := json.Unmarshal(body, &entries); err != nil {
		return fmt.Errorf("%w: invalid GitHub emails response: %w", ErrOAuth2UserInfo, err)
	}
	if profile.Raw != nil {
		var rawList []any
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		if err := dec.Decode(&rawList); err == nil {
			profile.Raw["emails"] = rawList
		}
	}
	if len(entries) == 0 {
		return nil
	}
	best := entries[0]
	bestScore := -1
	for _, e := range entries {
		if e.Email == "" {
			continue
		}
		score := 0
		if e.Verified {
			score += 8
		}
		if e.Primary {
			score += 4
		}
		if !isGitHubNoReplyEmail(e.Email) {
			score += 2
		}
		if strings.EqualFold(e.Email, profile.Email) {
			score += 1
		}
		if score > bestScore {
			best = e
			bestScore = score
		}
	}
	if best.Email != "" && bestScore >= 0 {
		profile.Email = best.Email
		profile.EmailVerified = best.Verified
	}
	return nil
}

func isGitHubNoReplyEmail(email string) bool {
	lower := strings.ToLower(strings.TrimSpace(email))
	return strings.HasSuffix(lower, "@users.noreply.github.com") || strings.HasSuffix(lower, "@noreply.github.com")
}

func (c *OAuth2Client) signingKey() ([]byte, error) {
	if c.config.SigningSecret != "" {
		return []byte(c.config.SigningSecret), nil
	}
	salt, err := utility.Salt()
	if err != nil || salt == "" {
		return nil, ErrMissingSigningSecret
	}
	return []byte(salt), nil
}

func (c *OAuth2Client) isCookieSecure(req *cakehttp.ServerRequest, redirectURL string) bool {
	if c.config.CookieSecure {
		return true
	}
	if req != nil && req.IsSecure() {
		return true
	}
	return strings.HasPrefix(strings.ToLower(redirectURL), "https://")
}

func (c *OAuth2Client) buildStateCookie(value string, expires time.Time, maxAge int, secure bool) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // Secure follows HTTPS request, https:// redirect URL, or CookieSecure config; HttpOnly and SameSite=Lax are enforced
		Name:     c.config.StateCookieName,
		Value:    value,
		Path:     c.config.StateCookiePath,
		Domain:   c.config.StateCookieDomain,
		Expires:  expires.UTC(),
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// OAuth2AuthenticatorConfig configures an OAuth2Authenticator.
type OAuth2AuthenticatorConfig struct {
	// Provider optionally pins this authenticator to a single registered provider
	// name (e.g. "google"). When empty, the provider is taken from the route
	// parameter "provider" or verified from the signed state cookie.
	Provider string
	// CallbackURL restricts Authenticate to matching request URLs (like
	// FormAuthenticatorConfig.LoginURL). When empty, Authenticate triggers on
	// requests carrying OAuth2 callback query parameters ("state" and "code" or "error").
	CallbackURL []string
	// URLChecker compares the request against CallbackURL; DefaultURLChecker when nil.
	URLChecker URLChecker
	// URLCheckOptions are passed to URLChecker.
	URLCheckOptions URLCheckOptions
	// Identifier is an optional Identifier returned by Identifier().
	Identifier Identifier
}

// OAuth2Authenticator implements authentication.Authenticator for OAuth2
// Authorization Code + PKCE callbacks inside authentication.Service and
// authentication.Middleware.
type OAuth2Authenticator struct {
	client *OAuth2Client
	config OAuth2AuthenticatorConfig
}

// NewOAuth2Authenticator returns an OAuth2Authenticator backed by client.
// A nil client panics, and so does an invalid CallbackURL pattern under UseRegex.
func NewOAuth2Authenticator(client *OAuth2Client, config OAuth2AuthenticatorConfig) *OAuth2Authenticator {
	if client == nil {
		panic("authentication: an OAuth2Authenticator needs a non-nil OAuth2Client")
	}
	if config.URLChecker == nil {
		config.URLChecker = DefaultURLChecker{}
	}
	if config.URLCheckOptions.UseRegex {
		mustCompileLoginURLs(config.CallbackURL)
	}
	return &OAuth2Authenticator{client: client, config: config}
}

// Identifier returns the configured optional Identifier, or nil.
func (a *OAuth2Authenticator) Identifier() Identifier { return a.config.Identifier }

// Client returns the underlying OAuth2Client.
func (a *OAuth2Authenticator) Client() *OAuth2Client { return a.client }

// Authenticate validates an incoming OAuth2 callback request, exchanges the
// code + PKCE code_verifier, fetches and normalizes the profile, and resolves/links
// the local user via AccountLinker.
func (a *OAuth2Authenticator) Authenticate(req *cakehttp.ServerRequest) (*Result, error) {
	if req == nil {
		return NewResult(nil, StatusFailureCredentialsMissing), nil
	}
	if len(a.config.CallbackURL) > 0 {
		if !a.config.URLChecker.Check(req, a.config.CallbackURL, a.config.URLCheckOptions) {
			return NewResult(nil, StatusFailureOther, fmt.Sprintf("Callback URL `%s` did not match `%s`.",
				requestURL(req, a.config.URLCheckOptions.CheckFullURL), strings.Join(a.config.CallbackURL, "` or `"))), nil
		}
	} else if !hasOAuth2CallbackParams(req) {
		return NewResult(nil, StatusFailureCredentialsMissing, "OAuth2 callback parameters not found"), nil
	}

	expected := resolveExpectedProvider(req, a.config.Provider)
	cbRes, err := a.client.executeCallback(req.Context(), req, expected)
	if err != nil {
		if isOAuth2CredentialFailure(err) {
			return NewResult(nil, StatusFailureCredentialsInvalid, err.Error()), nil
		}
		return nil, err
	}
	return cbRes.Result, nil
}

func (a *OAuth2Authenticator) shouldClearOAuth2State(req *cakehttp.ServerRequest) bool {
	if req == nil {
		return false
	}
	if _, ok := req.Cookie(a.client.config.StateCookieName); !ok {
		return false
	}
	if len(a.config.CallbackURL) > 0 {
		return a.config.URLChecker.Check(req, a.config.CallbackURL, a.config.URLCheckOptions)
	}
	return hasOAuth2CallbackParams(req)
}

func (a *OAuth2Authenticator) clearOAuth2StateCookie(req *cakehttp.ServerRequest, resp *cakehttp.Response) error {
	return a.client.ClearStateCookie(req, resp, resolveExpectedProvider(req, a.config.Provider))
}

func hasOAuth2CallbackParams(req *cakehttp.ServerRequest) bool {
	q := req.Query()
	return q.Get("state") != "" && (q.Get("code") != "" || q.Get("error") != "")
}

func isOAuth2CredentialFailure(err error) bool {
	return errors.Is(err, ErrMissingOAuth2State) ||
		errors.Is(err, ErrInvalidOAuth2State) ||
		errors.Is(err, ErrExpiredOAuth2State) ||
		errors.Is(err, ErrOAuth2StateMismatch) ||
		errors.Is(err, ErrOAuth2StateReused) ||
		errors.Is(err, ErrOAuth2ProviderMismatch) ||
		errors.Is(err, ErrMissingOAuth2Code) ||
		errors.Is(err, ErrOAuth2NonceMismatch) ||
		errors.Is(err, ErrOAuth2SubjectMismatch)
}

func resolveExpectedProvider(req *cakehttp.ServerRequest, explicit ...string) string {
	if len(explicit) > 0 && explicit[0] != "" {
		return explicit[0]
	}
	if req != nil {
		if p, ok := req.Param("provider").(string); ok && p != "" {
			return p
		}
	}
	return ""
}

func validateProvider(p OAuth2Provider) error {
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("%w: provider Name is required", ErrInvalidOAuth2Provider)
	}
	if strings.TrimSpace(p.ClientID) == "" {
		return fmt.Errorf("%w: provider %q ClientID is required", ErrInvalidOAuth2Provider, p.Name)
	}
	if _, err := validateEndpointURL(p.AuthURL); err != nil {
		return fmt.Errorf("%w: provider %q AuthURL: %w", ErrInvalidOAuth2Provider, p.Name, err)
	}
	if _, err := validateEndpointURL(p.TokenURL); err != nil {
		return fmt.Errorf("%w: provider %q TokenURL: %w", ErrInvalidOAuth2Provider, p.Name, err)
	}
	if p.UserInfoURL != "" {
		if _, err := validateEndpointURL(p.UserInfoURL); err != nil {
			return fmt.Errorf("%w: provider %q UserInfoURL: %w", ErrInvalidOAuth2Provider, p.Name, err)
		}
	} else if p.ProfileParser == nil {
		return fmt.Errorf("%w: provider %q needs UserInfoURL or ProfileParser", ErrInvalidOAuth2Provider, p.Name)
	}
	if p.EmailsURL != "" {
		if _, err := validateEndpointURL(p.EmailsURL); err != nil {
			return fmt.Errorf("%w: provider %q EmailsURL: %w", ErrInvalidOAuth2Provider, p.Name, err)
		}
	}
	return nil
}

func validateEndpointURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, errors.New("URL is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("want http(s) URL, got %q", raw)
	}
	return u, nil
}

func configuredFullBaseURL() (string, error) {
	base := strings.TrimSpace(routing.FullBaseURL())
	if base == "" {
		if v, ok := core.AppConfig().Read("App.fullBaseUrl").(string); ok {
			base = strings.TrimSpace(v)
		}
	}
	base = strings.TrimRight(base, "/")
	if base == "" {
		return "", nil
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%w: invalid App.fullBaseUrl %q", ErrInvalidRedirectURL, base)
	}
	return base, nil
}

func resolveProviderRedirectURL(p OAuth2Provider) (string, error) {
	raw := strings.TrimSpace(p.RedirectURL)
	if raw == "" {
		base, err := configuredFullBaseURL()
		if err != nil {
			return "", err
		}
		if base == "" {
			return "", ErrMissingRedirectURL
		}
		return base + "/auth/" + url.PathEscape(p.Name) + "/callback", nil
	}
	if strings.HasPrefix(raw, "/") {
		if strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, "\r\n\x00") {
			return "", ErrInvalidRedirectURL
		}
		base, err := configuredFullBaseURL()
		if err != nil {
			return "", err
		}
		if base == "" {
			return "", ErrMissingRedirectURL
		}
		return base + raw, nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" {
		return "", ErrInvalidRedirectURL
	}
	return raw, nil
}

func buildAuthorizationURL(p OAuth2Provider, redirectURL, state, nonce, codeChallenge string) (string, error) {
	u, err := url.Parse(p.AuthURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	for k, v := range p.ExtraAuthParams {
		switch k {
		case "response_type", "client_id", "redirect_uri", "state", "code_challenge", "code_challenge_method", "nonce", "scope":
			continue
		default:
			q.Set(k, v)
		}
	}
	q.Set("response_type", "code")
	q.Set("client_id", p.ClientID)
	q.Set("redirect_uri", redirectURL)
	if len(p.Scopes) > 0 {
		q.Set("scope", strings.Join(p.Scopes, " "))
	}
	q.Set("state", state)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	if slices.Contains(p.Scopes, "openid") {
		q.Set("nonce", nonce)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func randomBase64URL(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func pkceChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func signStatePayload(payload oauth2StatePayload, key []byte) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	mac := computeStateMAC(encoded, key)
	return encoded + "." + base64.RawURLEncoding.EncodeToString(mac), nil
}

func verifyStatePayload(cookieValue string, key []byte) (oauth2StatePayload, error) {
	encoded, sigB64, ok := strings.Cut(cookieValue, ".")
	if !ok || encoded == "" || sigB64 == "" || strings.Contains(sigB64, ".") {
		return oauth2StatePayload{}, ErrInvalidOAuth2State
	}
	gotMAC, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return oauth2StatePayload{}, ErrInvalidOAuth2State
	}
	expectedMAC := computeStateMAC(encoded, key)
	if !hmac.Equal(gotMAC, expectedMAC) {
		return oauth2StatePayload{}, ErrInvalidOAuth2State
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return oauth2StatePayload{}, ErrInvalidOAuth2State
	}
	var payload oauth2StatePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return oauth2StatePayload{}, ErrInvalidOAuth2State
	}
	if payload.State == "" || payload.Nonce == "" || payload.CodeVerifier == "" || payload.Provider == "" {
		return oauth2StatePayload{}, ErrInvalidOAuth2State
	}
	return payload, nil
}

func computeStateMAC(encoded string, key []byte) []byte {
	m := hmac.New(sha256.New, key)
	_, _ = m.Write([]byte(oauth2StateDomainSep))
	_, _ = m.Write([]byte(encoded))
	return m.Sum(nil)
}

func sanitizeLocalRedirect(value string) string {
	if value == "" {
		return ""
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 0x20 || value[i] == 0x7f {
			return ""
		}
	}
	normalized := strings.ReplaceAll(value, "\\", "/")
	if strings.HasPrefix(normalized, "//") {
		return ""
	}
	parsed, err := url.Parse(strings.ReplaceAll(normalized, "%", "%25"))
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.Opaque != "" || parsed.User != nil {
		return ""
	}
	path, query, _ := splitURL(normalized)
	if path == "" {
		path = "/"
	}
	if path[0] != '/' {
		path = "/" + path
	}
	if strings.HasPrefix(path, "//") {
		return ""
	}
	if query != "" {
		query = "?" + query
	}
	return path + query
}

const idTokenClockSkew = 60 * time.Second

func validateIDTokenClaims(claims map[string]any, p OAuth2Provider, expectedNonce string, now time.Time) error {
	hasOpenIDScope := slices.Contains(p.Scopes, "openid")
	rawNonce, hasNonce := claims["nonce"]
	if hasOpenIDScope || hasNonce {
		nonceStr, ok := rawNonce.(string)
		if !hasNonce || !ok || nonceStr == "" || expectedNonce == "" ||
			subtle.ConstantTimeCompare([]byte(nonceStr), []byte(expectedNonce)) != 1 {
			return ErrOAuth2NonceMismatch
		}
	}

	if expectedIss := strings.TrimRight(strings.TrimSpace(p.Issuer), "/"); expectedIss != "" {
		iss, ok := claims["iss"].(string)
		if !ok || strings.TrimRight(strings.TrimSpace(iss), "/") != expectedIss {
			return fmt.Errorf("%w: id_token issuer mismatch", ErrOAuth2TokenExchange)
		}
	}

	idTokenOnly := p.UserInfoURL == ""
	if rawAud, hasAud := claims["aud"]; hasAud {
		if !audContainsClientID(rawAud, p.ClientID) {
			return fmt.Errorf("%w: id_token audience mismatch", ErrOAuth2TokenExchange)
		}
	} else if idTokenOnly {
		return fmt.Errorf("%w: id_token missing aud claim", ErrOAuth2TokenExchange)
	}

	if rawExp, hasExp := claims["exp"]; hasExp {
		expTime, ok := parseJWTNumericDate(rawExp)
		if !ok {
			return fmt.Errorf("%w: id_token invalid exp claim", ErrOAuth2TokenExchange)
		}
		if now.After(expTime.Add(idTokenClockSkew)) {
			return fmt.Errorf("%w: id_token has expired", ErrOAuth2TokenExchange)
		}
	} else if idTokenOnly {
		return fmt.Errorf("%w: id_token missing exp claim", ErrOAuth2TokenExchange)
	}

	return nil
}

func audContainsClientID(rawAud any, clientID string) bool {
	if clientID == "" {
		return false
	}
	switch v := rawAud.(type) {
	case string:
		return v == clientID
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s == clientID {
				return true
			}
		}
	}
	return false
}

func parseJWTNumericDate(v any) (time.Time, bool) {
	switch x := v.(type) {
	case json.Number:
		if sec, err := x.Int64(); err == nil {
			if sec <= 0 {
				return time.Time{}, false
			}
			return time.Unix(sec, 0).UTC(), true
		}
		if f, err := x.Float64(); err == nil && f > 0 && f < 1e15 {
			sec := int64(f)
			nsec := int64((f - float64(sec)) * float64(time.Second))
			return time.Unix(sec, nsec).UTC(), true
		}
	case float64:
		if x > 0 && x < 1e15 {
			sec := int64(x)
			nsec := int64((x - float64(sec)) * float64(time.Second))
			return time.Unix(sec, nsec).UTC(), true
		}
	case int64:
		if x > 0 {
			return time.Unix(x, 0).UTC(), true
		}
	case int:
		if x > 0 {
			return time.Unix(int64(x), 0).UTC(), true
		}
	}
	return time.Time{}, false
}

func parseUnverifiedJWTClaims(tok string) (map[string]any, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || parts[1] == "" {
		return nil, errors.New("malformed JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	return decodeJSONMap(payload)
}

func decodeJSONMap(body []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	if m == nil {
		return map[string]any{}, nil
	}
	return m, nil
}

func jsonString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if v != "" {
				return v
			}
		case json.Number:
			if s := v.String(); s != "" {
				return s
			}
		}
	}
	return ""
}

func jsonBoolStrict(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if b, ok := m[k].(bool); ok {
			return b
		}
	}
	return false
}

func parseGoogleProfile(_, userInfoBody []byte) (*OAuth2Profile, error) {
	raw, err := decodeJSONMap(userInfoBody)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid Google userinfo JSON: %w", ErrOAuth2UserInfo, err)
	}
	name := jsonString(raw, "name")
	if name == "" {
		name = strings.TrimSpace(jsonString(raw, "given_name") + " " + jsonString(raw, "family_name"))
	}
	return &OAuth2Profile{
		Provider:       "google",
		ProviderUserID: jsonString(raw, "sub", "id"),
		Email:          jsonString(raw, "email"),
		EmailVerified:  jsonBoolStrict(raw, "email_verified", "verified_email"),
		Name:           name,
		AvatarURL:      jsonString(raw, "picture"),
		Raw:            raw,
	}, nil
}

func parseGitHubProfile(_, userInfoBody []byte) (*OAuth2Profile, error) {
	raw, err := decodeJSONMap(userInfoBody)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid GitHub userinfo JSON: %w", ErrOAuth2UserInfo, err)
	}
	return &OAuth2Profile{
		Provider:       "github",
		ProviderUserID: jsonString(raw, "id"),
		Email:          jsonString(raw, "email"),
		EmailVerified:  jsonBoolStrict(raw, "email_verified"),
		Name:           jsonString(raw, "name", "login"),
		AvatarURL:      jsonString(raw, "avatar_url", "picture"),
		Raw:            raw,
	}, nil
}

func parseDiscordProfile(_, userInfoBody []byte) (*OAuth2Profile, error) {
	raw, err := decodeJSONMap(userInfoBody)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid Discord userinfo JSON: %w", ErrOAuth2UserInfo, err)
	}
	userID := jsonString(raw, "id")
	avatar := jsonString(raw, "avatar_url", "picture")
	if avatar == "" {
		if hash := jsonString(raw, "avatar"); hash != "" {
			if strings.HasPrefix(hash, "http://") || strings.HasPrefix(hash, "https://") {
				avatar = hash
			} else if userID != "" {
				ext := "png"
				if strings.HasPrefix(hash, "a_") {
					ext = "gif"
				}
				avatar = fmt.Sprintf("https://cdn.discordapp.com/avatars/%s/%s.%s", url.PathEscape(userID), url.PathEscape(hash), ext)
			}
		}
	}
	return &OAuth2Profile{
		Provider:       "discord",
		ProviderUserID: userID,
		Email:          jsonString(raw, "email"),
		EmailVerified:  jsonBoolStrict(raw, "verified", "email_verified"),
		Name:           jsonString(raw, "global_name", "username", "name"),
		AvatarURL:      avatar,
		Raw:            raw,
	}, nil
}

func parseOIDCProfile(providerName string, tokenResp, userInfoBody []byte) (*OAuth2Profile, error) {
	var raw map[string]any
	var err error
	if len(bytes.TrimSpace(userInfoBody)) > 0 {
		raw, err = decodeJSONMap(userInfoBody)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid OIDC userinfo JSON: %w", ErrOAuth2UserInfo, err)
		}
	} else {
		tok := parseTokenResponseBody(tokenResp, "application/json")
		if tok.IDToken == "" {
			return nil, fmt.Errorf("%w: empty userinfo and id_token", ErrOAuth2UserInfo)
		}
		raw, err = parseUnverifiedJWTClaims(tok.IDToken)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid OIDC id_token claims: %w", ErrOAuth2UserInfo, err)
		}
	}
	name := jsonString(raw, "name", "preferred_username")
	if name == "" {
		name = strings.TrimSpace(jsonString(raw, "given_name") + " " + jsonString(raw, "family_name"))
	}
	return &OAuth2Profile{
		Provider:       providerName,
		ProviderUserID: jsonString(raw, "sub", "id"),
		Email:          jsonString(raw, "email"),
		EmailVerified:  jsonBoolStrict(raw, "email_verified"),
		Name:           name,
		AvatarURL:      jsonString(raw, "picture", "avatar_url"),
		Raw:            raw,
	}, nil
}
