package authentication_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
)

type jwtFlowUser struct {
	orm.Entity
	ID           int    `json:"id"`
	Email        string `json:"email"`
	PasswordHash string `json:"-" orm:"password_hash"`
	Role         string `json:"role"`
	IsActive     bool   `json:"is_active" orm:"is_active"`
	TokenVersion int    `json:"-" orm:"token_version"`
}

type protectedStubController struct {
	authentication.RequireAuthController
}

func (c *protectedStubController) Index(_ context.Context) error {
	u, ok := authentication.IdentityEntity[jwtFlowUser](c.Request())
	if !ok {
		return authentication.ErrUnauthenticated
	}
	return c.RespondJSON(http.StatusOK, map[string]any{"id": u.ID, "role": u.Role})
}

func TestJWTFlowLifecycleAndRequireAuthController(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "jwtflow.sqlite")
	cfg, err := datasource.ParseDSN("sqlite:///" + dbPath)
	if err != nil {
		t.Fatalf("ParseDSN: %v", err)
	}
	connName := "jwtflow_test"
	if err := datasource.SetConfig(connName, cfg); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	rawConn, err := datasource.Get(connName)
	if err != nil {
		t.Fatalf("datasource.Get: %v", err)
	}
	conn := rawConn.(*database.Connection)
	if _, err := conn.Execute(ctx, `CREATE TABLE jwt_users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		email TEXT NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		role TEXT NOT NULL,
		is_active INTEGER NOT NULL DEFAULT 1,
		token_version INTEGER NOT NULL DEFAULT 1
	)`); err != nil {
		t.Fatalf("create jwt_users: %v", err)
	}
	if err := authentication.EnsureTokenSchema(ctx, conn); err != nil {
		t.Fatalf("EnsureTokenSchema: %v", err)
	}

	users := orm.NewTable[jwtFlowUser](orm.TableConfig{
		Alias:      "JwtUsers",
		Table:      "jwt_users",
		Connection: connName,
	})
	users.AddFinder("active", func(q *orm.Query[jwtFlowUser], _ ...any) (*orm.Query[jwtFlowUser], error) {
		return q.Where(map[string]any{"JwtUsers.is_active": true}), nil
	})

	flow := authentication.NewJWTFlow(users, authentication.JWTFlowConfig{
		Secret: []byte("test-jwt-flow-secret"),
		Finder: "active",
	})
	hash, err := flow.HashPassword("Secret!123")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	u := &jwtFlowUser{Email: "alice@example.com", PasswordHash: hash, Role: "sales", IsActive: true, TokenVersion: 1}
	if err := users.SaveOrFail(ctx, u); err != nil {
		t.Fatalf("SaveOrFail: %v", err)
	}

	// Login + Refresh rotation + Replay detection
	pair, err := flow.Login(ctx, "ALICE@example.com", "Secret!123")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	pair2, err := flow.Refresh(ctx, pair.RefreshToken)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if _, err := flow.Refresh(ctx, pair.RefreshToken); !errors.Is(err, authentication.ErrInvalidRefreshToken) {
		t.Fatalf("replayed refresh err = %v, want ErrInvalidRefreshToken", err)
	}
	if _, err := flow.Refresh(ctx, pair2.RefreshToken); !errors.Is(err, authentication.ErrInvalidRefreshToken) {
		t.Fatalf("revoked family refresh err = %v, want ErrInvalidRefreshToken", err)
	}

	// RequireAuthController rejects unauthenticated (401) and accepts valid Bearer JWT
	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).Connect("/protected", map[string]string{
		"controller": "Protected",
		"action":     "index",
	}, routing.RouteOptions{})
	factory := controller.NewFactory().Register("Protected", func() controller.Controller {
		return &protectedStubController{}
	})
	queue := cakehttp.NewMiddlewareQueue(
		routing.NewRoutingMiddleware(routes),
		authentication.NewMiddleware(flow.ServiceProvider()),
	)

	unauthReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/protected", nil))
	if _, err := queue.RunContext(ctx, unauthReq, factory); !errors.Is(err, authentication.ErrUnauthenticated) {
		t.Fatalf("unauth err = %v, want ErrUnauthenticated", err)
	}

	// By default JWTFlow rejects ?token=, bare tokens, and malformed Bearer prefixes.
	for _, bad := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/protected?token="+pair2.AccessToken, nil),
		func() *http.Request {
			r := httptest.NewRequest(http.MethodGet, "/protected", nil)
			r.Header.Set("Authorization", pair2.AccessToken)
			return r
		}(),
		func() *http.Request {
			r := httptest.NewRequest(http.MethodGet, "/protected", nil)
			r.Header.Set("Authorization", "Bearer"+pair2.AccessToken)
			return r
		}(),
		func() *http.Request {
			r := httptest.NewRequest(http.MethodGet, "/protected", nil)
			r.Header.Set("Authorization", "Bearer   ")
			return r
		}(),
	} {
		if _, err := queue.RunContext(ctx, cakehttp.NewServerRequest(bad), factory); !errors.Is(err, authentication.ErrUnauthenticated) {
			t.Fatalf("expected ErrUnauthenticated for %s %q, got %v", bad.URL.String(), bad.Header.Get("Authorization"), err)
		}
	}

	for _, hdr := range []string{"Bearer " + pair2.AccessToken, "bearer " + pair2.AccessToken, "BEARER\t" + pair2.AccessToken} {
		raw := httptest.NewRequest(http.MethodGet, "/protected", nil)
		raw.Header.Set("Authorization", hdr)
		resp, err := queue.RunContext(ctx, cakehttp.NewServerRequest(raw), factory)
		if err != nil || resp.StatusCode() != http.StatusOK {
			t.Fatalf("header %q = (%v, %v), want 200", hdr, resp, err)
		}
	}

	// Opting into AllowQueryToken enables ?token= while keeping RequirePrefix on headers.
	queryFlow := authentication.NewJWTFlow(users, authentication.JWTFlowConfig{
		Secret:          []byte("test-jwt-flow-secret"),
		Finder:          "active",
		AllowQueryToken: true,
	})
	queryQueue := cakehttp.NewMiddlewareQueue(
		routing.NewRoutingMiddleware(routes),
		authentication.NewMiddleware(queryFlow.ServiceProvider()),
	)
	queryReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/protected?token="+pair2.AccessToken, nil))
	if resp, err := queryQueue.RunContext(ctx, queryReq, factory); err != nil || resp.StatusCode() != http.StatusOK {
		t.Fatalf("AllowQueryToken ?token= = (%v, %v), want 200", resp, err)
	}
	bareWithOptIn := httptest.NewRequest(http.MethodGet, "/protected", nil)
	bareWithOptIn.Header.Set("Authorization", pair2.AccessToken)
	if _, err := queryQueue.RunContext(ctx, cakehttp.NewServerRequest(bareWithOptIn), factory); !errors.Is(err, authentication.ErrUnauthenticated) {
		t.Fatalf("AllowQueryToken bare header err = %v, want ErrUnauthenticated", err)
	}

	rawAuth := httptest.NewRequest(http.MethodGet, "/protected", nil)
	rawAuth.Header.Set("Authorization", "Bearer "+pair2.AccessToken)
	authReq := cakehttp.NewServerRequest(rawAuth)
	resp, err := queue.RunContext(ctx, authReq, factory)
	if err != nil || resp.StatusCode() != http.StatusOK {
		t.Fatalf("auth request = (%v, %v), want 200", resp, err)
	}

	// Logout bumps token_version -> old JWT immediately rejected with 401
	if err := flow.Logout(ctx, u.ID); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := queue.RunContext(ctx, authReq, factory); !errors.Is(err, authentication.ErrUnauthenticated) {
		t.Fatalf("post-logout err = %v, want ErrUnauthenticated", err)
	}
}
