package deploy_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/deploy"
	"github.com/gocake-dev/gocake/mailer"
	"github.com/gocake-dev/gocake/migrations"
)

const testValidSalt = "3f9a1c5e7b2d4f6081a3c5e7f9b1d3f5a7c9e1b3d5f7a9c1e3b5d7f9a1c3e5f7"

func mapLookup(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
}

func validProdEnv() map[string]string {
	return map[string]string{
		"DEBUG":             "false",
		"SECURITY_SALT":     testValidSalt,
		"APP_FULL_BASE_URL": "https://app.example.com",
		"DATABASE_URL":      "postgres://app:secret@db.example.com:5432/app?sslmode=require",
		"MAILER_URL":        "smtp://user:pass@smtp.example.com:587?tls=true",
	}
}

func validCheckOptions(env map[string]string) deploy.CheckOptions {
	return deploy.CheckOptions{
		LookupEnv: mapLookup(env),
		PingDB:    func(context.Context) error { return nil },
		PendingMigrations: func(context.Context) ([]string, error) {
			return nil, nil
		},
	}
}

func TestCheckAllPass(t *testing.T) {
	report := deploy.Check(context.Background(), validCheckOptions(validProdEnv()))
	if !report.OK(false) {
		t.Fatalf("report.OK(false) = false; items = %+v", report.Items)
	}
	if !report.OK(true) {
		t.Fatalf("report.OK(true) = false; items = %+v", report.Items)
	}
	for _, item := range report.Items {
		if item.Status != deploy.StatusPass {
			t.Errorf("check %q status = %q (%s), want pass", item.Name, item.Status, item.Message)
		}
	}
}

func TestCheckDebugInvariant(t *testing.T) {
	for _, bad := range []string{"true", "1", "yes", "on", "TRUE", "maybe"} {
		env := validProdEnv()
		env["DEBUG"] = bad
		report := deploy.Check(context.Background(), validCheckOptions(env))
		item, ok := report.Find("debug")
		if !ok || item.Status != deploy.StatusFail {
			t.Errorf("DEBUG=%q: got %+v, want fail", bad, item)
		}
		if report.OK(false) {
			t.Errorf("DEBUG=%q: report.OK(false) = true, want false", bad)
		}
	}

	for _, good := range []string{"false", "0", ""} {
		env := validProdEnv()
		if good == "" {
			delete(env, "DEBUG")
		} else {
			env["DEBUG"] = good
		}
		report := deploy.Check(context.Background(), validCheckOptions(env))
		item, ok := report.Find("debug")
		if !ok || item.Status != deploy.StatusPass {
			t.Errorf("DEBUG=%q: got %+v, want pass", good, item)
		}
	}
}

func TestCheckSecuritySaltInvariant(t *testing.T) {
	badSalts := []string{
		"",
		"   ",
		"short",
		strings.Repeat("x", 31),
		"dev",
		"changeme",
		"change-me",
		"secret",
		"__SALT__",
		"your-salt",
		"placeholder",
		"test",
		"example",
		"dev-dev-dev-dev-dev-dev-dev-dev-dev",
		"changeme-changeme-changeme-changeme",
		"change-me-in-production-right-now!",
		"secret-secret-secret-secret-secret",
		"__SALT____SALT____SALT____SALT__",
		"your-salt-must-be-at-least-32-bytes",
		"placeholder-salt-value-1234567890",
		"test-salt-value-for-development-only",
		"example-salt-value-do-not-use-here",
		"replace-with-at-least-32-random-bytes",
		"my-app-secret-salt-for-production-use",
		"prod-salt-for-my-application-server",
		"my-custom-app-key-for-production-use",
		"my-app-token-xyzzy-123456-production",
		"0000000000000000000000000000abcd",
		"11111111222222223333333344444444",
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaa1234",
		"aaaaabbbbbcccccdddddeeeeefffffgg",
		"abc12345abc12345abc12345abc12345",
		strings.Repeat("a", 32),
		strings.Repeat("ab", 16),
		"0123456789abcdef0123456789abcdef",
	}

	for _, bad := range badSalts {
		env := validProdEnv()
		if bad == "" {
			delete(env, "SECURITY_SALT")
		} else {
			env["SECURITY_SALT"] = bad
		}
		report := deploy.Check(context.Background(), validCheckOptions(env))
		item, ok := report.Find("security_salt")
		if !ok || item.Status != deploy.StatusFail {
			t.Errorf("SECURITY_SALT=%q: got %+v, want fail", bad, item)
		}
		if report.OK(false) {
			t.Errorf("SECURITY_SALT=%q: report.OK(false) = true, want false", bad)
		}
	}

	goodSalts := []string{
		testValidSalt,
		"9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d",
		"K7mP9xQ2vL4nR8wZ1cF5hJ3tY6bN0dM4",
		"mQ8+vL2nK9xR4wZ7cF1hJ5tY3bN6dM0pA8sW2eQ4rT6=",
		"550e8400-e29b-41d4-a716-446655440000",
	}
	for _, good := range goodSalts {
		env := validProdEnv()
		env["SECURITY_SALT"] = good
		report := deploy.Check(context.Background(), validCheckOptions(env))
		item, ok := report.Find("security_salt")
		if !ok || item.Status != deploy.StatusPass {
			t.Errorf("SECURITY_SALT=%q: got %+v, want pass", good, item)
		}
	}
}

func TestCheckFullBaseURLInvariant(t *testing.T) {
	badURLs := []string{
		"",
		"http://app.example.com",
		"app.example.com",
		"https://",
		"://invalid",
		"ftp://app.example.com",
		"https://user:pass@app.example.com",
		"https://app.example.com?a=1",
		"https://app.example.com#frag",
		"https://app.example.com:99999",
	}

	for _, bad := range badURLs {
		env := validProdEnv()
		if bad == "" {
			delete(env, "APP_FULL_BASE_URL")
		} else {
			env["APP_FULL_BASE_URL"] = bad
		}
		report := deploy.Check(context.Background(), validCheckOptions(env))
		item, ok := report.Find("app_full_base_url")
		if !ok || item.Status != deploy.StatusFail {
			t.Errorf("APP_FULL_BASE_URL=%q: got %+v, want fail", bad, item)
		}
		if report.OK(false) {
			t.Errorf("APP_FULL_BASE_URL=%q: report.OK(false) = true, want false", bad)
		}
	}

	env := validProdEnv()
	env["APP_FULL_BASE_URL"] = "https://app.example.com:8443/sub"
	report := deploy.Check(context.Background(), validCheckOptions(env))
	item, ok := report.Find("app_full_base_url")
	if !ok || item.Status != deploy.StatusPass {
		t.Errorf("valid APP_FULL_BASE_URL: got %+v, want pass", item)
	}
}

func TestCheckDatabaseMissingInvalidAndPingFail(t *testing.T) {
	// Missing DATABASE_URL with no PingDB/Connection hook.
	env := validProdEnv()
	delete(env, "DATABASE_URL")
	opts := deploy.CheckOptions{
		LookupEnv: mapLookup(env),
	}
	report := deploy.Check(context.Background(), opts)
	dsnItem, _ := report.Find("database_url")
	pingItem, _ := report.Find("database_ping")
	if dsnItem.Status != deploy.StatusFail {
		t.Errorf("missing DATABASE_URL: got %+v, want fail", dsnItem)
	}
	if pingItem.Status != deploy.StatusSkip {
		t.Errorf("missing DATABASE_URL ping: got %+v, want skip", pingItem)
	}
	if report.OK(false) {
		t.Error("missing DATABASE_URL: report.OK(false) = true, want false")
	}

	// Invalid DATABASE_URL redacts credentials.
	env = validProdEnv()
	env["DATABASE_URL"] = "postgres://app:supersecret99@db.example.com:99999/app"
	report = deploy.Check(context.Background(), deploy.CheckOptions{LookupEnv: mapLookup(env)})
	dsnItem, _ = report.Find("database_url")
	if dsnItem.Status != deploy.StatusFail {
		t.Errorf("invalid DATABASE_URL: got %+v, want fail", dsnItem)
	}
	if strings.Contains(dsnItem.Message, "supersecret99") {
		t.Errorf("database_url error leaked password: %q", dsnItem.Message)
	}

	// Failing DB ping.
	env = validProdEnv()
	opts = validCheckOptions(env)
	opts.PingDB = func(context.Context) error {
		return errors.New("connection refused")
	}
	report = deploy.Check(context.Background(), opts)
	pingItem, _ = report.Find("database_ping")
	if pingItem.Status != deploy.StatusFail || !strings.Contains(pingItem.Message, "connection refused") {
		t.Errorf("failing PingDB: got %+v, want fail", pingItem)
	}
	if report.OK(false) {
		t.Error("failing PingDB: report.OK(false) = true, want false")
	}
}

func TestCheckMigrationsHookAndRealSQLite(t *testing.T) {
	// Hook reporting pending migrations fails.
	env := validProdEnv()
	opts := validCheckOptions(env)
	opts.PendingMigrations = func(context.Context) ([]string, error) {
		return []string{"20260101000000_CreateUsers"}, nil
	}
	report := deploy.Check(context.Background(), opts)
	migItem, _ := report.Find("migrations")
	if migItem.Status != deploy.StatusFail || !strings.Contains(migItem.Message, "20260101000000_CreateUsers") {
		t.Errorf("pending migrations: got %+v, want fail", migItem)
	}
	if report.OK(false) {
		t.Error("pending migrations: report.OK(false) = true, want false")
	}

	// Hook error fails.
	opts.PendingMigrations = func(context.Context) ([]string, error) {
		return nil, errors.New("permission denied")
	}
	report = deploy.Check(context.Background(), opts)
	migItem, _ = report.Find("migrations")
	if migItem.Status != deploy.StatusFail {
		t.Errorf("migration hook error: got %+v, want fail", migItem)
	}

	// Omitting PendingMigrations and MigrationSource skips cleanly (OK even in strict mode).
	opts.PendingMigrations = nil
	report = deploy.Check(context.Background(), opts)
	migItem, _ = report.Find("migrations")
	if migItem.Status != deploy.StatusSkip || !report.OK(true) {
		t.Errorf("unconfigured migrations: item=%+v, OK(true)=%v", migItem, report.OK(true))
	}

	// Real SQLite + MigrationSource check (before and after migrating).
	dbPath := filepath.Join(t.TempDir(), "prod.sqlite")
	dsn := "sqlite:///" + dbPath
	src := migrations.NewSource().Add(20260101000000, &testCreateItems{})

	realEnv := validProdEnv()
	realEnv["DATABASE_URL"] = dsn
	realOpts := deploy.CheckOptions{
		LookupEnv:       mapLookup(realEnv),
		MigrationSource: src,
	}

	report = deploy.Check(context.Background(), realOpts)
	migItem, _ = report.Find("migrations")
	if migItem.Status != deploy.StatusFail || !strings.Contains(migItem.Message, "20260101000000_testCreateItems") {
		t.Fatalf("unmigrated sqlite: got %+v, want fail listing pending migration", migItem)
	}

	// Verify read-only Check did not create phinxlog.
	conn, err := database.Open("verify", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	adapter, err := migrations.NewAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if has, err := adapter.HasTable(context.Background(), adapter.SchemaTableName()); err != nil || has {
		t.Fatalf("Check created phinxlog prematurely: has=%v, err=%v", has, err)
	}

	// Apply migration and re-check.
	if err := adapter.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	cio := console.NewConsoleIo(consoletest.NewStubOutput(), consoletest.NewStubOutput(), consoletest.NewStubInput())
	if err := migrations.NewManager(adapter, src, cio).Migrate(context.Background(), migrations.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	report = deploy.Check(context.Background(), realOpts)
	if !report.OK(true) {
		t.Fatalf("migrated sqlite failed Check: %+v", report.Items)
	}
}

type testCreateItems struct{ migrations.BaseMigration }

func (m *testCreateItems) Change(ctx context.Context) error {
	return m.Table("items", nil).AddColumn("name", migrations.TypeString, nil).Create(ctx)
}

func TestCheckMailerTransportWarnVsStrict(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		opts func(*deploy.CheckOptions)
	}{
		{
			name: "unset",
			env: func() map[string]string {
				e := validProdEnv()
				delete(e, "MAILER_URL")
				return e
			}(),
		},
		{
			name: "debug env",
			env: func() map[string]string {
				e := validProdEnv()
				e["MAILER_URL"] = "debug://"
				return e
			}(),
		},
		{
			name: "memory env",
			env: func() map[string]string {
				e := validProdEnv()
				delete(e, "MAILER_URL")
				e["MAILER_TRANSPORT"] = "memory"
				return e
			}(),
		},
		{
			name: "transport factory debug",
			env: func() map[string]string {
				e := validProdEnv()
				delete(e, "MAILER_URL")
				return e
			}(),
			opts: func(o *deploy.CheckOptions) {
				tf := mailer.NewTransportFactoryStore()
				_ = tf.SetConfig("default", mailer.NewDebugTransport())
				o.TransportFactory = tf
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := validCheckOptions(tc.env)
			if tc.opts != nil {
				tc.opts(&opts)
			}

			nonStrict := deploy.Check(context.Background(), opts)
			item, _ := nonStrict.Find("mailer_transport")
			if item.Status != deploy.StatusWarn {
				t.Errorf("non-strict status = %q, want warn (%+v)", item.Status, item)
			}
			if !nonStrict.OK(false) {
				t.Errorf("non-strict report.OK(false) = false, want true")
			}
			if nonStrict.OK(true) {
				t.Errorf("non-strict report.OK(true) = true, want false")
			}

			opts.Strict = true
			strict := deploy.Check(context.Background(), opts)
			strictItem, _ := strict.Find("mailer_transport")
			if strictItem.Status != deploy.StatusFail {
				t.Errorf("strict status = %q, want fail (%+v)", strictItem.Status, strictItem)
			}
			if strict.OK(true) {
				t.Errorf("strict report.OK(true) = true, want false")
			}
		})
	}
}

func TestCheckRedactsCredentialsInBaseURLAndMailerDSN(t *testing.T) {
	baseURLCases := []struct {
		raw    string
		secret string
	}{
		{"https://user:supersecret_pass@app.example.com", "supersecret_pass"},
		{"https://bare_secret_token@app.example.com", "bare_secret_token"},
		{"https://user:supersecret_pass@app.example.com/%zz", "supersecret_pass"},
	}
	for _, tc := range baseURLCases {
		env := validProdEnv()
		env["APP_FULL_BASE_URL"] = tc.raw
		report := deploy.Check(context.Background(), validCheckOptions(env))
		item, ok := report.Find("app_full_base_url")
		if !ok || item.Status != deploy.StatusFail {
			t.Fatalf("APP_FULL_BASE_URL=%q: got %+v, want fail", tc.raw, item)
		}
		if strings.Contains(item.Message, tc.secret) || strings.Contains(item.Remediation, tc.secret) {
			t.Fatalf("APP_FULL_BASE_URL=%q leaked secret in item: %+v", tc.raw, item)
		}
	}

	mailerCases := []struct {
		raw    string
		secret string
	}{
		{"resend://re_secret_leak_check?a=%zz", "re_secret_leak_check"},
		{"sendgrid://?apiKey=sg_secret_leak_check&a=%zz", "sg_secret_leak_check"},
		{"smtp://user:smtp_secret_leak@smtp.example.com:99999", "smtp_secret_leak"},
	}
	for _, tc := range mailerCases {
		env := validProdEnv()
		env["MAILER_URL"] = tc.raw
		report := deploy.Check(context.Background(), validCheckOptions(env))
		item, ok := report.Find("mailer_transport")
		if !ok || item.Status != deploy.StatusFail {
			t.Fatalf("MAILER_URL=%q: got %+v, want fail", tc.raw, item)
		}
		if strings.Contains(item.Message, tc.secret) || strings.Contains(item.Remediation, tc.secret) {
			t.Fatalf("MAILER_URL=%q leaked secret in item: %+v", tc.raw, item)
		}
	}
}

func TestCheckCustomChecksExecutionAndTimeoutContext(t *testing.T) {
	opts := validCheckOptions(validProdEnv())
	opts.Timeout = 150 * time.Millisecond
	opts.CustomChecks = []func(context.Context) deploy.CheckItem{
		nil,
		func(ctx context.Context) deploy.CheckItem {
			dl, ok := ctx.Deadline()
			if !ok || time.Until(dl) > 200*time.Millisecond {
				return deploy.CheckItem{Name: "redis", Status: deploy.StatusFail, Message: "missing timeout deadline"}
			}
			return deploy.CheckItem{Name: "redis", Status: deploy.StatusPass, Message: "Redis reachable"}
		},
		func(context.Context) deploy.CheckItem {
			return deploy.CheckItem{Name: "object_storage", Status: deploy.StatusWarn, Message: "S3 bucket lifecycle rule unset"}
		},
	}

	report := deploy.Check(context.Background(), opts)
	if redisItem, ok := report.Find("redis"); !ok || redisItem.Status != deploy.StatusPass {
		t.Fatalf("redis custom check = %+v, ok=%v", redisItem, ok)
	}
	if s3Item, ok := report.Find("object_storage"); !ok || s3Item.Status != deploy.StatusWarn {
		t.Fatalf("object_storage custom check = %+v, ok=%v", s3Item, ok)
	}
	if !report.OK(false) {
		t.Fatalf("expected non-strict OK=true with custom warning, items=%+v", report.Items)
	}
	if report.OK(true) {
		t.Fatalf("expected strict OK=false with custom warning, items=%+v", report.Items)
	}

	opts.CustomChecks = append(opts.CustomChecks, func(context.Context) deploy.CheckItem {
		return deploy.CheckItem{Name: "stripe_webhook_secret", Status: deploy.StatusFail, Message: "STRIPE_WEBHOOK_SECRET missing"}
	})
	failReport := deploy.Check(context.Background(), opts)
	if failReport.OK(false) {
		t.Fatalf("expected OK=false when custom check fails, items=%+v", failReport.Items)
	}

	// L5 regression: panicking custom check and unknown/empty CheckStatus fail closed.
	panicOpts := validCheckOptions(validProdEnv())
	panicOpts.CustomChecks = []func(context.Context) deploy.CheckItem{
		func(context.Context) deploy.CheckItem {
			panic("redis client nil pointer")
		},
	}
	panicReport := deploy.Check(context.Background(), panicOpts)
	if panicReport.OK(false) {
		t.Fatalf("expected panicking custom check to fail report, items=%+v", panicReport.Items)
	}
	if pItem, ok := panicReport.Find("custom_check_1"); !ok || pItem.Status != deploy.StatusFail || !strings.Contains(pItem.Message, "panicked") {
		t.Fatalf("panicking custom check item = %+v, ok=%v", pItem, ok)
	}

	for _, badStatus := range []deploy.CheckStatus{"", "ok", "green"} {
		badOpts := validCheckOptions(validProdEnv())
		badOpts.CustomChecks = []func(context.Context) deploy.CheckItem{
			func(context.Context) deploy.CheckItem {
				return deploy.CheckItem{Name: "custom_status", Status: badStatus, Message: "probe"}
			},
		}
		badReport := deploy.Check(context.Background(), badOpts)
		if badReport.OK(false) || badReport.OK(true) {
			t.Fatalf("custom check with unknown status %q failed open: %+v", badStatus, badReport.Items)
		}
		if bItem, ok := badReport.Find("custom_status"); !ok || bItem.Status != deploy.StatusFail {
			t.Fatalf("coerced custom check item = %+v, ok=%v", bItem, ok)
		}
	}
}
