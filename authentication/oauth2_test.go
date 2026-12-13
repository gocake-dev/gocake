package authentication_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
)

const oauthTestSecret = "oauth2-test-signing-secret-0123456789abcdef"

type oauthTestUser struct {
	orm.Entity
	ID       int    `json:"id" orm:"id"`
	Email    string `json:"email" orm:"email"`
	Name     string `json:"name" orm:"name"`
	Password string `json:"-" orm:"password"`
}

type mockOAuth2CodeRecord struct {
	CodeChallenge       string
	CodeChallengeMethod string
	Nonce               string
	RedirectURI         string
	ClientID            string
}

type mockOAuth2Server struct {
	srv                *httptest.Server
	mu                 sync.Mutex
	codes              map[string]mockOAuth2CodeRecord
	tokens             map[string]string
	formEncodedToken   bool
	issueIDToken       bool
	omitTokenNonce     bool
	overrideTokenNonce string
	overrideTokenSub   string
	overrideTokenAud   any
	omitTokenAud       bool
	overrideTokenExp   *int64
	omitTokenExp       bool
	overrideTokenIss   string
	omitTokenIss       bool
	userInfoStatus     int
	userInfoBody       string
	emailsStatus       int
	emailsBody         string
	rejectPKCE         bool
	tokenRequests      int
	userInfoRequests   int
	emailsRequests     int
}

func newMockOAuth2Server(t *testing.T) *mockOAuth2Server {
	t.Helper()
	m := &mockOAuth2Server{
		codes:          map[string]mockOAuth2CodeRecord{},
		tokens:         map[string]string{},
		userInfoStatus: http.StatusOK,
		emailsStatus:   http.StatusOK,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		code := "code-" + q.Get("state")
		m.mu.Lock()
		m.codes[code] = mockOAuth2CodeRecord{
			CodeChallenge:       q.Get("code_challenge"),
			CodeChallengeMethod: q.Get("code_challenge_method"),
			Nonce:               q.Get("nonce"),
			RedirectURI:         q.Get("redirect_uri"),
			ClientID:            q.Get("client_id"),
		}
		m.mu.Unlock()
		redir, _ := url.Parse(q.Get("redirect_uri"))
		rq := redir.Query()
		rq.Set("code", code)
		rq.Set("state", q.Get("state"))
		redir.RawQuery = rq.Encode()
		http.Redirect(w, r, redir.String(), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.tokenRequests++
		m.mu.Unlock()
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if !strings.Contains(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
			http.Error(w, "invalid content-type", http.StatusBadRequest)
			return
		}
		code := r.Form.Get("code")
		verifier := r.Form.Get("code_verifier")
		m.mu.Lock()
		rec, ok := m.codes[code]
		if ok {
			delete(m.codes, code)
		}
		m.mu.Unlock()
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"unknown code"}`))
			return
		}
		if rec.CodeChallengeMethod != "S256" || rec.CodeChallenge == "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_request","error_description":"missing PKCE challenge"}`))
			return
		}
		sum := sha256.Sum256([]byte(verifier))
		computed := base64.RawURLEncoding.EncodeToString(sum[:])
		if m.rejectPKCE || computed != rec.CodeChallenge {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"PKCE verification failed"}`))
			return
		}
		if rec.RedirectURI != r.Form.Get("redirect_uri") || rec.ClientID != r.Form.Get("client_id") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"redirect_uri or client_id mismatch"}`))
			return
		}
		accessToken := "tok-" + code
		m.mu.Lock()
		m.tokens[accessToken] = code
		formMode := m.formEncodedToken
		issueIDToken := m.issueIDToken
		omitNonce := m.omitTokenNonce
		overrideNonce := m.overrideTokenNonce
		overrideSub := m.overrideTokenSub
		overrideAud := m.overrideTokenAud
		omitAud := m.omitTokenAud
		overrideExp := m.overrideTokenExp
		omitExp := m.omitTokenExp
		overrideIss := m.overrideTokenIss
		omitIss := m.omitTokenIss
		m.mu.Unlock()

		if formMode {
			w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
			vals := url.Values{}
			vals.Set("access_token", accessToken)
			vals.Set("token_type", "bearer")
			_, _ = w.Write([]byte(vals.Encode()))
			return
		}

		resp := map[string]any{
			"access_token": accessToken,
			"token_type":   "Bearer",
			"expires_in":   3600,
		}
		if issueIDToken {
			nonce := rec.Nonce
			if overrideNonce != "" {
				nonce = overrideNonce
			}
			sub := "oidc-sub-123"
			if overrideSub != "" {
				sub = overrideSub
			}
			claims := map[string]any{
				"sub":   sub,
				"email": "oidc@example.com",
			}
			if !omitIss {
				iss := m.srv.URL
				if overrideIss != "" {
					iss = overrideIss
				}
				claims["iss"] = iss
			}
			if !omitNonce {
				claims["nonce"] = nonce
			}
			if !omitAud {
				aud := any(rec.ClientID)
				if overrideAud != nil {
					aud = overrideAud
				}
				claims["aud"] = aud
			}
			if !omitExp {
				exp := time.Now().Add(time.Hour).Unix()
				if overrideExp != nil {
					exp = *overrideExp
				}
				claims["exp"] = exp
			}
			hdrB64 := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
			claimsBytes, _ := json.Marshal(claims)
			claimsB64 := base64.RawURLEncoding.EncodeToString(claimsBytes)
			resp["id_token"] = hdrB64 + "." + claimsB64 + ".fakesig"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.userInfoRequests++
		status := m.userInfoStatus
		body := m.userInfoBody
		m.mu.Unlock()
		if !m.validBearer(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	mux.HandleFunc("/user/emails", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.emailsRequests++
		status := m.emailsStatus
		body := m.emailsBody
		m.mu.Unlock()
		if !m.validBearer(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 m.srv.URL,
			"authorization_endpoint": m.srv.URL + "/authorize",
			"token_endpoint":         m.srv.URL + "/token",
			"userinfo_endpoint":      m.srv.URL + "/userinfo",
		})
	})

	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockOAuth2Server) validBearer(r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return false
	}
	tok := strings.TrimPrefix(auth, "Bearer ")
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.tokens[tok]
	return ok
}

// issueCodeForAuthURL records the authURL query params on the mock server (without
// making an HTTP round-trip) and returns the callback URL with code & state.
func (m *mockOAuth2Server) approveAuthURL(t *testing.T, authURL string) string {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parse authURL: %v", err)
	}
	q := u.Query()
	code := "code-" + q.Get("state")
	m.mu.Lock()
	m.codes[code] = mockOAuth2CodeRecord{
		CodeChallenge:       q.Get("code_challenge"),
		CodeChallengeMethod: q.Get("code_challenge_method"),
		Nonce:               q.Get("nonce"),
		RedirectURI:         q.Get("redirect_uri"),
		ClientID:            q.Get("client_id"),
	}
	m.mu.Unlock()

	cb, err := url.Parse(q.Get("redirect_uri"))
	if err != nil {
		t.Fatalf("parse redirect_uri: %v", err)
	}
	cbq := cb.Query()
	cbq.Set("code", code)
	cbq.Set("state", q.Get("state"))
	cb.RawQuery = cbq.Encode()
	return cb.String()
}

func setupOAuthUsersDB(t *testing.T, kind, dsn string) (*database.Connection, *orm.Table[oauthTestUser]) {
	t.Helper()
	name := "oauth2_" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	cfg, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(name)
	if err := datasource.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })

	raw, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*database.Connection)
	ctx := context.Background()

	adapter, err := migrations.NewAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("users", nil, adapter).
		AddColumn("email", migrations.TypeString, migrations.Options{"limit": 255, "null": true}).
		AddColumn("name", migrations.TypeString, migrations.Options{"limit": 255, "null": true}).
		AddColumn("password", migrations.TypeString, migrations.Options{"limit": 255, "null": true}).
		Create(ctx); err != nil {
		t.Fatalf("%s create users: %v", kind, err)
	}
	if err := authentication.CreateUserIdentitiesTable(ctx, conn); err != nil {
		t.Fatalf("%s create gocake_user_identities: %v", kind, err)
	}
	users := orm.NewTable[oauthTestUser](orm.TableConfig{
		Alias:      "Users",
		Table:      "users",
		Connection: name,
	})
	return conn, users
}

func cookieHeaderFromResponse(resp *cakehttp.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func withAppFullBaseURL(t *testing.T, routerBase, appConfigBase string) {
	t.Helper()
	prevRouter := routing.FullBaseURL()
	prevCfg := core.AppConfig().Read("App.fullBaseUrl")
	t.Cleanup(func() {
		_ = routing.SetFullBaseURL(prevRouter)
		_ = core.AppConfig().Write("App.fullBaseUrl", prevCfg)
	})
	if err := routing.SetFullBaseURL(routerBase); err != nil {
		t.Fatal(err)
	}
	if err := core.AppConfig().Write("App.fullBaseUrl", appConfigBase); err != nil {
		t.Fatal(err)
	}
}

func TestOAuth2AuthorizeURLAndStateCookie(t *testing.T) {
	p := authentication.GoogleOAuth2Provider("cid-123", "csec-456", "https://app.example.com/auth/google/callback")
	client, err := authentication.NewOAuth2Client(authentication.OAuth2ClientConfig{
		Providers:     []authentication.OAuth2Provider{p},
		SigningSecret: oauthTestSecret,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Untrusted Host / X-Forwarded-Host must never appear in redirect_uri.
	rawReq := httptest.NewRequest(http.MethodGet, "https://app.example.com/auth/google?redirect=%2Fprojects%3Fpage%3D2", nil)
	rawReq.Host = "evil.attacker.com"
	rawReq.Header.Set("X-Forwarded-Host", "evil.attacker.com")
	req := cakehttp.NewServerRequest(rawReq)
	resp := cakehttp.NewResponse()

	authURL, err := client.BeginAuth(req, resp, "google")
	if err != nil {
		t.Fatalf("BeginAuth: %v", err)
	}
	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parse authURL: %v", err)
	}
	q := parsed.Query()
	if q.Get("response_type") != "code" {
		t.Errorf("response_type = %q", q.Get("response_type"))
	}
	if q.Get("client_id") != "cid-123" {
		t.Errorf("client_id = %q", q.Get("client_id"))
	}
	if q.Get("redirect_uri") != "https://app.example.com/auth/google/callback" {
		t.Errorf("redirect_uri = %q", q.Get("redirect_uri"))
	}
	if strings.Contains(authURL, "evil.attacker.com") {
		t.Fatalf("untrusted Host leaked into authURL: %s", authURL)
	}
	if q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 {
		t.Errorf("PKCE challenge = %q method=%q", q.Get("code_challenge"), q.Get("code_challenge_method"))
	}
	if len(q.Get("state")) != 43 || len(q.Get("nonce")) != 43 {
		t.Errorf("state/nonce lengths = %d/%d", len(q.Get("state")), len(q.Get("nonce")))
	}

	cookie := cookieHeaderFromResponse(resp, authentication.DefaultOAuth2StateCookieName)
	if cookie == nil {
		t.Fatal("missing state cookie on response")
	}
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || !cookie.Secure || cookie.MaxAge != 600 {
		t.Errorf("cookie attrs = HttpOnly:%v SameSite:%v Secure:%v MaxAge:%d", cookie.HttpOnly, cookie.SameSite, cookie.Secure, cookie.MaxAge)
	}

	// Relative RedirectURL resolved via App.fullBaseUrl (both routing.SetFullBaseURL and core.AppConfig).
	withAppFullBaseURL(t, "", "https://cfg.example.com/")
	pRel := authentication.GitHubOAuth2Provider("gh-id", "gh-sec", "/auth/github/callback")
	pDefaultPath := authentication.DiscordOAuth2Provider("dc-id", "dc-sec", "")
	clientCfg, err := authentication.NewOAuth2Client(authentication.OAuth2ClientConfig{
		Providers:     []authentication.OAuth2Provider{pRel, pDefaultPath},
		SigningSecret: oauthTestSecret,
	})
	if err != nil {
		t.Fatal(err)
	}
	reqHTTP := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://evil-host.local/login", nil))
	respHTTP := cakehttp.NewResponse()
	ghURL, err := clientCfg.BeginAuth(reqHTTP, respHTTP, "github")
	if err != nil {
		t.Fatalf("BeginAuth github: %v", err)
	}
	ghParsed, _ := url.Parse(ghURL)
	if got := ghParsed.Query().Get("redirect_uri"); got != "https://cfg.example.com/auth/github/callback" {
		t.Errorf("github redirect_uri = %q", got)
	}
	dcURL, err := clientCfg.BeginAuth(reqHTTP, respHTTP, "discord")
	if err != nil {
		t.Fatalf("BeginAuth discord: %v", err)
	}
	dcParsed, _ := url.Parse(dcURL)
	if got := dcParsed.Query().Get("redirect_uri"); got != "https://cfg.example.com/auth/discord/callback" {
		t.Errorf("discord redirect_uri = %q", got)
	}

	// Missing both RedirectURL and App.fullBaseUrl must fail, never using Host header.
	withAppFullBaseURL(t, "", "")
	if _, _, err := clientCfg.AuthorizeURL(reqHTTP, "github"); !errors.Is(err, authentication.ErrMissingRedirectURL) {
		t.Errorf("missing redirect URL = %v, want ErrMissingRedirectURL", err)
	}

	// Unsafe redirects are sanitized to "".
	mock := newMockOAuth2Server(t)
	pOpen := authentication.GoogleOAuth2Provider("cid", "sec", "http://127.0.0.1/callback")
	pOpen.AuthURL = mock.srv.URL + "/authorize"
	pOpen.TokenURL = mock.srv.URL + "/token"
	pOpen.UserInfoURL = mock.srv.URL + "/userinfo"
	mock.userInfoBody = `{"sub":"g1","email":"g@example.com","email_verified":true}`
	cOpen, _ := authentication.NewOAuth2Client(authentication.OAuth2ClientConfig{
		Providers:     []authentication.OAuth2Provider{pOpen},
		SigningSecret: oauthTestSecret,
	})
	for _, unsafe := range []string{
		"https://evil.com/phish",
		"//evil.com",
		`/\evil.com`,
		`\\evil.com`,
		"javascript:alert(1)",
		"/good\r\nSet-Cookie: x=1",
	} {
		rStart := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/start", nil))
		wStart := cakehttp.NewResponse()
		u, err := cOpen.BeginAuth(rStart, wStart, "google", unsafe)
		if err != nil {
			t.Fatalf("BeginAuth unsafe=%q: %v", unsafe, err)
		}
		ck := cookieHeaderFromResponse(wStart, authentication.DefaultOAuth2StateCookieName)
		cbURL := mock.approveAuthURL(t, u)
		rCB := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).
			WithCookies(map[string]string{ck.Name: ck.Value})
		res, err := cOpen.HandleCallback(context.Background(), rCB, cakehttp.NewResponse(), "google")
		if err != nil {
			t.Fatalf("HandleCallback unsafe=%q: %v", unsafe, err)
		}
		if res.Redirect != "" {
			t.Errorf("unsafe redirect %q survived sanitization as %q", unsafe, res.Redirect)
		}
	}
}

func TestOAuth2StateValidationAndReplay(t *testing.T) {
	mock := newMockOAuth2Server(t)
	mock.issueIDToken = true
	mock.userInfoBody = `{"sub":"oidc-sub-123","email":"oidc@example.com","email_verified":true,"name":"Ada"}`

	now := time.Unix(1700000000, 0).UTC()
	clock := func() time.Time { return now }

	pGoogle := authentication.GoogleOAuth2Provider("g-id", "g-sec", "http://127.0.0.1/auth/google/callback")
	pGoogle.AuthURL = mock.srv.URL + "/authorize"
	pGoogle.TokenURL = mock.srv.URL + "/token"
	pGoogle.UserInfoURL = mock.srv.URL + "/userinfo"

	pGitHub := authentication.GitHubOAuth2Provider("gh-id", "gh-sec", "http://127.0.0.1/auth/github/callback")
	pGitHub.AuthURL = mock.srv.URL + "/authorize"
	pGitHub.TokenURL = mock.srv.URL + "/token"
	pGitHub.UserInfoURL = mock.srv.URL + "/userinfo"

	client, err := authentication.NewOAuth2Client(authentication.OAuth2ClientConfig{
		Providers:     []authentication.OAuth2Provider{pGoogle, pGitHub},
		SigningSecret: oauthTestSecret,
		StateTTL:      10 * time.Minute,
		Now:           clock,
	})
	if err != nil {
		t.Fatal(err)
	}

	startFlow := func(provider string) (string, *http.Cookie) {
		r := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/auth/"+provider, nil))
		w := cakehttp.NewResponse()
		u, err := client.BeginAuth(r, w, provider, "/after")
		if err != nil {
			t.Fatal(err)
		}
		return mock.approveAuthURL(t, u), cookieHeaderFromResponse(w, authentication.DefaultOAuth2StateCookieName)
	}

	// 1. Missing cookie
	cbURL, ck := startFlow("google")
	if _, err := client.HandleCallback(context.Background(), cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)), cakehttp.NewResponse(), "google"); !errors.Is(err, authentication.ErrMissingOAuth2State) {
		t.Errorf("missing cookie = %v", err)
	}

	// 2. State CSRF mismatch
	badStateURL := strings.Replace(cbURL, "state=", "state=tampered-", 1)
	if _, err := client.HandleCallback(context.Background(), cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, badStateURL, nil)).WithCookies(map[string]string{ck.Name: ck.Value}), cakehttp.NewResponse(), "google"); !errors.Is(err, authentication.ErrOAuth2StateMismatch) {
		t.Errorf("state mismatch = %v", err)
	}

	// 3. Tampered cookie payload / signature
	parts := strings.Split(ck.Value, ".")
	tamperedPayload := "e30." + parts[1]
	if _, err := client.HandleCallback(context.Background(), cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).WithCookies(map[string]string{ck.Name: tamperedPayload}), cakehttp.NewResponse(), "google"); !errors.Is(err, authentication.ErrInvalidOAuth2State) {
		t.Errorf("tampered payload = %v", err)
	}
	tamperedSig := parts[0] + ".AAAA"
	if _, err := client.HandleCallback(context.Background(), cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).WithCookies(map[string]string{ck.Name: tamperedSig}), cakehttp.NewResponse(), "google"); !errors.Is(err, authentication.ErrInvalidOAuth2State) {
		t.Errorf("tampered sig = %v", err)
	}

	// 4. Provider mismatch (explicit & callback path mismatch)
	if _, err := client.HandleCallback(context.Background(), cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).WithCookies(map[string]string{ck.Name: ck.Value}), cakehttp.NewResponse(), "github"); !errors.Is(err, authentication.ErrOAuth2ProviderMismatch) {
		t.Errorf("explicit provider mismatch = %v", err)
	}
	wrongPathURL := strings.Replace(cbURL, "/auth/google/callback", "/auth/github/callback", 1)
	if _, err := client.HandleCallback(context.Background(), cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, wrongPathURL, nil)).WithCookies(map[string]string{ck.Name: ck.Value}), cakehttp.NewResponse()); !errors.Is(err, authentication.ErrOAuth2ProviderMismatch) {
		t.Errorf("path provider mismatch = %v", err)
	}

	// 5. Expired cookie
	now = now.Add(11 * time.Minute)
	if _, err := client.HandleCallback(context.Background(), cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).WithCookies(map[string]string{ck.Name: ck.Value}), cakehttp.NewResponse(), "google"); !errors.Is(err, authentication.ErrExpiredOAuth2State) {
		t.Errorf("expired cookie = %v", err)
	}
	now = now.Add(-11 * time.Minute)

	// 6. Valid callback succeeds, clears cookie on response, and blocks replay!
	cbResp := cakehttp.NewResponse()
	res, err := client.HandleCallback(context.Background(), cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).WithCookies(map[string]string{ck.Name: ck.Value}), cbResp, "google")
	if err != nil {
		t.Fatalf("valid callback failed: %v", err)
	}
	if !res.IsValid() || res.Redirect != "/after" || res.Profile.ProviderUserID != "oidc-sub-123" {
		t.Errorf("unexpected callback result: %+v", res)
	}
	cleared := cookieHeaderFromResponse(cbResp, authentication.DefaultOAuth2StateCookieName)
	if cleared == nil || cleared.MaxAge != -1 || cleared.Value != "" {
		t.Errorf("expected state cookie cleared immediately, got %#v", cleared)
	}
	// Replay with same cookie + code must fail
	if _, err := client.HandleCallback(context.Background(), cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).WithCookies(map[string]string{ck.Name: ck.Value}), cakehttp.NewResponse(), "google"); !errors.Is(err, authentication.ErrOAuth2StateReused) {
		t.Errorf("replay = %v, want ErrOAuth2StateReused", err)
	}

	// 7. PKCE verification failure at mock TokenURL
	cbURL2, ck2 := startFlow("google")
	mock.mu.Lock()
	mock.rejectPKCE = true
	mock.mu.Unlock()
	if _, err := client.HandleCallback(context.Background(), cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL2, nil)).WithCookies(map[string]string{ck2.Name: ck2.Value}), cakehttp.NewResponse(), "google"); !errors.Is(err, authentication.ErrOAuth2TokenExchange) {
		t.Errorf("pkce failure = %v, want ErrOAuth2TokenExchange", err)
	}
	mock.mu.Lock()
	mock.rejectPKCE = false
	mock.mu.Unlock()

	// 8. OIDC id_token nonce mismatch
	cbURL3, ck3 := startFlow("google")
	mock.mu.Lock()
	mock.overrideTokenNonce = "wrong-nonce"
	mock.mu.Unlock()
	if _, err := client.HandleCallback(context.Background(), cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL3, nil)).WithCookies(map[string]string{ck3.Name: ck3.Value}), cakehttp.NewResponse(), "google"); !errors.Is(err, authentication.ErrOAuth2NonceMismatch) {
		t.Errorf("nonce mismatch = %v, want ErrOAuth2NonceMismatch", err)
	}
	mock.mu.Lock()
	mock.overrideTokenNonce = ""
	mock.overrideTokenSub = "different-sub"
	mock.mu.Unlock()

	// 9. OIDC id_token sub mismatch against UserInfo sub
	cbURL4, ck4 := startFlow("google")
	if _, err := client.HandleCallback(context.Background(), cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL4, nil)).WithCookies(map[string]string{ck4.Name: ck4.Value}), cakehttp.NewResponse(), "google"); !errors.Is(err, authentication.ErrOAuth2SubjectMismatch) {
		t.Errorf("subject mismatch = %v, want ErrOAuth2SubjectMismatch", err)
	}
	mock.mu.Lock()
	mock.overrideTokenSub = ""
	mock.mu.Unlock()

	// 10. Provider callback ?error=access_denied returns *OAuth2Error and clears state cookie
	cbURL5, ck5 := startFlow("google")
	u5, _ := url.Parse(cbURL5)
	errQ := url.Values{}
	errQ.Set("state", u5.Query().Get("state"))
	errQ.Set("error", "access_denied")
	errQ.Set("error_description", "User cancelled")
	u5.RawQuery = errQ.Encode()
	errResp := cakehttp.NewResponse()
	_, cbErr := client.HandleCallback(context.Background(), cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, u5.String(), nil)).WithCookies(map[string]string{ck5.Name: ck5.Value}), errResp, "google")
	var oauthErr *authentication.OAuth2Error
	if !errors.As(cbErr, &oauthErr) || oauthErr.Code != "access_denied" || oauthErr.Description != "User cancelled" {
		t.Errorf("provider error = %v, want *OAuth2Error(access_denied)", cbErr)
	}
	if cleared := cookieHeaderFromResponse(errResp, authentication.DefaultOAuth2StateCookieName); cleared == nil || cleared.MaxAge != -1 {
		t.Errorf("expected state cookie cleared on provider error, got %#v", cleared)
	}
}

func TestOAuth2ProvidersAndProfileNormalization(t *testing.T) {
	// 1. Google
	t.Run("google", func(t *testing.T) {
		mock := newMockOAuth2Server(t)
		mock.userInfoBody = `{"sub":"110169484","name":"Ada Lovelace","picture":"https://img.example/ada.png","email":"ada@gmail.com","email_verified":true}`
		p := authentication.GoogleOAuth2Provider("g-id", "g-sec", "http://127.0.0.1/cb")
		p.AuthURL, p.TokenURL, p.UserInfoURL = mock.srv.URL+"/authorize", mock.srv.URL+"/token", mock.srv.URL+"/userinfo"

		prof := runMockOAuth2Flow(t, mock, p)
		if prof.Provider != "google" || prof.ProviderUserID != "110169484" || prof.Email != "ada@gmail.com" || !prof.EmailVerified || prof.Name != "Ada Lovelace" || prof.AvatarURL != "https://img.example/ada.png" {
			t.Errorf("google profile = %+v", prof)
		}
	})

	// 2. GitHub with form-encoded token and /user/emails fallback for private verified email
	t.Run("github_with_emails_endpoint", func(t *testing.T) {
		mock := newMockOAuth2Server(t)
		mock.formEncodedToken = true
		mock.userInfoBody = `{"id":583231,"login":"octocat","name":"","avatar_url":"https://avatars.githubusercontent.com/u/583231","email":null}`
		mock.emailsBody = `[{"email":"unverified@example.com","primary":false,"verified":false},{"email":"octo@github.com","primary":true,"verified":true}]`
		p := authentication.GitHubOAuth2Provider("gh-id", "gh-sec", "http://127.0.0.1/cb")
		p.AuthURL, p.TokenURL, p.UserInfoURL = mock.srv.URL+"/authorize", mock.srv.URL+"/token", mock.srv.URL+"/userinfo"
		p.EmailsURL = mock.srv.URL + "/user/emails"

		prof := runMockOAuth2Flow(t, mock, p)
		if prof.Provider != "github" || prof.ProviderUserID != "583231" || prof.Email != "octo@github.com" || !prof.EmailVerified || prof.Name != "octocat" {
			t.Errorf("github profile = %+v", prof)
		}
	})

	// 3. GitHub without /user/emails and without email_verified -> MUST stay EmailVerified=false
	t.Run("github_unverified_without_emails_endpoint", func(t *testing.T) {
		mock := newMockOAuth2Server(t)
		mock.userInfoBody = `{"id":99,"login":"anon","email":"anon@example.com"}`
		p := authentication.GitHubOAuth2Provider("gh-id", "gh-sec", "http://127.0.0.1/cb")
		p.AuthURL, p.TokenURL, p.UserInfoURL = mock.srv.URL+"/authorize", mock.srv.URL+"/token", mock.srv.URL+"/userinfo"

		prof := runMockOAuth2Flow(t, mock, p)
		if prof.Email != "anon@example.com" || prof.EmailVerified {
			t.Errorf("expected unverified github email without /user/emails confirmation, got %+v", prof)
		}
		if mock.emailsRequests != 0 {
			t.Errorf("unexpected external emails request count %d", mock.emailsRequests)
		}
	})

	// 4. Discord with animated avatar hash and verified field
	t.Run("discord", func(t *testing.T) {
		mock := newMockOAuth2Server(t)
		mock.userInfoBody = `{"id":"80351110224678912","username":"nelly","global_name":"Nelly","avatar":"a_8342729096ea3675","verified":true,"email":"nelly@discord.com"}`
		p := authentication.DiscordOAuth2Provider("dc-id", "dc-sec", "http://127.0.0.1/cb")
		p.AuthURL, p.TokenURL, p.UserInfoURL = mock.srv.URL+"/authorize", mock.srv.URL+"/token", mock.srv.URL+"/userinfo"

		prof := runMockOAuth2Flow(t, mock, p)
		wantAvatar := "https://cdn.discordapp.com/avatars/80351110224678912/a_8342729096ea3675.gif"
		if prof.Provider != "discord" || prof.ProviderUserID != "80351110224678912" || prof.Email != "nelly@discord.com" || !prof.EmailVerified || prof.Name != "Nelly" || prof.AvatarURL != wantAvatar {
			t.Errorf("discord profile = %+v", prof)
		}
	})

	// 5. Generic OIDC via DiscoverOIDCProvider
	t.Run("oidc_discovery", func(t *testing.T) {
		mock := newMockOAuth2Server(t)
		mock.issueIDToken = true
		mock.userInfoBody = `{"sub":"oidc-sub-123","preferred_username":"grace","picture":"https://idp.example/grace.jpg","email":"grace@example.com","email_verified":true}`
		p, err := authentication.DiscoverOIDCProvider(context.Background(), authentication.OIDCProviderConfig{
			Name:         "corp-sso",
			ClientID:     "corp-client",
			ClientSecret: "corp-secret",
			Issuer:       mock.srv.URL,
			RedirectURL:  "http://127.0.0.1/cb",
		})
		if err != nil {
			t.Fatalf("DiscoverOIDCProvider: %v", err)
		}
		prof := runMockOAuth2Flow(t, mock, p)
		if prof.Provider != "corp-sso" || prof.ProviderUserID != "oidc-sub-123" || prof.Email != "grace@example.com" || !prof.EmailVerified || prof.Name != "grace" {
			t.Errorf("oidc profile = %+v", prof)
		}
	})

	// 6. Custom ProfileParser override
	t.Run("custom_profile_parser", func(t *testing.T) {
		mock := newMockOAuth2Server(t)
		mock.userInfoBody = `{"custom_id":"ext-9","custom_mail":"custom@example.com","confirmed":true}`
		p := authentication.OAuth2Provider{
			Name:         "custom",
			ClientID:     "cid",
			ClientSecret: "csec",
			AuthURL:      mock.srv.URL + "/authorize",
			TokenURL:     mock.srv.URL + "/token",
			UserInfoURL:  mock.srv.URL + "/userinfo",
			RedirectURL:  "http://127.0.0.1/cb",
			ProfileParser: func(_, body []byte) (*authentication.OAuth2Profile, error) {
				var raw map[string]any
				if err := json.Unmarshal(body, &raw); err != nil {
					return nil, err
				}
				verified, _ := raw["confirmed"].(bool)
				return &authentication.OAuth2Profile{
					ProviderUserID: fmt.Sprint(raw["custom_id"]),
					Email:          fmt.Sprint(raw["custom_mail"]),
					EmailVerified:  verified,
					Raw:            raw,
				}, nil
			},
		}
		prof := runMockOAuth2Flow(t, mock, p)
		if prof.Provider != "custom" || prof.ProviderUserID != "ext-9" || prof.Email != "custom@example.com" || !prof.EmailVerified {
			t.Errorf("custom profile = %+v", prof)
		}
	})
}

func runMockOAuth2Flow(t *testing.T, mock *mockOAuth2Server, p authentication.OAuth2Provider) *authentication.OAuth2Profile {
	t.Helper()
	client, err := authentication.NewOAuth2Client(authentication.OAuth2ClientConfig{
		Providers:     []authentication.OAuth2Provider{p},
		SigningSecret: oauthTestSecret,
	})
	if err != nil {
		t.Fatal(err)
	}
	reqStart := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/auth", nil))
	respStart := cakehttp.NewResponse()
	authURL, err := client.BeginAuth(reqStart, respStart, p.Name)
	if err != nil {
		t.Fatal(err)
	}
	ck := cookieHeaderFromResponse(respStart, authentication.DefaultOAuth2StateCookieName)
	cbURL := mock.approveAuthURL(t, authURL)
	reqCB := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).
		WithCookies(map[string]string{ck.Name: ck.Value})
	res, err := client.HandleCallback(context.Background(), reqCB, cakehttp.NewResponse(), p.Name)
	if err != nil {
		t.Fatalf("HandleCallback(%s): %v", p.Name, err)
	}
	return res.Profile
}

func TestUserIdentitiesMigrationAllDBs(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := "mig_" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
		cfg, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		datasource.Drop(name)
		if err := datasource.SetConfig(name, cfg); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(name) })
		raw, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		conn := raw.(*database.Connection)
		ctx := context.Background()

		adapter, err := migrations.NewAdapter(conn, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := adapter.Connect(ctx); err != nil {
			t.Fatalf("%s adapter.Connect: %v", kind, err)
		}
		src := migrations.NewSource().Add(20261213000001, &authentication.CreateUserIdentities{})
		var outBuf, errBuf bytes.Buffer
		io := console.NewConsoleIo(console.NewConsoleOutput(&outBuf), console.NewConsoleOutput(&errBuf), nil)
		mgr := migrations.NewManager(adapter, src, io)

		if err := mgr.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
			t.Fatalf("%s migrate: %v", kind, err)
		}

		col, err := schema.NewCollection(conn)
		if err != nil {
			t.Fatal(err)
		}
		tbl, err := col.Describe(ctx, authentication.UserIdentitiesTableName)
		if err != nil {
			t.Fatalf("%s describe: %v", kind, err)
		}
		for _, colName := range []string{"id", "user_id", "provider", "provider_user_id", "email", "raw_profile", "created", "modified"} {
			if !tbl.HasColumn(colName) {
				t.Errorf("%s missing column %q", kind, colName)
			}
		}
		hasUnique := false
		for _, cName := range tbl.Constraints() {
			c, err := tbl.Constraint(cName)
			if err != nil {
				t.Fatal(err)
			}
			if idx, ok := c.(*schema.Index); ok && idx.Type == schema.ConstraintUnique && len(idx.Columns) == 2 &&
				strings.EqualFold(idx.Columns[0], "provider") &&
				strings.EqualFold(idx.Columns[1], "provider_user_id") {
				hasUnique = true
			}
		}
		if !hasUnique {
			t.Errorf("%s missing unique index on (provider, provider_user_id): constraints=%v indexes=%v", kind, tbl.Constraints(), tbl.Indexes())
		}

		// Reversible via Rollback
		if err := mgr.Rollback(ctx, "0", false, false, false); err != nil {
			t.Fatalf("%s rollback: %v", kind, err)
		}
		exists, err := adapter.HasTable(ctx, authentication.UserIdentitiesTableName)
		if err != nil || exists {
			t.Errorf("%s table still exists after rollback: exists=%v err=%v", kind, exists, err)
		}

		// Idempotent helper
		if err := authentication.CreateUserIdentitiesTable(ctx, conn); err != nil {
			t.Fatalf("%s CreateUserIdentitiesTable #1: %v", kind, err)
		}
		if err := authentication.CreateUserIdentitiesTable(ctx, conn); err != nil {
			t.Fatalf("%s CreateUserIdentitiesTable #2: %v", kind, err)
		}
	})
}

func TestSQLAccountLinkerAllDBs(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, users := setupOAuthUsersDB(t, kind, dsn)

		// Seed an existing local user with email existing@example.com
		existing := &oauthTestUser{Email: "existing@example.com", Name: "Existing User", Password: "pw"}
		if ok, err := users.Save(ctx, existing); err != nil || !ok {
			t.Fatalf("seed user: ok=%v err=%v", ok, err)
		}

		createFn := func(_ context.Context, p *authentication.OAuth2Profile) (*oauthTestUser, error) {
			return &oauthTestUser{Email: p.Email, Name: p.Name}, nil
		}

		// Linker with AutoLinkByVerifiedEmail = false (default)
		linkerStrict, err := authentication.NewSQLAccountLinker(authentication.SQLAccountLinkerConfig[oauthTestUser]{
			UsersTable: users,
			CreateUser: createFn,
		})
		if err != nil {
			t.Fatal(err)
		}

		// 1. New user provisioning + repeat login via existing link
		newProfile := &authentication.OAuth2Profile{
			Provider:       "google",
			ProviderUserID: "g-new-1",
			Email:          "brandnew@example.com",
			EmailVerified:  true,
			Name:           "Brand New",
			Raw:            map[string]any{"sub": "g-new-1", "email": "brandnew@example.com"},
		}
		u1Any, err := linkerStrict.LinkOrCreateUser(ctx, newProfile)
		if err != nil {
			t.Fatalf("new user LinkOrCreateUser: %v", err)
		}
		u1 := u1Any.(*oauthTestUser)
		if u1.ID == 0 || u1.Email != "brandnew@example.com" {
			t.Fatalf("created user = %+v", u1)
		}

		// Repeat login returns the exact same user without creating a duplicate
		newProfile.Name = "Brand New Updated"
		u1AgainAny, err := linkerStrict.LinkOrCreateUser(ctx, newProfile)
		if err != nil {
			t.Fatalf("existing link lookup: %v", err)
		}
		if u1AgainAny.(*oauthTestUser).ID != u1.ID {
			t.Errorf("repeat login ID = %d, want %d", u1AgainAny.(*oauthTestUser).ID, u1.ID)
		}

		// 2. Verified email collision with AutoLinkByVerifiedEmail=false -> ErrEmailCollision
		verifiedCollision := &authentication.OAuth2Profile{
			Provider:       "github",
			ProviderUserID: "gh-101",
			Email:          "EXISTING@example.com",
			EmailVerified:  true,
			Name:           "Existing",
		}
		if _, err := linkerStrict.LinkOrCreateUser(ctx, verifiedCollision); !errors.Is(err, authentication.ErrEmailCollision) {
			t.Errorf("verified collision with auto-link disabled = %v, want ErrEmailCollision", err)
		}

		// 3. Unverified email collision with AutoLinkByVerifiedEmail=false -> ErrUnverifiedEmailCollision
		unverifiedCollision := &authentication.OAuth2Profile{
			Provider:       "github",
			ProviderUserID: "gh-evil",
			Email:          "existing@example.com",
			EmailVerified:  false,
			Name:           "Attacker",
		}
		if _, err := linkerStrict.LinkOrCreateUser(ctx, unverifiedCollision); !errors.Is(err, authentication.ErrUnverifiedEmailCollision) {
			t.Errorf("unverified collision (strict) = %v, want ErrUnverifiedEmailCollision", err)
		}

		// 4. Linker with AutoLinkByVerifiedEmail = true
		linkerAuto, err := authentication.NewSQLAccountLinker(authentication.SQLAccountLinkerConfig[oauthTestUser]{
			UsersTable:              users,
			AutoLinkByVerifiedEmail: true,
			CreateUser:              createFn,
		})
		if err != nil {
			t.Fatal(err)
		}

		// CRITICAL: Unverified email MUST STILL be rejected even when AutoLinkByVerifiedEmail=true!
		if _, err := linkerAuto.LinkOrCreateUser(ctx, unverifiedCollision); !errors.Is(err, authentication.ErrUnverifiedEmailCollision) {
			t.Errorf("unverified collision (auto-link enabled) = %v, want ErrUnverifiedEmailCollision", err)
		}
		if ids, err := linkerAuto.IdentitiesForUser(ctx, existing.ID); err != nil || len(ids) != 0 {
			t.Errorf("unverified login must not link identity: ids=%+v err=%v", ids, err)
		}

		// Verified email auto-links to existing user when AutoLinkByVerifiedEmail=true
		linkedAny, err := linkerAuto.LinkOrCreateUser(ctx, verifiedCollision)
		if err != nil {
			t.Fatalf("verified auto-link: %v", err)
		}
		if linkedAny.(*oauthTestUser).ID != existing.ID {
			t.Errorf("auto-linked user ID = %d, want %d", linkedAny.(*oauthTestUser).ID, existing.ID)
		}
		ids, err := linkerAuto.IdentitiesForUser(ctx, existing.ID)
		if err != nil || len(ids) != 1 || ids[0].Provider != "github" {
			t.Errorf("IdentitiesForUser = %+v err=%v", ids, err)
		}

		// 5. Explicit LinkIdentity, collision against another user, and UnlinkIdentity
		discordProfile := &authentication.OAuth2Profile{
			Provider:       "discord",
			ProviderUserID: "dc-777",
			Email:          "dc@example.com",
			EmailVerified:  true,
		}
		if err := linkerAuto.LinkIdentity(ctx, existing.ID, discordProfile); err != nil {
			t.Fatalf("LinkIdentity: %v", err)
		}
		if err := linkerAuto.LinkIdentity(ctx, u1.ID, discordProfile); !errors.Is(err, authentication.ErrIdentityAlreadyLinked) {
			t.Errorf("cross-user LinkIdentity = %v, want ErrIdentityAlreadyLinked", err)
		}
		if err := linkerAuto.UnlinkIdentity(ctx, existing.ID, "discord"); err != nil {
			t.Fatalf("UnlinkIdentity: %v", err)
		}
		ids, err = linkerAuto.IdentitiesForUser(ctx, existing.ID)
		if err != nil || len(ids) != 1 {
			t.Errorf("after UnlinkIdentity = %+v err=%v", ids, err)
		}

		// 6. CreateUser == nil -> returns nil, nil (StatusFailureIdentityNotFound)
		linkerNoCreate, err := authentication.NewSQLAccountLinker(authentication.SQLAccountLinkerConfig[oauthTestUser]{
			UsersTable: users,
		})
		if err != nil {
			t.Fatal(err)
		}
		gotNil, err := linkerNoCreate.LinkOrCreateUser(ctx, &authentication.OAuth2Profile{
			Provider:       "google",
			ProviderUserID: "g-unknown",
			Email:          "nobody@example.com",
			EmailVerified:  true,
		})
		if err != nil || gotNil != nil {
			t.Errorf("CreateUser=nil = (%v, %v), want (nil, nil)", gotNil, err)
		}
	})
}

func TestOAuth2ServiceAndMiddlewareEndToEndAllDBs(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, users := setupOAuthUsersDB(t, kind, dsn)
		mock := newMockOAuth2Server(t)
		mock.issueIDToken = true
		mock.userInfoBody = `{"sub":"oidc-sub-123","email":"social@example.com","email_verified":true,"name":"Social User","picture":"https://img.example/u.png"}`

		linker, err := authentication.NewSQLAccountLinker(authentication.SQLAccountLinkerConfig[oauthTestUser]{
			UsersTable: users,
			CreateUser: func(_ context.Context, p *authentication.OAuth2Profile) (*oauthTestUser, error) {
				return &oauthTestUser{Email: p.Email, Name: p.Name}, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		p := authentication.GoogleOAuth2Provider("cid", "csec", "http://127.0.0.1/auth/google/callback")
		p.AuthURL = mock.srv.URL + "/authorize"
		p.TokenURL = mock.srv.URL + "/token"
		p.UserInfoURL = mock.srv.URL + "/userinfo"

		client, err := authentication.NewOAuth2Client(authentication.OAuth2ClientConfig{
			Providers:     []authentication.OAuth2Provider{p},
			Linker:        linker,
			SigningSecret: oauthTestSecret,
		})
		if err != nil {
			t.Fatal(err)
		}

		resolver := authentication.NewOrmResolver(users)
		oauthAuth := authentication.NewOAuth2Authenticator(client, authentication.OAuth2AuthenticatorConfig{
			Provider:    "google",
			CallbackURL: []string{"/auth/google/callback"},
		})
		mw := authentication.NewMiddleware(func(_ *cakehttp.ServerRequest) *authentication.Service {
			sessionID := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{
				TokenField: "id",
				DataField:  "key",
				Resolver:   resolver,
			})
			svc := authentication.NewService(authentication.ServiceConfig{})
			svc.AddAuthenticator(authentication.NewPrimaryKeySessionAuthenticator(sessionID, authentication.PrimaryKeySessionAuthenticatorConfig{}))
			svc.AddAuthenticator(oauthAuth)
			return svc
		})

		// Pre-login anonymous session (simulates session fixation risk before login)
		store := cakehttp.NewMemorySessionHandler()
		preSession := cakehttp.NewSession(ctx, cakehttp.SessionConfig{Handler: store}, "")
		preSession.Write("pre_login_note", "hello")
		if err := preSession.Close(); err != nil {
			t.Fatal(err)
		}
		preSessionID := preSession.ID()

		// 1. Start auth via Middleware -> BeginAuth
		session1 := cakehttp.NewSession(ctx, cakehttp.SessionConfig{Handler: store}, preSessionID)
		startReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/auth/google?redirect=/projects", nil)).
			WithSession(session1)
		startResp, err := mw.Process(startReq, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			resp := cakehttp.NewResponse()
			authURL, err := client.BeginAuth(r, resp, "google")
			if err != nil {
				return nil, err
			}
			return resp.SetLocation(authURL), nil
		}))
		if err != nil {
			t.Fatalf("start flow: %v", err)
		}
		stateCookie := cookieHeaderFromResponse(startResp, authentication.DefaultOAuth2StateCookieName)
		if stateCookie == nil {
			t.Fatal("missing state cookie")
		}
		cbURL := mock.approveAuthURL(t, startResp.Header().Get("Location"))

		// 2. Callback through Middleware -> OAuth2Authenticator -> PersistIdentity (renews session!)
		session2 := cakehttp.NewSession(ctx, cakehttp.SessionConfig{Handler: store}, preSessionID)
		cbReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).
			WithSession(session2).
			WithCookies(map[string]string{stateCookie.Name: stateCookie.Value})
		var gotRedirect string
		var gotProfile *authentication.OAuth2Profile
		var gotUser *oauthTestUser
		cbResp, err := mw.Process(cbReq, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			if rawID, ok := r.Attribute("identity"); ok && rawID != nil {
				gotUser, _ = rawID.(authentication.Identity).OriginalData().(*oauthTestUser)
			}
			if rawProf, ok := r.Attribute(authentication.OAuth2ProfileAttribute); ok {
				gotProfile, _ = rawProf.(*authentication.OAuth2Profile)
			}
			if rawRedir, ok := r.Attribute(authentication.OAuth2RedirectAttribute); ok {
				gotRedirect, _ = rawRedir.(string)
			}
			return cakehttp.NewResponse().SetLocation(gotRedirect), nil
		}))
		if err != nil {
			t.Fatalf("callback through middleware: %v", err)
		}
		if err := session2.Close(); err != nil {
			t.Fatal(err)
		}
		if gotUser == nil || gotUser.Email != "social@example.com" || gotUser.ID == 0 {
			t.Fatalf("callback user = %+v", gotUser)
		}
		if gotProfile == nil || gotProfile.ProviderUserID != "oidc-sub-123" || gotRedirect != "/projects" {
			t.Errorf("callback attrs: profile=%+v redirect=%q", gotProfile, gotRedirect)
		}
		cleared := cookieHeaderFromResponse(cbResp, authentication.DefaultOAuth2StateCookieName)
		if cleared == nil || cleared.MaxAge != -1 {
			t.Errorf("middleware did not clear state cookie: %#v", cleared)
		}
		if session2.ID() == preSessionID {
			t.Errorf("session ID was not renewed on OAuth2 login (still %q)", session2.ID())
		}

		// 3. Follow-up request authenticates via PrimaryKeySessionAuthenticator using the renewed session ID
		session3 := cakehttp.NewSession(ctx, cakehttp.SessionConfig{Handler: store}, session2.ID())
		dashReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/projects", nil)).
			WithSession(session3)
		var dashUser *oauthTestUser
		if _, err := mw.Process(dashReq, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			if rawID, ok := r.Attribute("identity"); ok && rawID != nil {
				dashUser, _ = rawID.(authentication.Identity).OriginalData().(*oauthTestUser)
			}
			return cakehttp.NewResponse().SetBody("ok"), nil
		})); err != nil {
			t.Fatalf("follow-up session request: %v", err)
		}
		if dashUser == nil || dashUser.ID != gotUser.ID {
			t.Errorf("session user = %+v, want ID %d", dashUser, gotUser.ID)
		}

		// 3b. Replaying the exact callback request with the old cookie on a fresh session fails
		replaySession := cakehttp.NewSession(ctx, cakehttp.SessionConfig{Handler: store}, "")
		replayReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).
			WithSession(replaySession).
			WithCookies(map[string]string{stateCookie.Name: stateCookie.Value})
		var replayIdentity any
		replayResp, err := mw.Process(replayReq, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			replayIdentity, _ = r.Attribute("identity")
			return cakehttp.NewResponse().SetBody("denied"), nil
		}))
		if err != nil {
			t.Fatalf("replay through middleware: %v", err)
		}
		if replayIdentity != nil {
			t.Errorf("replayed callback authenticated user: %v", replayIdentity)
		}
		if clearedReplay := cookieHeaderFromResponse(replayResp, authentication.DefaultOAuth2StateCookieName); clearedReplay == nil || clearedReplay.MaxAge != -1 {
			t.Errorf("expected replayed callback to clear state cookie, got %#v", clearedReplay)
		}

		// 4. Unverified email collision via OAuth2Authenticator returns ErrUnverifiedEmailCollision
		if ok, err := users.Save(ctx, &oauthTestUser{Email: "victim@example.com", Name: "Victim"}); err != nil || !ok {
			t.Fatalf("seed victim: ok=%v err=%v", ok, err)
		}
		mock.mu.Lock()
		mock.overrideTokenSub = "evil-sub-999"
		mock.userInfoBody = `{"sub":"evil-sub-999","email":"victim@example.com","email_verified":false,"name":"Evil"}`
		mock.mu.Unlock()
		rStartEvil := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/auth/google", nil))
		wStartEvil := cakehttp.NewResponse()
		evilAuthURL, err := client.BeginAuth(rStartEvil, wStartEvil, "google")
		if err != nil {
			t.Fatal(err)
		}
		evilCookie := cookieHeaderFromResponse(wStartEvil, authentication.DefaultOAuth2StateCookieName)
		evilCB := mock.approveAuthURL(t, evilAuthURL)
		evilReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, evilCB, nil)).
			WithCookies(map[string]string{evilCookie.Name: evilCookie.Value})
		if _, err := mw.Process(evilReq, cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			t.Fatal("handler should not run on unverified email collision")
			return nil, nil
		})); !errors.Is(err, authentication.ErrUnverifiedEmailCollision) {
			t.Errorf("unverified collision through middleware = %v, want ErrUnverifiedEmailCollision", err)
		}
	})
}

func TestGitHubPrioritizesVerifiedEmailOverUnverifiedPrimary(t *testing.T) {
	t.Run("prefers_verified_secondary_non_noreply_over_unverified_primary", func(t *testing.T) {
		mock := newMockOAuth2Server(t)
		mock.userInfoBody = `{"id":101,"login":"octocat","email":"unverified-primary@example.com"}`
		mock.emailsBody = `[
			{"email":"unverified-primary@example.com","primary":true,"verified":false},
			{"email":"101+octocat@users.noreply.github.com","primary":false,"verified":true},
			{"email":"verified-secondary@example.com","primary":false,"verified":true}
		]`
		p := authentication.GitHubOAuth2Provider("gh-id", "gh-sec", "http://127.0.0.1/cb")
		p.AuthURL, p.TokenURL, p.UserInfoURL = mock.srv.URL+"/authorize", mock.srv.URL+"/token", mock.srv.URL+"/userinfo"
		p.EmailsURL = mock.srv.URL + "/user/emails"

		prof := runMockOAuth2Flow(t, mock, p)
		if prof.Email != "verified-secondary@example.com" || !prof.EmailVerified {
			t.Fatalf("got email=%q verified=%v, want verified-secondary@example.com verified=true", prof.Email, prof.EmailVerified)
		}
	})

	t.Run("prefers_verified_noreply_over_unverified_primary", func(t *testing.T) {
		mock := newMockOAuth2Server(t)
		mock.userInfoBody = `{"id":102,"login":"octo2","email":"unverified-primary@example.com"}`
		mock.emailsBody = `[
			{"email":"unverified-primary@example.com","primary":true,"verified":false},
			{"email":"102+octo2@users.noreply.github.com","primary":false,"verified":true}
		]`
		p := authentication.GitHubOAuth2Provider("gh-id", "gh-sec", "http://127.0.0.1/cb")
		p.AuthURL, p.TokenURL, p.UserInfoURL = mock.srv.URL+"/authorize", mock.srv.URL+"/token", mock.srv.URL+"/userinfo"
		p.EmailsURL = mock.srv.URL + "/user/emails"

		prof := runMockOAuth2Flow(t, mock, p)
		if prof.Email != "102+octo2@users.noreply.github.com" || !prof.EmailVerified {
			t.Fatalf("got email=%q verified=%v, want verified noreply email", prof.Email, prof.EmailVerified)
		}
	})
}

type sharedMemoryStateStore struct {
	mu   sync.Mutex
	used map[string]bool
}

func (s *sharedMemoryStateStore) Consume(_ context.Context, state string, _ time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used[state] {
		return false, nil
	}
	s.used[state] = true
	return true, nil
}

func TestOAuth2CustomStateStorePreventsCrossInstanceReplay(t *testing.T) {
	mock := newMockOAuth2Server(t)
	mock.userInfoBody = `{"sub":"u-1","email":"u1@example.com","email_verified":true}`
	p := authentication.GoogleOAuth2Provider("cid", "csec", "http://127.0.0.1/cb")
	p.AuthURL, p.TokenURL, p.UserInfoURL = mock.srv.URL+"/authorize", mock.srv.URL+"/token", mock.srv.URL+"/userinfo"

	shared := &sharedMemoryStateStore{used: map[string]bool{}}
	c1, err := authentication.NewOAuth2Client(authentication.OAuth2ClientConfig{
		Providers:     []authentication.OAuth2Provider{p},
		SigningSecret: oauthTestSecret,
		StateStore:    shared,
	})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := authentication.NewOAuth2Client(authentication.OAuth2ClientConfig{
		Providers:     []authentication.OAuth2Provider{p},
		SigningSecret: oauthTestSecret,
		StateStore:    shared,
	})
	if err != nil {
		t.Fatal(err)
	}

	wStart := cakehttp.NewResponse()
	authURL, err := c1.BeginAuth(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/auth", nil)), wStart, "google")
	if err != nil {
		t.Fatal(err)
	}
	ck := cookieHeaderFromResponse(wStart, authentication.DefaultOAuth2StateCookieName)
	cbURL := mock.approveAuthURL(t, authURL)

	req1 := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).WithCookies(map[string]string{ck.Name: ck.Value})
	if _, err := c1.HandleCallback(context.Background(), req1, cakehttp.NewResponse(), "google"); err != nil {
		t.Fatalf("first callback failed: %v", err)
	}

	req2 := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).WithCookies(map[string]string{ck.Name: ck.Value})
	if _, err := c2.HandleCallback(context.Background(), req2, cakehttp.NewResponse(), "google"); !errors.Is(err, authentication.ErrOAuth2StateReused) {
		t.Fatalf("cross-instance replay = %v, want ErrOAuth2StateReused", err)
	}
}

type oauthMiddlewareTestApp struct {
	mw   *authentication.Middleware
	next cakehttp.Handler
}

func (a oauthMiddlewareTestApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return q.Add(a.mw)
}

func (a oauthMiddlewareTestApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.next.Handle(req)
}

func assertClearsOAuth2StateCookie(t *testing.T, setCookieHeaders []string) {
	t.Helper()
	for _, raw := range setCookieHeaders {
		parsed, err := http.ParseSetCookie(raw)
		if err != nil {
			continue
		}
		if parsed.Name == authentication.DefaultOAuth2StateCookieName {
			if parsed.MaxAge >= 0 && parsed.Value != "" {
				t.Fatalf("expected state cookie cleared, got %q", raw)
			}
			if parsed.MaxAge < 0 && parsed.Value == "" {
				return
			}
		}
	}
	t.Fatalf("missing clearing Set-Cookie for %s in %v", authentication.DefaultOAuth2StateCookieName, setCookieHeaders)
}

func TestOAuth2MiddlewareClearsStateCookieOnErrors(t *testing.T) {
	for _, tc := range []struct {
		name      string
		setupCase func(t *testing.T, mock *mockOAuth2Server, cbURL string) string
		wantErr   func(error) bool
	}{
		{
			name: "provider_access_denied",
			setupCase: func(t *testing.T, _ *mockOAuth2Server, cbURL string) string {
				t.Helper()
				u, _ := url.Parse(cbURL)
				q := url.Values{}
				q.Set("state", u.Query().Get("state"))
				q.Set("error", "access_denied")
				q.Set("error_description", "User denied")
				u.RawQuery = q.Encode()
				return u.String()
			},
			wantErr: func(err error) bool {
				var oe *authentication.OAuth2Error
				return errors.As(err, &oe) && oe.Code == "access_denied"
			},
		},
		{
			name: "token_exchange_failure",
			setupCase: func(_ *testing.T, mock *mockOAuth2Server, cbURL string) string {
				mock.mu.Lock()
				mock.rejectPKCE = true
				mock.mu.Unlock()
				return cbURL
			},
			wantErr: func(err error) bool {
				return errors.Is(err, authentication.ErrOAuth2TokenExchange)
			},
		},
		{
			name: "unverified_email_collision",
			setupCase: func(_ *testing.T, mock *mockOAuth2Server, cbURL string) string {
				mock.mu.Lock()
				mock.userInfoBody = `{"sub":"evil-1","email":"victim@example.com","email_verified":false}`
				mock.mu.Unlock()
				return cbURL
			},
			wantErr: func(err error) bool {
				return errors.Is(err, authentication.ErrUnverifiedEmailCollision)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newMockOAuth2Server(t)
			p := authentication.GoogleOAuth2Provider("cid", "csec", "http://127.0.0.1/auth/google/callback")
			p.AuthURL = mock.srv.URL + "/authorize"
			p.TokenURL = mock.srv.URL + "/token"
			p.UserInfoURL = mock.srv.URL + "/userinfo"

			client, err := authentication.NewOAuth2Client(authentication.OAuth2ClientConfig{
				Providers:     []authentication.OAuth2Provider{p},
				SigningSecret: oauthTestSecret,
				Linker: authentication.AccountLinkerFunc(func(_ context.Context, prof *authentication.OAuth2Profile) (any, error) {
					if !prof.EmailVerified {
						return nil, authentication.ErrUnverifiedEmailCollision
					}
					return map[string]any{"id": 1}, nil
				}),
			})
			if err != nil {
				t.Fatal(err)
			}

			mw := authentication.NewMiddleware(func(_ *cakehttp.ServerRequest) *authentication.Service {
				svc := authentication.NewService(authentication.ServiceConfig{})
				svc.AddAuthenticator(authentication.NewOAuth2Authenticator(client, authentication.OAuth2AuthenticatorConfig{
					Provider:    "google",
					CallbackURL: []string{"/auth/google/callback"},
				}))
				return svc
			})

			wStart := cakehttp.NewResponse()
			authURL, err := client.BeginAuth(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/auth/google", nil)), wStart, "google")
			if err != nil {
				t.Fatal(err)
			}
			ck := cookieHeaderFromResponse(wStart, authentication.DefaultOAuth2StateCookieName)
			cbURL := tc.setupCase(t, mock, mock.approveAuthURL(t, authURL))

			// 1. Direct Middleware.Process attaches Set-Cookie clearing header onto the returned HTTPError.
			cbReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).
				WithCookies(map[string]string{ck.Name: ck.Value})
			resp, err := mw.Process(cbReq, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
				t.Fatal("next handler should not run on OAuth2 error")
				return nil, nil
			}))
			if resp != nil || err == nil || !tc.wantErr(err) {
				t.Fatalf("Middleware.Process = (%v, %v), did not match expected error", resp, err)
			}
			_, _, pubHdr := cakehttp.PublicError(err)
			assertClearsOAuth2StateCookie(t, pubHdr.Values("Set-Cookie"))

			// 2. End-to-end through cakehttp.Server.ServeHTTP sends Set-Cookie header in HTTP response.
			wStart2 := cakehttp.NewResponse()
			authURL2, err := client.BeginAuth(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/auth/google", nil)), wStart2, "google")
			if err != nil {
				t.Fatal(err)
			}
			ck2 := cookieHeaderFromResponse(wStart2, authentication.DefaultOAuth2StateCookieName)
			cbURL2 := tc.setupCase(t, mock, mock.approveAuthURL(t, authURL2))

			srv := cakehttp.NewServer(oauthMiddlewareTestApp{
				mw: mw,
				next: cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
					return cakehttp.NewResponse().SetBody("ok"), nil
				}),
			}, cakehttp.ServerConfig{}, nil)

			httpReq := httptest.NewRequest(http.MethodGet, cbURL2, nil)
			httpReq.AddCookie(ck2)
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httpReq)
			httpRes := rec.Result()
			defer func() { _ = httpRes.Body.Close() }()
			assertClearsOAuth2StateCookie(t, httpRes.Header.Values("Set-Cookie"))
		})
	}
}

func TestOAuth2ServiceDirectPersistIdentityRenewsSession(t *testing.T) {
	mock := newMockOAuth2Server(t)
	mock.userInfoBody = `{"sub":"u-42","email":"u42@example.com","email_verified":true,"name":"User 42"}`

	p := authentication.GoogleOAuth2Provider("cid", "csec", "http://127.0.0.1/callback")
	p.AuthURL, p.TokenURL, p.UserInfoURL = mock.srv.URL+"/authorize", mock.srv.URL+"/token", mock.srv.URL+"/userinfo"

	client, err := authentication.NewOAuth2Client(authentication.OAuth2ClientConfig{
		Providers:     []authentication.OAuth2Provider{p},
		SigningSecret: oauthTestSecret,
		Linker: authentication.AccountLinkerFunc(func(_ context.Context, prof *authentication.OAuth2Profile) (any, error) {
			return map[string]any{"id": 42, "email": prof.Email, "name": prof.Name}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	store := cakehttp.NewMemorySessionHandler()
	pre := cakehttp.NewSession(context.Background(), cakehttp.SessionConfig{Handler: store}, "")
	pre.Write("csrf", "abc")
	_ = pre.Close()
	oldID := pre.ID()

	rStart := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/start", nil))
	wStart := cakehttp.NewResponse()
	authURL, err := client.BeginAuth(rStart, wStart, "google")
	if err != nil {
		t.Fatal(err)
	}
	ck := cookieHeaderFromResponse(wStart, authentication.DefaultOAuth2StateCookieName)
	cbURL := mock.approveAuthURL(t, authURL)

	sess := cakehttp.NewSession(context.Background(), cakehttp.SessionConfig{Handler: store}, oldID)
	cbReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).
		WithSession(sess).
		WithCookies(map[string]string{ck.Name: ck.Value})
	cbResp := cakehttp.NewResponse()

	svc := authentication.NewService(authentication.ServiceConfig{}).
		AddAuthenticator(authentication.NewSessionAuthenticator(nil, authentication.SessionAuthenticatorConfig{})).
		AddAuthenticator(authentication.NewOAuth2Authenticator(client, authentication.OAuth2AuthenticatorConfig{Provider: "google"}))

	res, err := svc.Authenticate(cbReq)
	if err != nil || !res.IsValid() {
		t.Fatalf("Authenticate: res=%+v err=%v", res, err)
	}
	persistedReq, _, err := svc.PersistIdentity(cbReq, cbResp, res.Data())
	if err != nil {
		t.Fatalf("PersistIdentity: %v", err)
	}
	if persistedReq.Session().ID() == oldID {
		t.Errorf("expected PersistIdentity to renew session ID (still %q)", oldID)
	}
	if !persistedReq.Session().Identified() {
		t.Error("expected session to be marked identified")
	}
	if fmt.Sprint(persistedReq.Session().Read("Auth.id")) != "42" {
		t.Errorf("Auth.id = %v, want 42", persistedReq.Session().Read("Auth.id"))
	}
}

func TestOIDCIDTokenClaimValidation(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	validExp := now.Add(10 * time.Minute).Unix()
	expiredExp := now.Add(-2 * time.Minute).Unix()
	skewExp := now.Add(-30 * time.Second).Unix()

	runCallback := func(t *testing.T, configureMock func(*mockOAuth2Server), configureProvider func(*authentication.OAuth2Provider)) error {
		t.Helper()
		mock := newMockOAuth2Server(t)
		mock.issueIDToken = true
		mock.overrideTokenExp = &validExp
		mock.userInfoBody = `{"sub":"oidc-sub-123","email":"oidc@example.com","email_verified":true}`
		if configureMock != nil {
			configureMock(mock)
		}

		p := authentication.GenericOIDCProvider(authentication.OIDCProviderConfig{
			Name:         "oidc",
			ClientID:     "client-123",
			ClientSecret: "secret-123",
			Issuer:       mock.srv.URL,
			AuthURL:      mock.srv.URL + "/authorize",
			TokenURL:     mock.srv.URL + "/token",
			UserInfoURL:  mock.srv.URL + "/userinfo",
			RedirectURL:  "http://127.0.0.1/cb",
		})
		if configureProvider != nil {
			configureProvider(&p)
		}

		client, err := authentication.NewOAuth2Client(authentication.OAuth2ClientConfig{
			Providers:     []authentication.OAuth2Provider{p},
			SigningSecret: oauthTestSecret,
			Now:           func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("NewOAuth2Client: %v", err)
		}

		rStart := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://127.0.0.1/start", nil))
		wStart := cakehttp.NewResponse()
		authURL, err := client.BeginAuth(rStart, wStart, p.Name)
		if err != nil {
			t.Fatalf("BeginAuth: %v", err)
		}
		ck := cookieHeaderFromResponse(wStart, authentication.DefaultOAuth2StateCookieName)
		cbURL := mock.approveAuthURL(t, authURL)
		cbReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, cbURL, nil)).
			WithCookies(map[string]string{ck.Name: ck.Value})
		_, err = client.HandleCallback(context.Background(), cbReq, cakehttp.NewResponse(), p.Name)
		return err
	}

	t.Run("missing_nonce_rejected", func(t *testing.T) {
		err := runCallback(t, func(m *mockOAuth2Server) {
			m.omitTokenNonce = true
		}, nil)
		if !errors.Is(err, authentication.ErrOAuth2NonceMismatch) {
			t.Fatalf("err = %v, want ErrOAuth2NonceMismatch", err)
		}
	})

	t.Run("wrong_aud_string_rejected", func(t *testing.T) {
		err := runCallback(t, func(m *mockOAuth2Server) {
			m.overrideTokenAud = "other-client"
		}, nil)
		if !errors.Is(err, authentication.ErrOAuth2TokenExchange) {
			t.Fatalf("err = %v, want ErrOAuth2TokenExchange", err)
		}
	})

	t.Run("wrong_aud_array_rejected", func(t *testing.T) {
		err := runCallback(t, func(m *mockOAuth2Server) {
			m.overrideTokenAud = []string{"other-a", "other-b"}
		}, nil)
		if !errors.Is(err, authentication.ErrOAuth2TokenExchange) {
			t.Fatalf("err = %v, want ErrOAuth2TokenExchange", err)
		}
	})

	t.Run("valid_aud_array_accepted", func(t *testing.T) {
		err := runCallback(t, func(m *mockOAuth2Server) {
			m.overrideTokenAud = []string{"other-client", "client-123"}
		}, nil)
		if err != nil {
			t.Fatalf("expected valid aud array to succeed, got %v", err)
		}
	})

	t.Run("missing_aud_id_token_only_rejected", func(t *testing.T) {
		err := runCallback(t, func(m *mockOAuth2Server) {
			m.omitTokenAud = true
		}, func(p *authentication.OAuth2Provider) {
			p.UserInfoURL = ""
		})
		if !errors.Is(err, authentication.ErrOAuth2TokenExchange) {
			t.Fatalf("err = %v, want ErrOAuth2TokenExchange", err)
		}
	})

	t.Run("expired_exp_rejected", func(t *testing.T) {
		err := runCallback(t, func(m *mockOAuth2Server) {
			m.overrideTokenExp = &expiredExp
		}, nil)
		if !errors.Is(err, authentication.ErrOAuth2TokenExchange) {
			t.Fatalf("err = %v, want ErrOAuth2TokenExchange", err)
		}
	})

	t.Run("within_clock_skew_accepted", func(t *testing.T) {
		err := runCallback(t, func(m *mockOAuth2Server) {
			m.overrideTokenExp = &skewExp
		}, nil)
		if err != nil {
			t.Fatalf("expected within-skew exp to succeed, got %v", err)
		}
	})

	t.Run("missing_exp_id_token_only_rejected", func(t *testing.T) {
		err := runCallback(t, func(m *mockOAuth2Server) {
			m.omitTokenExp = true
		}, func(p *authentication.OAuth2Provider) {
			p.UserInfoURL = ""
		})
		if !errors.Is(err, authentication.ErrOAuth2TokenExchange) {
			t.Fatalf("err = %v, want ErrOAuth2TokenExchange", err)
		}
	})

	t.Run("wrong_iss_rejected", func(t *testing.T) {
		err := runCallback(t, func(m *mockOAuth2Server) {
			m.overrideTokenIss = "https://evil-idp.example"
		}, nil)
		if !errors.Is(err, authentication.ErrOAuth2TokenExchange) {
			t.Fatalf("err = %v, want ErrOAuth2TokenExchange", err)
		}
	})

	t.Run("missing_iss_rejected", func(t *testing.T) {
		err := runCallback(t, func(m *mockOAuth2Server) {
			m.omitTokenIss = true
		}, nil)
		if !errors.Is(err, authentication.ErrOAuth2TokenExchange) {
			t.Fatalf("err = %v, want ErrOAuth2TokenExchange", err)
		}
	})
}
