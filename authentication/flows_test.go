package authentication_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/mailer"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
)

type flowTestUser struct {
	orm.Entity
	ID              int        `orm:"id"`
	Email           string     `orm:"email"`
	PasswordHash    string     `orm:"password_hash"`
	EmailVerifiedAt *time.Time `orm:"email_verified_at"`
}

func setupFlowTestDB(t *testing.T, kind, dsn string) (*database.Connection, *orm.Table[flowTestUser]) {
	t.Helper()
	dsName := fmt.Sprintf("auth_flows_%s_%s", strings.ReplaceAll(t.Name(), "/", "_"), kind)
	cfg, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(dsName)
	if err := datasource.SetConfig(dsName, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(dsName) })

	raw, err := datasource.Get(dsName)
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*database.Connection)
	ctx := context.Background()

	adapter, err := migrations.NewAdapter(conn, migrations.DefaultSchemaTable)
	if err != nil {
		t.Fatal(err)
	}
	var tbl *migrations.Table
	if adapter.AdapterType() == "sqlite" {
		tbl = migrations.NewTable("users", nil, adapter)
	} else {
		tbl = migrations.NewTable("users", migrations.Options{"id": false, "primary_key": "id"}, adapter).
			AddColumn("id", migrations.TypeBigInteger, migrations.Options{"identity": true, "null": false})
	}
	err = tbl.
		AddColumn("email", migrations.TypeString, migrations.Options{"limit": 255, "null": false}).
		AddColumn("password_hash", migrations.TypeString, migrations.Options{"limit": 255, "null": false}).
		AddColumn("email_verified_at", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": true}).
		AddIndex([]string{"email"}, migrations.Options{"unique": true}).
		Create(ctx)
	if err != nil {
		t.Fatalf("create users table: %v", err)
	}

	if err := authentication.EnsureTokenSchema(ctx, conn); err != nil {
		t.Fatalf("EnsureTokenSchema: %v", err)
	}

	users := orm.NewTable[flowTestUser](orm.TableConfig{
		Alias:      "Users",
		Table:      "users",
		Connection: dsName,
	})
	return conn, users
}

func extractTokenFromMessage(t *testing.T, msg *mailer.Message, wantPrefix string) string {
	t.Helper()
	if msg == nil {
		t.Fatal("expected sent message, got nil")
	}
	body := msg.GetBodyText()
	idx := strings.Index(body, wantPrefix)
	if idx < 0 {
		t.Fatalf("email body %q does not contain expected URL prefix %q", body, wantPrefix)
	}
	rawURL := strings.Fields(body[idx:])[0]
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse link %q: %v", rawURL, err)
	}
	tok := u.Query().Get("token")
	if tok == "" {
		t.Fatalf("missing token query parameter in %q", rawURL)
	}
	return tok
}

func TestFlowServiceEmailVerification3DB(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, users := setupFlowTestDB(t, kind, dsn)

		hash, err := (authentication.DefaultPasswordHasher{}).Hash("initial-pass-123")
		if err != nil {
			t.Fatal(err)
		}
		user := &flowTestUser{Email: "alice@example.com", PasswordHash: hash}
		if ok, err := users.Save(ctx, user); err != nil || !ok {
			t.Fatalf("save user: ok=%v err=%v", ok, err)
		}

		tr := mailer.NewMemoryTransport()
		store := authentication.NewTokenStore(conn)
		adapter := authentication.NewORMFlowUserAdapter(users, authentication.ORMFlowUserConfig{})
		flows := authentication.NewFlowService(authentication.FlowConfig{
			Tokens:    store,
			Users:     adapter,
			Transport: tr,
			FromEmail: "noreply@example.com",
			BaseURL:   "https://app.example.com",
		})

		if err := flows.RequestEmailVerification(ctx, fmt.Sprint(user.ID), user.Email); err != nil {
			t.Fatalf("RequestEmailVerification: %v", err)
		}
		tr.AssertCount(t, 1)
		tr.AssertSentTo(t, "alice@example.com")

		rawToken := extractTokenFromMessage(t, tr.Last(), "https://app.example.com/verify-email?token=")

		// Cross-purpose use as password reset must fail without consuming the verify token.
		if err := flows.CompletePasswordReset(ctx, rawToken, "new-secret-123"); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("cross-purpose reset err = %v, want ErrInvalidOrExpiredToken", err)
		}

		// Confirm verification marks user verified.
		if err := flows.ConfirmEmailVerification(ctx, rawToken); err != nil {
			t.Fatalf("ConfirmEmailVerification: %v", err)
		}

		reloaded, err := adapter.FindUserByEmail(ctx, "alice@example.com")
		if err != nil || reloaded == nil || !reloaded.EmailVerified {
			t.Fatalf("reloaded user = %+v err=%v; want EmailVerified=true", reloaded, err)
		}

		// Replay fails with ErrInvalidOrExpiredToken.
		if err := flows.ConfirmEmailVerification(ctx, rawToken); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("replay ConfirmEmailVerification err = %v, want ErrInvalidOrExpiredToken", err)
		}
	})
}

func TestFlowServicePasswordResetAndConcurrency3DB(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, users := setupFlowTestDB(t, kind, dsn)

		hasher, err := authentication.NewDefaultPasswordHasher(4)
		if err != nil {
			t.Fatal(err)
		}
		oldHash, err := hasher.Hash("old-password-123")
		if err != nil {
			t.Fatal(err)
		}
		user := &flowTestUser{Email: "bob@example.com", PasswordHash: oldHash}
		if ok, err := users.Save(ctx, user); err != nil || !ok {
			t.Fatalf("save user: ok=%v err=%v", ok, err)
		}

		var invalidatedMu sync.Mutex
		var invalidatedIDs []string
		invalidator := authentication.SessionInvalidatorFunc(func(_ context.Context, userID string) error {
			invalidatedMu.Lock()
			defer invalidatedMu.Unlock()
			invalidatedIDs = append(invalidatedIDs, userID)
			return nil
		})

		tr := mailer.NewMemoryTransport()
		store := authentication.NewTokenStore(conn)
		adapter := authentication.NewORMFlowUserAdapter(users, authentication.ORMFlowUserConfig{})
		flows := authentication.NewFlowService(authentication.FlowConfig{
			Tokens:             store,
			Users:              adapter,
			PasswordHasher:     hasher,
			SessionInvalidator: invalidator,
			Transport:          tr,
			FromEmail:          "noreply@example.com",
			BaseURL:            "https://app.example.com",
			ResetPath:          "/auth/reset",
		})

		if err := flows.RequestPasswordReset(ctx, "bob@example.com"); err != nil {
			t.Fatalf("RequestPasswordReset: %v", err)
		}
		tr.AssertCount(t, 1)
		tr.AssertSentTo(t, "bob@example.com")

		rawToken := extractTokenFromMessage(t, tr.Last(), "https://app.example.com/auth/reset?token=")

		const workers = 10
		start := make(chan struct{})
		var wg sync.WaitGroup
		var successes atomic.Int32
		var invalid atomic.Int32

		for range workers {
			wg.Go(func() {
				<-start
				err := flows.CompletePasswordReset(ctx, rawToken, "new-secure-password-456")
				switch {
				case err == nil:
					successes.Add(1)
				case errors.Is(err, authentication.ErrInvalidOrExpiredToken):
					invalid.Add(1)
				default:
					t.Errorf("unexpected CompletePasswordReset error: %v", err)
				}
			})
		}
		close(start)
		wg.Wait()

		if successes.Load() != 1 || invalid.Load() != workers-1 {
			t.Fatalf("concurrent CompletePasswordReset: successes=%d invalid=%d, want 1 and %d",
				successes.Load(), invalid.Load(), workers-1)
		}

		invalidatedMu.Lock()
		invCopy := append([]string(nil), invalidatedIDs...)
		invalidatedMu.Unlock()
		if len(invCopy) != 1 || invCopy[0] != fmt.Sprint(user.ID) {
			t.Fatalf("invalidatedIDs = %v, want [%d]", invCopy, user.ID)
		}

		// PasswordIdentifier rejects old password and accepts the new password.
		pwID := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{
			UsernameFields: []string{"email"},
			PasswordField:  "password_hash",
			Resolver:       authentication.NewOrmResolver(users),
			PasswordHasher: hasher,
		})
		if got, err := pwID.Identify(ctx, map[string]string{
			"username": "bob@example.com",
			"password": "old-password-123",
		}); got != nil || err != nil {
			t.Fatalf("old password still accepted: got=%v err=%v", got, err)
		}
		if got, err := pwID.Identify(ctx, map[string]string{
			"username": "bob@example.com",
			"password": "new-secure-password-456",
		}); got == nil || err != nil {
			t.Fatalf("new password rejected: got=%v err=%v", got, err)
		}
	})
}

func TestFlowServiceAntiEnumeration(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, users := setupFlowTestDB(t, kind, dsn)

		hasher := &recordingHasher{ok: false}
		tr := mailer.NewMemoryTransport()
		store := authentication.NewTokenStore(conn)
		flows := authentication.NewFlowService(authentication.FlowConfig{
			Tokens:         store,
			Users:          authentication.NewORMFlowUserAdapter(users, authentication.ORMFlowUserConfig{}),
			PasswordHasher: hasher,
			Transport:      tr,
			BaseURL:        "https://app.example.com",
		})

		if err := flows.RequestPasswordReset(ctx, "nobody@example.com"); err != nil {
			t.Fatalf("unknown email RequestPasswordReset err = %v, want nil", err)
		}
		tr.AssertNotSent(t)
		if len(hasher.checks) != 1 {
			t.Fatalf("expected dummy password check on unknown email, got %d checks", len(hasher.checks))
		}

		// Ensure zero token rows were written for unknown email.
		rows, err := conn.Query(ctx, "SELECT COUNT(*) FROM "+conn.QuoteIdentifier(authentication.DefaultTokenTable))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var count int
		if rows.Next() {
			if err := rows.Scan(&count); err != nil {
				t.Fatal(err)
			}
		}
		if count != 0 {
			t.Fatalf("token rows = %d, want 0", count)
		}
	})
}

func TestFlowServiceBaseURLEnforcementAndNoHostHeaderInjection(t *testing.T) {
	ctx := context.Background()
	conn, users := setupFlowTestDB(t, "sqlite", "sqlite:///"+t.TempDir()+"/base.sqlite")

	store := authentication.NewTokenStore(conn)
	user := &flowTestUser{Email: "carol@example.com", PasswordHash: "hash"}
	if ok, err := users.Save(ctx, user); err != nil || !ok {
		t.Fatal(err)
	}

	prevFullBase := routing.FullBaseURL()
	t.Cleanup(func() { _ = routing.SetFullBaseURL(prevFullBase) })
	_ = routing.SetFullBaseURL("")

	prevAppBase := core.AppConfig().Read("App.fullBaseUrl")
	t.Cleanup(func() { _ = core.AppConfig().Write("App.fullBaseUrl", prevAppBase) })
	_ = core.AppConfig().Write("App.fullBaseUrl", "")

	tr := mailer.NewMemoryTransport()
	flows := authentication.NewFlowService(authentication.FlowConfig{
		Tokens:    store,
		Users:     authentication.NewORMFlowUserAdapter(users, authentication.ORMFlowUserConfig{}),
		Transport: tr,
	})

	// Must fail loudly when BaseURL, routing.FullBaseURL(), and App.fullBaseUrl are all empty.
	if err := flows.RequestEmailVerification(ctx, fmt.Sprint(user.ID), user.Email); !errors.Is(err, authentication.ErrMissingBaseURL) {
		t.Fatalf("RequestEmailVerification without BaseURL err = %v, want ErrMissingBaseURL", err)
	}
	if err := flows.RequestPasswordReset(ctx, "carol@example.com"); !errors.Is(err, authentication.ErrMissingBaseURL) {
		t.Fatalf("RequestPasswordReset without BaseURL err = %v, want ErrMissingBaseURL", err)
	}
	tr.AssertNotSent(t)

	// Configure routing.SetFullBaseURL and simulate an HTTP request carrying an untrusted Host header.
	if err := routing.SetFullBaseURL("https://trusted.example.com"); err != nil {
		t.Fatal(err)
	}
	rawReq := httptest.NewRequest(http.MethodPost, "http://evil.attacker.test/password-reset", nil)
	rawReq.Host = "evil.attacker.test"
	rawReq.Header.Set("X-Forwarded-Host", "evil.attacker.test")
	req := cakehttp.NewServerRequest(rawReq)

	if err := flows.RequestPasswordReset(req.Context(), "carol@example.com"); err != nil {
		t.Fatalf("RequestPasswordReset with routing.FullBaseURL: %v", err)
	}
	tr.AssertCount(t, 1)
	if strings.Contains(tr.Last().GetBodyText(), "evil.attacker.test") {
		t.Fatalf("Host header leaked into reset link: %s", tr.Last().GetBodyText())
	}
	_ = extractTokenFromMessage(t, tr.Last(), "https://trusted.example.com/reset-password?token=")

	// Fallback to App.fullBaseUrl when routing.FullBaseURL() is empty.
	tr.Reset()
	_ = routing.SetFullBaseURL("")
	_ = core.AppConfig().Write("App.fullBaseUrl", "https://config.example.com/")
	if err := flows.RequestEmailVerification(ctx, fmt.Sprint(user.ID), user.Email); err != nil {
		t.Fatalf("RequestEmailVerification with App.fullBaseUrl: %v", err)
	}
	_ = extractTokenFromMessage(t, tr.Last(), "https://config.example.com/verify-email?token=")
}

func TestFlowServiceTokenExpiryTamperingAndPasswordPolicy(t *testing.T) {
	ctx := context.Background()
	conn, users := setupFlowTestDB(t, "sqlite", "sqlite:///"+t.TempDir()+"/policy.sqlite")

	var mu sync.Mutex
	now := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(d)
	}

	user := &flowTestUser{Email: "dave@example.com", PasswordHash: "old"}
	if ok, err := users.Save(ctx, user); err != nil || !ok {
		t.Fatal(err)
	}

	tr := mailer.NewMemoryTransport()
	store := authentication.NewTokenStore(conn, authentication.WithTokenClock(clock))
	flows := authentication.NewFlowService(authentication.FlowConfig{
		Tokens:            store,
		Users:             authentication.NewORMFlowUserAdapter(users, authentication.ORMFlowUserConfig{}),
		PasswordMinLength: 10,
		Transport:         tr,
		BaseURL:           "https://app.example.com",
		ResetTTL:          30 * time.Minute,
	})

	if err := flows.RequestPasswordReset(ctx, "dave@example.com"); err != nil {
		t.Fatal(err)
	}
	rawToken := extractTokenFromMessage(t, tr.Last(), "https://app.example.com/reset-password?token=")

	// Empty or short password must fail validation WITHOUT consuming the token.
	if err := flows.CompletePasswordReset(ctx, rawToken, "   "); !errors.Is(err, authentication.ErrInvalidPassword) {
		t.Fatalf("empty password err = %v, want ErrInvalidPassword", err)
	}
	if err := flows.CompletePasswordReset(ctx, rawToken, "short"); !errors.Is(err, authentication.ErrInvalidPassword) {
		t.Fatalf("short password err = %v, want ErrInvalidPassword", err)
	}

	// Tampered token fails.
	if err := flows.CompletePasswordReset(ctx, "tampered-token", "valid-password-123"); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
		t.Fatalf("tampered token err = %v, want ErrInvalidOrExpiredToken", err)
	}

	// Token is still valid after rejected password policy attempts, until it expires.
	advance(31 * time.Minute)
	if err := flows.CompletePasswordReset(ctx, rawToken, "valid-password-123"); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
		t.Fatalf("expired token err = %v, want ErrInvalidOrExpiredToken", err)
	}
}

func TestFlowServiceAsyncJobsDelivery3DB(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, users := setupFlowTestDB(t, kind, dsn)
		if err := jobs.EnsureSchema(ctx, conn); err != nil {
			t.Fatalf("jobs.EnsureSchema: %v", err)
		}

		user := &flowTestUser{Email: "eve@example.com", PasswordHash: "hash"}
		if ok, err := users.Save(ctx, user); err != nil || !ok {
			t.Fatal(err)
		}

		tr := mailer.NewMemoryTransport()
		store := authentication.NewTokenStore(conn)
		queue := jobs.NewQueue(conn)
		flows := authentication.NewFlowService(authentication.FlowConfig{
			Tokens:    store,
			Users:     authentication.NewORMFlowUserAdapter(users, authentication.ORMFlowUserConfig{}),
			Transport: tr,
			FromEmail: "noreply@example.com",
			Queue:     queue,
			BaseURL:   "https://app.example.com",
		})

		if err := flows.RequestEmailVerification(ctx, fmt.Sprint(user.ID), user.Email); err != nil {
			t.Fatalf("RequestEmailVerification async: %v", err)
		}
		if err := flows.RequestPasswordReset(ctx, user.Email); err != nil {
			t.Fatalf("RequestPasswordReset async: %v", err)
		}

		// Emails are queued in DB and not yet sent before the worker processes them.
		tr.AssertNotSent(t)

		reg := jobs.NewRegistry()
		flows.RegisterEmailJob(reg)
		worker := jobs.NewWorker(conn, reg)
		processed, err := worker.ProcessAll(ctx)
		if err != nil || processed != 2 {
			t.Fatalf("ProcessAll = %d, %v; want 2, nil", processed, err)
		}

		tr.AssertCount(t, 2)
		tr.AssertSentTo(t, "eve@example.com")
		msgs := tr.Messages()
		verifyTok := extractTokenFromMessage(t, msgs[0], "https://app.example.com/verify-email?token=")
		resetTok := extractTokenFromMessage(t, msgs[1], "https://app.example.com/reset-password?token=")

		if err := flows.ConfirmEmailVerification(ctx, verifyTok); err != nil {
			t.Fatalf("ConfirmEmailVerification: %v", err)
		}
		if err := flows.CompletePasswordReset(ctx, resetTok, "async-new-pass-789"); err != nil {
			t.Fatalf("CompletePasswordReset: %v", err)
		}
	})
}

type boolVerifiedUser struct {
	orm.Entity
	ID            int    `orm:"id"`
	Email         string `orm:"email"`
	Password      string `orm:"password"`
	EmailVerified bool   `orm:"email_verified"`
}

func TestFlowServiceMailerBuildersAndBoolVerified(t *testing.T) {
	ctx := context.Background()
	dsName := "auth_flows_bool_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN("sqlite:///" + t.TempDir() + "/bool.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(dsName)
	if err := datasource.SetConfig(dsName, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(dsName) })

	raw, err := datasource.Get(dsName)
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*database.Connection)
	if _, err := conn.Execute(ctx, `CREATE TABLE users (id INTEGER PRIMARY KEY AUTOINCREMENT, email VARCHAR(255) NOT NULL, password VARCHAR(255) NOT NULL, email_verified BOOLEAN NOT NULL DEFAULT 0)`); err != nil {
		t.Fatal(err)
	}
	if err := authentication.EnsureTokenSchema(ctx, conn); err != nil {
		t.Fatal(err)
	}

	users := orm.NewTable[boolVerifiedUser](orm.TableConfig{Alias: "BoolUsers", Table: "users", Connection: dsName})
	user := &boolVerifiedUser{Email: "frank@example.com", Password: "old"}
	if ok, err := users.Save(ctx, user); err != nil || !ok {
		t.Fatal(err)
	}

	tr := mailer.NewMemoryTransport()
	m, err := mailer.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetTransport(tr); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetFrom("auth@example.com", "Auth"); err != nil {
		t.Fatal(err)
	}

	policyErr := errors.New("needs digit")
	flows := authentication.NewFlowService(authentication.FlowConfig{
		Tokens: authentication.NewTokenStore(conn),
		Users:  authentication.NewORMFlowUserAdapter(users, authentication.ORMFlowUserConfig{}),
		Mailer: m,
		PasswordValidator: func(pw string) error {
			if !strings.ContainsAny(pw, "0123456789") {
				return policyErr
			}
			return nil
		},
		BaseURL: "https://app.example.com",
		VerifyEmailBuilder: func(email, link, rawToken string) (string, string, string) {
			return "Confirm " + email, "Verify: " + link, "<p>Verify: " + link + "</p>"
		},
		ResetEmailBuilder: func(email, link, rawToken string) (string, string, string) {
			return "Reset " + email, "Reset: " + link, "<p>Reset: " + link + "</p>"
		},
	})

	// Empty email looks up user via FindUserByID.
	if err := flows.RequestEmailVerification(ctx, fmt.Sprint(user.ID), ""); err != nil {
		t.Fatalf("RequestEmailVerification lookup: %v", err)
	}
	tr.AssertCount(t, 1)
	tr.AssertSubjectContains(t, "Confirm frank@example.com")
	tr.AssertHTMLBodyContains(t, "<p>Verify: https://app.example.com/verify-email?token=")
	vTok := extractTokenFromMessage(t, tr.Last(), "https://app.example.com/verify-email?token=")
	if err := flows.ConfirmEmailVerification(ctx, vTok); err != nil {
		t.Fatalf("ConfirmEmailVerification: %v", err)
	}
	reloaded, err := users.Get(ctx, user.ID)
	if err != nil || !reloaded.EmailVerified {
		t.Fatalf("expected EmailVerified=true, got %+v err=%v", reloaded, err)
	}

	// Custom password validator and >72 byte password check preserve reset token.
	if err := flows.RequestPasswordReset(ctx, "frank@example.com"); err != nil {
		t.Fatal(err)
	}
	rTok := extractTokenFromMessage(t, tr.Last(), "https://app.example.com/reset-password?token=")
	if err := flows.CompletePasswordReset(ctx, rTok, "nodigits"); !errors.Is(err, policyErr) {
		t.Fatalf("validator err = %v, want policyErr", err)
	}
	if err := flows.CompletePasswordReset(ctx, rTok, strings.Repeat("a1", 40)); !errors.Is(err, authentication.ErrPasswordTooLong) {
		t.Fatalf("long password err = %v, want ErrPasswordTooLong", err)
	}
	if err := flows.CompletePasswordReset(ctx, rTok, "validpass1"); err != nil {
		t.Fatalf("CompletePasswordReset after rejected passwords: %v", err)
	}
}

func TestFlowServiceEmailVerificationEmailBinding3DB(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, users := setupFlowTestDB(t, kind, dsn)

		hash, err := (authentication.DefaultPasswordHasher{}).Hash("initial-pass-123")
		if err != nil {
			t.Fatal(err)
		}
		user := &flowTestUser{Email: "alice@example.com", PasswordHash: hash}
		if ok, err := users.Save(ctx, user); err != nil || !ok {
			t.Fatalf("save user: ok=%v err=%v", ok, err)
		}

		tr := mailer.NewMemoryTransport()
		store := authentication.NewTokenStore(conn)
		adapter := authentication.NewORMFlowUserAdapter(users, authentication.ORMFlowUserConfig{})
		flows := authentication.NewFlowService(authentication.FlowConfig{
			Tokens:    store,
			Users:     adapter,
			Transport: tr,
			FromEmail: "noreply@example.com",
			BaseURL:   "https://app.example.com",
		})

		if err := flows.RequestEmailVerification(ctx, fmt.Sprint(user.ID), "alice@example.com"); err != nil {
			t.Fatalf("RequestEmailVerification: %v", err)
		}
		oldTok := extractTokenFromMessage(t, tr.Last(), "https://app.example.com/verify-email?token=")

		// User changes email before redeeming the old verification token.
		user.Email = "bob@example.com"
		if ok, err := users.Save(ctx, user); err != nil || !ok {
			t.Fatalf("update user email: ok=%v err=%v", ok, err)
		}

		if err := flows.ConfirmEmailVerification(ctx, oldTok); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("ConfirmEmailVerification with stale email token = %v, want ErrInvalidOrExpiredToken", err)
		}

		reloaded, err := adapter.FindUserByID(ctx, fmt.Sprint(user.ID))
		if err != nil || reloaded == nil || reloaded.EmailVerified {
			t.Fatalf("user should NOT be verified after stale email token: user=%+v err=%v", reloaded, err)
		}

		// Issuing a new token with mixed case for the current email succeeds.
		if err := flows.RequestEmailVerification(ctx, fmt.Sprint(user.ID), "Bob@Example.com"); err != nil {
			t.Fatalf("RequestEmailVerification current email: %v", err)
		}
		newTok := extractTokenFromMessage(t, tr.Last(), "https://app.example.com/verify-email?token=")
		if err := flows.ConfirmEmailVerification(ctx, newTok); err != nil {
			t.Fatalf("ConfirmEmailVerification current email: %v", err)
		}
		reloaded, err = adapter.FindUserByID(ctx, fmt.Sprint(user.ID))
		if err != nil || reloaded == nil || !reloaded.EmailVerified {
			t.Fatalf("user should be verified after current email token: user=%+v err=%v", reloaded, err)
		}
	})
}

func TestFlowServicePasswordResetRevokesAllUserTokens3DB(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn, users := setupFlowTestDB(t, kind, dsn)

		hasher, err := authentication.NewDefaultPasswordHasher(4)
		if err != nil {
			t.Fatal(err)
		}
		oldHash, err := hasher.Hash("old-password-123")
		if err != nil {
			t.Fatal(err)
		}
		user := &flowTestUser{Email: "carol@example.com", PasswordHash: oldHash}
		if ok, err := users.Save(ctx, user); err != nil || !ok {
			t.Fatalf("save user: ok=%v err=%v", ok, err)
		}
		other := &flowTestUser{Email: "dave@example.com", PasswordHash: oldHash}
		if ok, err := users.Save(ctx, other); err != nil || !ok {
			t.Fatalf("save other user: ok=%v err=%v", ok, err)
		}

		tr := mailer.NewMemoryTransport()
		store := authentication.NewTokenStore(conn)
		adapter := authentication.NewORMFlowUserAdapter(users, authentication.ORMFlowUserConfig{})
		flows := authentication.NewFlowService(authentication.FlowConfig{
			Tokens:         store,
			Users:          adapter,
			PasswordHasher: hasher,
			Transport:      tr,
			FromEmail:      "noreply@example.com",
			BaseURL:        "https://app.example.com",
		})

		userID := fmt.Sprint(user.ID)
		otherID := fmt.Sprint(other.ID)

		apiRaw, _, err := store.Issue(ctx, userID, authentication.TokenPurposeAPIToken, 24*time.Hour, nil)
		if err != nil {
			t.Fatalf("issue api token: %v", err)
		}
		verifyRaw, _, err := store.Issue(ctx, userID, authentication.TokenPurposeEmailVerify, 24*time.Hour, map[string]any{"email": user.Email})
		if err != nil {
			t.Fatalf("issue verify token: %v", err)
		}
		otherAPIRaw, _, err := store.Issue(ctx, otherID, authentication.TokenPurposeAPIToken, 24*time.Hour, nil)
		if err != nil {
			t.Fatalf("issue other api token: %v", err)
		}

		if err := flows.RequestPasswordReset(ctx, user.Email); err != nil {
			t.Fatalf("RequestPasswordReset: %v", err)
		}
		resetRaw := extractTokenFromMessage(t, tr.Last(), "https://app.example.com/reset-password?token=")

		if err := flows.CompletePasswordReset(ctx, resetRaw, "brand-new-pass-456"); err != nil {
			t.Fatalf("CompletePasswordReset: %v", err)
		}

		if _, err := store.Verify(ctx, authentication.TokenPurposeAPIToken, apiRaw); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("user API token after password reset = %v, want ErrInvalidOrExpiredToken", err)
		}
		if _, err := store.Consume(ctx, authentication.TokenPurposeEmailVerify, verifyRaw); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("user verify token after password reset = %v, want ErrInvalidOrExpiredToken", err)
		}
		if _, err := store.Verify(ctx, authentication.TokenPurposeAPIToken, otherAPIRaw); err != nil {
			t.Fatalf("other user API token should remain valid, got %v", err)
		}
	})
}

type failingFlowTransport struct {
	err error
}

func (f failingFlowTransport) Send(context.Context, *mailer.Message) (mailer.SendResult, error) {
	return mailer.SendResult{}, f.err
}

type stubFlowUserAdapter struct {
	user *authentication.FlowUser
	err  error
}

func (a stubFlowUserAdapter) FindUserByEmail(context.Context, string) (*authentication.FlowUser, error) {
	return a.user, a.err
}

func (a stubFlowUserAdapter) FindUserByID(context.Context, string) (*authentication.FlowUser, error) {
	return a.user, a.err
}

func (a stubFlowUserAdapter) MarkEmailVerified(context.Context, string) error { return nil }

func (a stubFlowUserAdapter) UpdatePasswordHash(context.Context, string, string) error { return nil }

func TestFlowServiceRequestPasswordResetTimingAndErrorUniformity(t *testing.T) {
	ctx := context.Background()
	conn, users := setupFlowTestDB(t, "sqlite", "sqlite:///"+t.TempDir()+"/uniform.sqlite")

	user := &flowTestUser{Email: "existing@example.com", PasswordHash: "hash"}
	if ok, err := users.Save(ctx, user); err != nil || !ok {
		t.Fatal(err)
	}

	store := authentication.NewTokenStore(conn)
	adapter := authentication.NewORMFlowUserAdapter(users, authentication.ORMFlowUserConfig{})

	// 1. Dummy work runs when user == nil and does NOT run redundantly when user != nil.
	hasher := &recordingHasher{ok: false}
	tr := mailer.NewMemoryTransport()
	flows := authentication.NewFlowService(authentication.FlowConfig{
		Tokens:         store,
		Users:          adapter,
		PasswordHasher: hasher,
		Transport:      tr,
		FromEmail:      "noreply@example.com",
		BaseURL:        "https://app.example.com",
	})

	if err := flows.RequestPasswordReset(ctx, "existing@example.com"); err != nil {
		t.Fatalf("existing user RequestPasswordReset: %v", err)
	}
	if len(hasher.checks) != 0 {
		t.Fatalf("expected 0 dummy hash checks for existing user, got %d", len(hasher.checks))
	}
	tr.AssertCount(t, 1)

	if err := flows.RequestPasswordReset(ctx, "missing@example.com"); err != nil {
		t.Fatalf("missing user RequestPasswordReset: %v", err)
	}
	if len(hasher.checks) != 1 {
		t.Fatalf("expected 1 dummy hash check for missing user, got %d", len(hasher.checks))
	}
	tr.AssertCount(t, 1)

	// Empty email still fails validation before user lookup.
	if err := flows.RequestPasswordReset(ctx, "   "); !errors.Is(err, authentication.ErrInvalidEmail) {
		t.Fatalf("empty email err = %v, want ErrInvalidEmail", err)
	}

	// 2. Email delivery failure on existing user returns nil and logs error server-side.
	var deliveryLogs bytes.Buffer
	deliveryErr := errors.New("smtp connection refused")
	failingFlows := authentication.NewFlowService(authentication.FlowConfig{
		Tokens:    store,
		Users:     adapter,
		Transport: failingFlowTransport{err: deliveryErr},
		BaseURL:   "https://app.example.com",
		Logger:    slog.New(slog.NewTextHandler(&deliveryLogs, nil)),
	})
	if err := failingFlows.RequestPasswordReset(ctx, "existing@example.com"); err != nil {
		t.Fatalf("delivery failure RequestPasswordReset err = %v, want nil", err)
	}
	if !strings.Contains(deliveryLogs.String(), deliveryErr.Error()) {
		t.Fatalf("expected logged delivery error %q, got %q", deliveryErr.Error(), deliveryLogs.String())
	}

	// 3. Invalid stored recipient email on existing user returns nil and logs error server-side.
	var recipientLogs bytes.Buffer
	invalidRecipientFlows := authentication.NewFlowService(authentication.FlowConfig{
		Tokens: store,
		Users: stubFlowUserAdapter{user: &authentication.FlowUser{
			ID:    "42",
			Email: "not-a-valid-email",
		}},
		Transport: tr,
		BaseURL:   "https://app.example.com",
		Logger:    slog.New(slog.NewTextHandler(&recipientLogs, nil)),
	})
	if err := invalidRecipientFlows.RequestPasswordReset(ctx, "lookup@example.com"); err != nil {
		t.Fatalf("invalid stored recipient RequestPasswordReset err = %v, want nil", err)
	}
	tr.AssertCount(t, 1)
	if !strings.Contains(recipientLogs.String(), "invalid recipient email") {
		t.Fatalf("expected logged invalid recipient error, got %q", recipientLogs.String())
	}
}
