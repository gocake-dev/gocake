package authentication_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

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
}
