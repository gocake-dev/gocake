package authn

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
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
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/mailer"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
)

func TestAuthnSamples(t *testing.T) {
	svc := NewTokenService(map[string]map[string]any{
		"secret-token": {"id": 42, "email": "ada@example.com"},
	})
	raw := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	raw.Header.Set("Authorization", "Bearer secret-token")
	req := cakehttp.NewServerRequest(raw)
	res, err := svc.Authenticate(req)
	if err != nil || !res.IsValid() {
		t.Fatalf("Authenticate: res=%+v err=%v", res, err)
	}
}

func TestOAuth2Samples(t *testing.T) {
	prevBase := routing.FullBaseURL()
	t.Cleanup(func() { _ = routing.SetFullBaseURL(prevBase) })
	if err := routing.SetFullBaseURL("https://app.example.com"); err != nil {
		t.Fatal(err)
	}
	prevSalt, _ := utility.Salt()
	t.Cleanup(func() {
		if prevSalt != "" {
			utility.SetSalt(prevSalt)
		}
	})
	utility.SetSalt("docs-sample-oauth2-salt-0123456789abcdef")

	var expectedChallenge string
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != expectedChallenge {
				http.Error(w, "pkce mismatch", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "sample-access-token", "token_type": "Bearer"})
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer sample-access-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"sub":"g-sample-1","email":"ada@example.com","email_verified":true,"name":"Ada"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer idp.Close()

	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		connName := "docs_authn_" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
		cfg, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		datasource.Drop(connName)
		if err := datasource.SetConfig(connName, cfg); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(connName) })

		raw, err := datasource.Get(connName)
		if err != nil {
			t.Fatal(err)
		}
		conn := raw.(*database.Connection)
		adapter, err := migrations.NewAdapter(conn, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := migrations.NewTable("users", nil, adapter).
			AddColumn("email", migrations.TypeString, migrations.Options{"limit": 255, "null": false}).
			AddColumn("password_hash", migrations.TypeString, migrations.Options{"limit": 255, "null": true}).
			AddColumn("api_token", migrations.TypeString, migrations.Options{"limit": 255, "null": true}).
			Create(ctx); err != nil {
			t.Fatalf("%s create users: %v", kind, err)
		}

		mig := migrations.NewMigrations(migrations.Options{"connection": connName}, OAuth2Migrations(), nil)
		if ok, err := mig.Migrate(ctx, nil); err != nil || !ok {
			t.Fatalf("%s migrate: ok=%v err=%v", kind, ok, err)
		}

		users := orm.NewTable[User](orm.TableConfig{Alias: "Users", Table: "users", Connection: connName})
		provider, client, err := NewOAuth2ServiceProvider(users, "cid", "csec")
		if err != nil {
			t.Fatal(err)
		}
		google, ok := client.Provider("google")
		if !ok {
			t.Fatal("missing google provider")
		}
		google.AuthURL = idp.URL + "/authorize"
		google.TokenURL = idp.URL + "/token"
		google.UserInfoURL = idp.URL + "/userinfo"
		if err := client.AddProvider(google); err != nil {
			t.Fatal(err)
		}

		mw := authentication.NewMiddleware(provider)
		store := cakehttp.NewMemorySessionHandler()

		startReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "https://app.example.com/auth/google?redirect=/home", nil))
		startResp := cakehttp.NewResponse()
		authURL, err := client.BeginAuth(startReq, startResp, "google")
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(authURL)
		expectedChallenge = u.Query().Get("code_challenge")

		var stateCookie *http.Cookie
		for _, c := range startResp.Cookies() {
			if c.Name == authentication.DefaultOAuth2StateCookieName {
				stateCookie = c
			}
		}
		if stateCookie == nil {
			t.Fatal("missing state cookie")
		}

		sess := cakehttp.NewSession(ctx, cakehttp.SessionConfig{Handler: store}, "")
		cbReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "https://app.example.com/auth/google/callback?code=c1&state="+url.QueryEscape(u.Query().Get("state")), nil)).
			WithSession(sess).
			WithCookies(map[string]string{stateCookie.Name: stateCookie.Value})
		var loggedIn *User
		if _, err := mw.Process(cbReq, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			rawID, _ := r.Attribute("identity")
			loggedIn = rawID.(authentication.Identity).OriginalData().(*User)
			return cakehttp.NewResponse().SetBody("ok"), nil
		})); err != nil {
			t.Fatalf("%s callback: %v", kind, err)
		}
		if loggedIn == nil || loggedIn.Email != "ada@example.com" {
			t.Fatalf("%s loggedIn = %+v", kind, loggedIn)
		}
	})
}

func TestAccountFlowSamples(t *testing.T) {
	ctx := context.Background()
	dsName := "doc_authn_flows"
	cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "authn.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(dsName)
	if err := datasource.SetConfig(dsName, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(dsName) })

	rawConn, err := datasource.Get(dsName)
	if err != nil {
		t.Fatal(err)
	}
	conn := rawConn.(*database.Connection)
	if _, err := conn.Execute(ctx, `CREATE TABLE users (id INTEGER PRIMARY KEY AUTOINCREMENT, email VARCHAR(255) NOT NULL, password_hash VARCHAR(255) NOT NULL, email_verified_at DATETIME NULL)`); err != nil {
		t.Fatal(err)
	}
	if err := jobs.EnsureSchema(ctx, conn); err != nil {
		t.Fatal(err)
	}

	users := orm.NewTable[AccountUser](orm.TableConfig{Alias: "Users", Table: "users", Connection: dsName})
	user := &AccountUser{Email: "ada@example.com", PasswordHash: "old"}
	if ok, err := users.Save(ctx, user); err != nil || !ok {
		t.Fatal(err)
	}

	prevBase := routing.FullBaseURL()
	t.Cleanup(func() { _ = routing.SetFullBaseURL(prevBase) })
	if err := routing.SetFullBaseURL("https://app.example.com"); err != nil {
		t.Fatal(err)
	}

	tr := mailer.NewMemoryTransport()
	reg := jobs.NewRegistry()
	var invalidated string
	_, flows, err := SetupAccountFlows(ctx, conn, users, tr, reg, func(_ context.Context, userID string) error {
		invalidated = userID
		return nil
	})
	if err != nil {
		t.Fatalf("SetupAccountFlows: %v", err)
	}

	if err := flows.RequestPasswordReset(ctx, "ada@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.NewWorker(conn, reg).ProcessAll(ctx); err != nil {
		t.Fatal(err)
	}
	tr.AssertCount(t, 1)

	body := tr.Last().GetBodyText()
	idx := strings.Index(body, "https://app.example.com/reset-password?token=")
	if idx < 0 {
		t.Fatalf("missing reset link in %q", body)
	}
	u, err := url.Parse(strings.Fields(body[idx:])[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := flows.CompletePasswordReset(ctx, u.Query().Get("token"), "new-password-123"); err != nil {
		t.Fatalf("CompletePasswordReset: %v", err)
	}
	if invalidated == "" {
		t.Fatal("expected session invalidator callback to run")
	}
}
