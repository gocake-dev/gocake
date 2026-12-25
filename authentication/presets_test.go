package authentication_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

type presetUser struct {
	orm.Entity
	ID           int    `orm:"id"`
	Email        string `orm:"email"`
	PasswordHash string `orm:"password_hash"`
	APIToken     string `orm:"api_token"`
}

func setupPresetUsersTable(t *testing.T) *orm.Table[presetUser] {
	t.Helper()
	name := "auth_presets_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "auth.sqlite"))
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
	if _, err := conn.Execute(ctx, `CREATE TABLE users (id INTEGER PRIMARY KEY AUTOINCREMENT, email VARCHAR(120) NOT NULL, password_hash VARCHAR(255) NOT NULL, api_token VARCHAR(120) NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	hash, err := (authentication.DefaultPasswordHasher{}).Hash("secret123")
	if err != nil {
		t.Fatal(err)
	}
	users := orm.NewTable[presetUser](orm.TableConfig{Alias: "Users", Table: "users", Connection: name})
	if saved, err := users.Save(ctx, &presetUser{Email: "alice@example.com", PasswordHash: hash, APIToken: "tok-alice"}); err != nil || !saved {
		t.Fatalf("seed user: saved=%v err=%v", saved, err)
	}
	return users
}

func TestWebBearerAndPrefixRouterProviders(t *testing.T) {
	users := setupPresetUsersTable(t)

	provider := authentication.NewPrefixRouterProvider(map[string]authentication.ServiceProvider{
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
	mw := authentication.NewMiddleware(provider)

	// 1. Web login POST authenticates and persists primary key in session.
	session := cakehttp.NewSession(context.Background(), cakehttp.SessionConfig{}, "")
	form := url.Values{"email": {"alice@example.com"}, "password": {"secret123"}}
	hreq := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	hreq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req, err := cakehttp.ReadServerRequest(hreq, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	req = req.WithSession(session)

	var seenID authentication.Identity
	resp, err := mw.Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		raw, _ := r.Attribute("identity")
		seenID, _ = raw.(authentication.Identity)
		return cakehttp.NewResponse().SetBody("ok"), nil
	}))
	if err != nil || resp == nil {
		t.Fatalf("POST /login: resp=%v err=%v", resp, err)
	}
	if seenID == nil || seenID.OriginalData().(*presetUser).Email != "alice@example.com" {
		t.Fatalf("POST /login identity = %v, want alice@example.com", seenID)
	}

	// 2. Subsequent web GET reuses session (no ErrServiceReused!) and resolves fresh user.
	req2 := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/tickets", nil)).WithSession(session)
	var seenID2 authentication.Identity
	if _, err := mw.Process(req2, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		raw, _ := r.Attribute("identity")
		seenID2, _ = raw.(authentication.Identity)
		return cakehttp.NewResponse().SetBody("ok"), nil
	})); err != nil {
		t.Fatalf("GET /tickets with session: %v", err)
	}
	if seenID2 == nil || seenID2.OriginalData().(*presetUser).Email != "alice@example.com" {
		t.Fatalf("GET /tickets session identity = %v", seenID2)
	}

	// 3. Unauthenticated web request returning ErrUnauthenticated redirects to /login?redirect=/tickets.
	reqUnauth := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/tickets", nil))
	respUnauth, err := mw.Process(reqUnauth, cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, authentication.ErrUnauthenticated
	}))
	if err != nil {
		t.Fatalf("unauth web: %v", err)
	}
	if respUnauth.StatusCode() != http.StatusFound || !strings.HasPrefix(respUnauth.Header().Get("Location"), "/login") {
		t.Fatalf("unauth redirect = %d %q", respUnauth.StatusCode(), respUnauth.Header().Get("Location"))
	}

	// 4. API request with valid Bearer token authenticates statelessly (even across repeated calls).
	for range 2 {
		ahreq := httptest.NewRequest(http.MethodGet, "/api/v1/tickets", nil)
		ahreq.Header.Set("Authorization", "Bearer tok-alice")
		areq := cakehttp.NewServerRequest(ahreq)
		var apiID authentication.Identity
		if _, err := mw.Process(areq, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			raw, _ := r.Attribute("identity")
			apiID, _ = raw.(authentication.Identity)
			return cakehttp.NewResponse().SetBody("{}"), nil
		})); err != nil {
			t.Fatalf("GET /api/v1/tickets bearer: %v", err)
		}
		if apiID == nil || apiID.OriginalData().(*presetUser).Email != "alice@example.com" {
			t.Fatalf("bearer identity = %v, want alice@example.com", apiID)
		}
	}

	// 5. API request with session cookie only (no Bearer header) is NOT authenticated by web session.
	apiNoBearer := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/api/v1/tickets", nil)).WithSession(session)
	var noBearerID any
	if _, err := mw.Process(apiNoBearer, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		noBearerID, _ = r.Attribute("identity")
		return cakehttp.NewResponse(), nil
	})); err != nil {
		t.Fatalf("GET /api/v1/tickets without bearer: %v", err)
	}
	if noBearerID != nil {
		t.Fatalf("expected nil identity on /api/ without bearer token, got %v", noBearerID)
	}

	// 6. Bare or concatenated Authorization headers are rejected by RequirePrefix.
	for _, badHdr := range []string{"tok-alice", "Bearertok-alice", "Bearer   "} {
		bhreq := httptest.NewRequest(http.MethodGet, "/api/v1/tickets", nil)
		bhreq.Header.Set("Authorization", badHdr)
		var badID any
		if _, err := mw.Process(cakehttp.NewServerRequest(bhreq), cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			badID, _ = r.Attribute("identity")
			return cakehttp.NewResponse(), nil
		})); err != nil {
			t.Fatalf("header %q err: %v", badHdr, err)
		}
		if badID != nil {
			t.Fatalf("expected nil identity for malformed Authorization %q, got %v", badHdr, badID)
		}
	}
}

type tokenStorePresetUser struct {
	orm.Entity
	ID       int    `orm:"id"`
	Email    string `orm:"email"`
	IsActive bool   `orm:"is_active"`
}

func TestBearerProviderWithTokenStoreMultiTokenAndFinder(t *testing.T) {
	ctx := context.Background()
	name := "auth_presets_tokenstore_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "tokenstore.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(name)
	if err := datasource.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })

	rawConn, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := rawConn.(*database.Connection)
	if _, err := conn.Execute(ctx, `CREATE TABLE ts_users (id INTEGER PRIMARY KEY AUTOINCREMENT, email VARCHAR(120) NOT NULL, is_active INTEGER NOT NULL DEFAULT 1)`); err != nil {
		t.Fatal(err)
	}
	if err := authentication.EnsureTokenSchema(ctx, conn); err != nil {
		t.Fatal(err)
	}

	users := orm.NewTable[tokenStorePresetUser](orm.TableConfig{Alias: "TsUsers", Table: "ts_users", Connection: name})
	users.AddFinder("active", func(q *orm.Query[tokenStorePresetUser], _ ...any) (*orm.Query[tokenStorePresetUser], error) {
		return q.Where(map[string]any{"TsUsers.is_active": true}), nil
	})
	alice := &tokenStorePresetUser{Email: "alice@example.com", IsActive: true}
	bob := &tokenStorePresetUser{Email: "bob@example.com", IsActive: false}
	if err := users.SaveOrFail(ctx, alice); err != nil {
		t.Fatal(err)
	}
	if err := users.SaveOrFail(ctx, bob, orm.WriteZero("is_active")); err != nil {
		t.Fatal(err)
	}

	store := authentication.NewTokenStore(conn)
	tok1, rec1, err := store.Issue(ctx, strconv.Itoa(alice.ID), authentication.TokenPurposeAPIToken, time.Hour, map[string]any{"name": "cli"})
	if err != nil {
		t.Fatal(err)
	}
	tok2, _, err := store.Issue(ctx, strconv.Itoa(alice.ID), authentication.TokenPurposeAPIToken, time.Hour, map[string]any{"name": "ci"})
	if err != nil {
		t.Fatal(err)
	}
	wrongPurposeTok, _, err := store.Issue(ctx, strconv.Itoa(alice.ID), authentication.TokenPurposePasswordReset, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	inactiveTok, _, err := store.Issue(ctx, strconv.Itoa(bob.ID), authentication.TokenPurposeAPIToken, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}

	mw := authentication.NewMiddleware(authentication.NewBearerProvider(users, authentication.BearerAuthConfig{
		UseTokenStore: true,
		Finder:        "active",
	}))
	authenticateHeader := func(hdr string) *tokenStorePresetUser {
		t.Helper()
		hreq := httptest.NewRequest(http.MethodGet, "/api/items", nil)
		if hdr != "" {
			hreq.Header.Set("Authorization", hdr)
		}
		var got *tokenStorePresetUser
		if _, err := mw.Process(cakehttp.NewServerRequest(hreq), cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			if u, ok := authentication.IdentityEntity[tokenStorePresetUser](r); ok {
				got = u
			}
			return cakehttp.NewResponse(), nil
		})); err != nil {
			t.Fatalf("Authenticate(%q): %v", hdr, err)
		}
		return got
	}

	// Both issued API tokens for Alice resolve simultaneously.
	if u := authenticateHeader("Bearer " + tok1); u == nil || u.ID != alice.ID {
		t.Fatalf("tok1 identity = %+v, want Alice", u)
	}
	if u := authenticateHeader("bearer\t" + tok2); u == nil || u.ID != alice.ID {
		t.Fatalf("tok2 identity = %+v, want Alice", u)
	}

	// Wrong purpose, bare token, unknown token, and inactive user (filtered by Finder) all fail.
	for _, rejected := range []string{
		"Bearer " + wrongPurposeTok,
		"Bearer " + inactiveTok,
		"Bearer unknown-token",
		tok1,
		"Bearer" + tok1,
	} {
		if u := authenticateHeader(rejected); u != nil {
			t.Fatalf("expected nil identity for %q, got %+v", rejected, u)
		}
	}

	// Revoking tok1 leaves tok2 working.
	revoked, err := store.RevokeByID(ctx, strconv.Itoa(alice.ID), rec1.ID)
	if err != nil || !revoked {
		t.Fatalf("RevokeByID = (%v, %v), want true", revoked, err)
	}
	if u := authenticateHeader("Bearer " + tok1); u != nil {
		t.Fatalf("revoked tok1 still authenticated: %+v", u)
	}
	if u := authenticateHeader("Bearer " + tok2); u == nil || u.ID != alice.ID {
		t.Fatalf("tok2 after revoking tok1 = %+v, want Alice", u)
	}

	// L7 regression: non-integer UserID in gocake_auth_tokens against an integer
	// user PK returns unauthenticated (nil identity / IdentityNotFound), not a 500 error.
	nonIntTok, _, err := store.Issue(ctx, "usr_not_an_integer", authentication.TokenPurposeAPIToken, time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	if u := authenticateHeader("Bearer " + nonIntTok); u != nil {
		t.Fatalf("expected nil identity for non-integer UserID token, got %+v", u)
	}
}

func TestBearerProviderCustomHeaderAndGluedTokenPrefix(t *testing.T) {
	users := setupPresetUsersTable(t)

	checkAuth := func(cfg authentication.BearerAuthConfig, hdrName, hdrVal string) *presetUser {
		t.Helper()
		mw := authentication.NewMiddleware(authentication.NewBearerProvider(users, cfg))
		hreq := httptest.NewRequest(http.MethodGet, "/api/items", nil)
		hreq.Header.Set(hdrName, hdrVal)
		var got *presetUser
		if _, err := mw.Process(cakehttp.NewServerRequest(hreq), cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			if u, ok := authentication.IdentityEntity[presetUser](r); ok {
				got = u
			}
			return cakehttp.NewResponse(), nil
		})); err != nil {
			t.Fatalf("Process(%s: %q): %v", hdrName, hdrVal, err)
		}
		return got
	}

	// 1. Custom Header ("X-API-Key") with empty TokenPrefix accepts raw X-API-Key: <tok>.
	if u := checkAuth(authentication.BearerAuthConfig{Header: "X-API-Key"}, "X-API-Key", "tok-alice"); u == nil || u.Email != "alice@example.com" {
		t.Fatalf("X-API-Key raw token = %+v, want alice@example.com", u)
	}

	// 2. Glued non-Bearer TokenPrefix ("sk_") works without whitespace after the prefix.
	if u := checkAuth(authentication.BearerAuthConfig{Header: "X-API-Key", TokenPrefix: "sk_"}, "X-API-Key", "sk_tok-alice"); u == nil || u.Email != "alice@example.com" {
		t.Fatalf("X-API-Key glued sk_ prefix = %+v, want alice@example.com", u)
	}
	if u := checkAuth(authentication.BearerAuthConfig{TokenPrefix: "sk_"}, "Authorization", "sk_tok-alice"); u == nil || u.Email != "alice@example.com" {
		t.Fatalf("Authorization glued sk_ prefix = %+v, want alice@example.com", u)
	}

	// 3. Default Authorization Bearer still enforces strict "Bearer <token>" prefix+whitespace,
	// unless AllowUnprefixed is explicitly set.
	if u := checkAuth(authentication.BearerAuthConfig{}, "Authorization", "Bearer tok-alice"); u == nil || u.Email != "alice@example.com" {
		t.Fatalf("Authorization Bearer = %+v, want alice@example.com", u)
	}
	if u := checkAuth(authentication.BearerAuthConfig{}, "Authorization", "tok-alice"); u != nil {
		t.Fatalf("expected strict Bearer default to reject bare token, got %+v", u)
	}
	if u := checkAuth(authentication.BearerAuthConfig{AllowUnprefixed: true}, "Authorization", "tok-alice"); u == nil || u.Email != "alice@example.com" {
		t.Fatalf("AllowUnprefixed bare token = %+v, want alice@example.com", u)
	}
}
