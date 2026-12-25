package deploy

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/mailer"
	"github.com/gocake-dev/gocake/migrations"
)

// DefaultCheckTimeout bounds database and migration probes during Check when
// CheckOptions.Timeout is zero or negative.
const DefaultCheckTimeout = 5 * time.Second

// MinSecuritySaltBytes is the minimum required length for SECURITY_SALT in
// production.
const MinSecuritySaltBytes = 32

// CheckStatus reports the outcome of a single preflight check.
type CheckStatus string

const (
	// StatusPass indicates the production invariant is satisfied.
	StatusPass CheckStatus = "pass"
	// StatusWarn indicates a non-fatal warning in normal mode (treated as a
	// failure in strict mode).
	StatusWarn CheckStatus = "warn"
	// StatusFail indicates a production invariant violation.
	StatusFail CheckStatus = "fail"
	// StatusSkip indicates the check could not run or was not configured.
	StatusSkip CheckStatus = "skip"
)

// CheckItem records the result of an individual preflight check.
type CheckItem struct {
	Name        string      `json:"name"`
	Status      CheckStatus `json:"status"`
	Message     string      `json:"message"`
	Remediation string      `json:"remediation,omitempty"`
}

// CheckReport aggregates all preflight check results.
type CheckReport struct {
	Items []CheckItem `json:"items"`
}

// OK reports whether the report passed. Any StatusFail item fails the report;
// when strict is true, any StatusWarn item also fails the report.
func (r CheckReport) OK(strict bool) bool {
	for _, item := range r.Items {
		switch item.Status {
		case StatusFail:
			return false
		case StatusWarn:
			if strict {
				return false
			}
		}
	}
	return true
}

// Find returns the named CheckItem and whether it exists in the report.
func (r CheckReport) Find(name string) (CheckItem, bool) {
	for _, item := range r.Items {
		if item.Name == name {
			return item, true
		}
	}
	return CheckItem{}, false
}

// CheckOptions configures preflight production validation.
type CheckOptions struct {
	// LookupEnv reads environment variables; defaults to os.LookupEnv when nil.
	LookupEnv func(string) (string, bool)
	// Strict promotes warning-level checks (such as debug/memory mailer
	// transport) to StatusFail.
	Strict bool
	// PingDB overrides database reachability probing when non-nil.
	PingDB func(ctx context.Context) error
	// Connection is an optional open database connection used for reachability
	// and pending migration checks.
	Connection *database.Connection
	// PendingMigrations overrides pending migration discovery when non-nil.
	PendingMigrations func(ctx context.Context) ([]string, error)
	// MigrationSource is inspected when PendingMigrations is nil and a
	// database connection is available.
	MigrationSource *migrations.Source
	// MailerTransport optionally specifies the active mailer transport name or
	// DSN, taking precedence over environment variables.
	MailerTransport string
	// TransportFactory optionally inspects the "default" mailer transport when
	// MailerTransport and environment variables are unset.
	TransportFactory *mailer.TransportFactoryStore
	// Timeout bounds database and migration checks; defaults to DefaultCheckTimeout.
	Timeout time.Duration
	// CustomChecks optionally appends application- or plugin-defined preflight
	// checks, each executed with a timeout-bounded context.
	CustomChecks []func(ctx context.Context) CheckItem
}

// Check verifies production invariants and returns a structured CheckReport.
func Check(ctx context.Context, opts CheckOptions) CheckReport {
	lookup := opts.LookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultCheckTimeout
	}

	report := CheckReport{
		Items: make([]CheckItem, 0, 7+len(opts.CustomChecks)),
	}

	report.Items = append(report.Items,
		checkDebug(lookup),
		checkSecuritySalt(lookup),
		checkFullBaseURL(lookup),
	)

	dsnItem, pingItem, migItem := checkDatabaseAndMigrations(ctx, lookup, timeout, opts)
	report.Items = append(report.Items,
		dsnItem,
		pingItem,
		migItem,
		checkMailerTransport(lookup, opts),
	)

	for i, fn := range opts.CustomChecks {
		if fn == nil {
			continue
		}
		report.Items = append(report.Items, runCustomCheck(ctx, i, timeout, fn))
	}

	return report
}

func runCustomCheck(ctx context.Context, index int, timeout time.Duration, fn func(context.Context) CheckItem) (item CheckItem) {
	defaultName := fmt.Sprintf("custom_check_%d", index+1)
	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			item = CheckItem{
				Name:    defaultName,
				Status:  StatusFail,
				Message: fmt.Sprintf("custom check panicked: %v", r),
			}
		}
	}()
	item = fn(checkCtx)
	if strings.TrimSpace(item.Name) == "" {
		item.Name = defaultName
	}
	switch item.Status {
	case StatusPass, StatusWarn, StatusFail, StatusSkip:
	default:
		msg := strings.TrimSpace(item.Message)
		if msg == "" {
			msg = fmt.Sprintf("custom check returned unknown status %q", item.Status)
		} else {
			msg = fmt.Sprintf("%s (invalid check status %q)", msg, item.Status)
		}
		item.Status = StatusFail
		item.Message = msg
	}
	return item
}

func checkDebug(lookup func(string) (string, bool)) CheckItem {
	raw, ok := lookup("DEBUG")
	trimmed := strings.TrimSpace(raw)
	if !ok || trimmed == "" {
		return CheckItem{
			Name:    "debug",
			Status:  StatusPass,
			Message: "DEBUG is unset (debug mode defaults to false)",
		}
	}
	switch strings.ToLower(trimmed) {
	case "false", "0", "f", "no", "off":
		return CheckItem{
			Name:    "debug",
			Status:  StatusPass,
			Message: fmt.Sprintf("DEBUG is disabled (DEBUG=%s)", trimmed),
		}
	case "true", "1", "t", "yes", "on":
		return CheckItem{
			Name:        "debug",
			Status:      StatusFail,
			Message:     fmt.Sprintf("DEBUG is enabled (DEBUG=%s)", trimmed),
			Remediation: "Set DEBUG=false in production so detailed error pages and template reloading are disabled.",
		}
	default:
		return CheckItem{
			Name:        "debug",
			Status:      StatusFail,
			Message:     fmt.Sprintf("DEBUG has invalid value %q", trimmed),
			Remediation: "Set DEBUG=false for production.",
		}
	}
}

func checkSecuritySalt(lookup func(string) (string, bool)) CheckItem {
	raw, ok := lookup("SECURITY_SALT")
	salt := strings.TrimSpace(raw)
	if !ok || salt == "" {
		return CheckItem{
			Name:        "security_salt",
			Status:      StatusFail,
			Message:     "SECURITY_SALT is not set",
			Remediation: "Generate a random secret (at least 32 bytes, e.g. `openssl rand -hex 32`) and set SECURITY_SALT.",
		}
	}
	if len(salt) < MinSecuritySaltBytes {
		return CheckItem{
			Name:        "security_salt",
			Status:      StatusFail,
			Message:     fmt.Sprintf("SECURITY_SALT is too short (%d bytes; minimum %d)", len(salt), MinSecuritySaltBytes),
			Remediation: "Set SECURITY_SALT to a cryptographically random value of at least 32 bytes (e.g. `openssl rand -hex 32`).",
		}
	}
	if reason := placeholderSaltReason(salt); reason != "" {
		return CheckItem{
			Name:        "security_salt",
			Status:      StatusFail,
			Message:     fmt.Sprintf("SECURITY_SALT is weak or uses a development placeholder (%s)", reason),
			Remediation: "Replace SECURITY_SALT with a unique random secret (e.g. `openssl rand -hex 32`).",
		}
	}
	return CheckItem{
		Name:    "security_salt",
		Status:  StatusPass,
		Message: fmt.Sprintf("SECURITY_SALT is set (%d bytes)", len(salt)),
	}
}

var placeholderSaltSubstrings = []string{
	"changeme",
	"change-me",
	"change_me",
	"__salt__",
	"your-salt",
	"your_salt",
	"placeholder",
	"replace-me",
	"replace_me",
	"replace-with",
	"replace_with",
	"insert-salt",
	"do-not-use",
	"not-for-prod",
	"dev-salt",
	"dev_salt",
	"test-salt",
	"test_salt",
	"example-salt",
	"example_salt",
	"dummy-salt",
	"sample-salt",
	"your-secret",
	"secret-salt",
	"secret_salt",
	"salt-secret",
	"app-secret",
	"app_secret",
	"prod-salt",
	"prod_salt",
	"production-salt",
	"default-salt",
	"local-salt",
	"demo-salt",
	"staging-salt",
	"my-secret",
	"my_secret",
}

var placeholderSaltTokens = map[string]bool{
	"dev":         true,
	"development": true,
	"test":        true,
	"testing":     true,
	"example":     true,
	"sample":      true,
	"dummy":       true,
	"secret":      true,
	"salt":        true,
	"default":     true,
	"local":       true,
	"localhost":   true,
	"key":         true,
	"your":        true,
	"my":          true,
	"here":        true,
	"value":       true,
	"changeme":    true,
	"change":      true,
	"me":          true,
	"placeholder": true,
	"insecure":    true,
	"temp":        true,
	"tmp":         true,
	"app":         true,
	"application": true,
	"prod":        true,
	"production":  true,
	"for":         true,
	"use":         true,
	"only":        true,
	"in":          true,
	"this":        true,
	"is":          true,
	"a":           true,
	"an":          true,
	"the":         true,
	"to":          true,
	"with":        true,
	"of":          true,
	"and":         true,
	"or":          true,
	"must":        true,
	"be":          true,
	"at":          true,
	"least":       true,
	"bytes":       true,
	"chars":       true,
	"random":      true,
	"unique":      true,
	"string":      true,
	"replace":     true,
	"insert":      true,
	"do":          true,
	"not":         true,
	"set":         true,
	"env":         true,
	"fallback":    true,
	"demo":        true,
	"staging":     true,
	"password":    true,
	"passphrase":  true,
	"token":       true,
	"auth":        true,
	"cookie":      true,
	"session":     true,
	"signing":     true,
	"hmac":        true,
	"123":         true,
	"1234":        true,
	"12345":       true,
	"123456":      true,
}

const (
	sequentialASCII                   = "0123456789abcdefghijklmnopqrstuvwxyz0123456789abcdef"
	minSecuritySaltEntropyBitsPerChar = 3.2
	minSecuritySaltTotalEntropyBits   = 110.0
)

func placeholderSaltReason(salt string) string {
	lower := strings.ToLower(salt)
	if uniqueByteCount(lower) < 4 {
		return "low character diversity"
	}
	if hasRepeatingPattern(lower, len(lower)/2) {
		return "repeating character pattern"
	}
	if strings.Contains(sequentialASCII, lower) {
		return "predictable sequential characters"
	}
	for _, marker := range placeholderSaltSubstrings {
		if strings.Contains(lower, marker) {
			return fmt.Sprintf("matches %q", marker)
		}
	}
	tokens := strings.FieldsFunc(lower, func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || r == '/' || r == ':' || r == ' '
	})
	if len(tokens) > 0 {
		placeholderCount := countPlaceholderTokens(tokens)
		if placeholderCount == len(tokens) {
			return "composed solely of placeholder words"
		}
		if placeholderCount >= 2 && placeholderCount*2 >= len(tokens) {
			return "composed mostly of placeholder words"
		}
	}
	bitsPerChar := shannonEntropyBitsPerChar(salt)
	totalBits := bitsPerChar * float64(len(salt))
	if bitsPerChar < minSecuritySaltEntropyBitsPerChar || totalBits < minSecuritySaltTotalEntropyBits {
		return fmt.Sprintf("insufficient entropy (%.1f bits/char, %.0f total bits)", bitsPerChar, totalBits)
	}
	return ""
}

func uniqueByteCount(s string) int {
	var seen [256]bool
	count := 0
	for i := range len(s) {
		b := s[i]
		if !seen[b] {
			seen[b] = true
			count++
		}
	}
	return count
}

func hasRepeatingPattern(s string, maxPeriod int) bool {
	n := len(s)
	for period := 1; period <= maxPeriod && period < n; period++ {
		if n%period != 0 {
			continue
		}
		match := true
		for i := period; i < n; i++ {
			if s[i] != s[i%period] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func countPlaceholderTokens(tokens []string) int {
	count := 0
	for _, tok := range tokens {
		if placeholderSaltTokens[tok] {
			count++
		}
	}
	return count
}

func shannonEntropyBitsPerChar(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	var counts [256]int
	for i := range len(s) {
		counts[s[i]]++
	}
	n := float64(len(s))
	var entropy float64
	for _, c := range counts {
		if c == 0 {
			continue
		}
		p := float64(c) / n
		entropy -= p * math.Log2(p)
	}
	return entropy
}

func checkFullBaseURL(lookup func(string) (string, bool)) CheckItem {
	raw, ok := lookup("APP_FULL_BASE_URL")
	raw = strings.TrimSpace(raw)
	if !ok || raw == "" {
		return CheckItem{
			Name:        "app_full_base_url",
			Status:      StatusFail,
			Message:     "APP_FULL_BASE_URL is not set",
			Remediation: "Set APP_FULL_BASE_URL to your public HTTPS origin (e.g. https://app.example.com).",
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		msg := fmt.Sprintf("APP_FULL_BASE_URL is invalid: %v", err)
		var urlErr *url.Error
		if errors.As(err, &urlErr) && urlErr.Err != nil {
			msg = fmt.Sprintf("APP_FULL_BASE_URL is invalid: %v", urlErr.Err)
		}
		return CheckItem{
			Name:        "app_full_base_url",
			Status:      StatusFail,
			Message:     msg,
			Remediation: "Set APP_FULL_BASE_URL to a valid https:// URL with a non-empty host (e.g. https://app.example.com).",
		}
	}
	if strings.ToLower(u.Scheme) != "https" {
		return CheckItem{
			Name:        "app_full_base_url",
			Status:      StatusFail,
			Message:     fmt.Sprintf("APP_FULL_BASE_URL must use https:// in production (got scheme %q)", u.Scheme),
			Remediation: "Use an https:// URL for APP_FULL_BASE_URL (e.g. https://app.example.com).",
		}
	}
	if u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		displayURL := raw
		if u.User != nil {
			if _, hasPwd := u.User.Password(); hasPwd {
				displayURL = u.Redacted()
			} else {
				redacted := *u
				redacted.User = url.User("*****")
				displayURL = redacted.String()
			}
		}
		return CheckItem{
			Name:        "app_full_base_url",
			Status:      StatusFail,
			Message:     fmt.Sprintf("APP_FULL_BASE_URL %q must have a non-empty host and no credentials, query, or fragment", displayURL),
			Remediation: "Set APP_FULL_BASE_URL to https://host[:port][/path] (e.g. https://app.example.com).",
		}
	}
	if p := u.Port(); p != "" {
		port, portErr := strconv.Atoi(p)
		if portErr != nil || port < 1 || port > 65535 {
			return CheckItem{
				Name:        "app_full_base_url",
				Status:      StatusFail,
				Message:     fmt.Sprintf("APP_FULL_BASE_URL has invalid port %q", p),
				Remediation: "Use a valid TCP port (1-65535) in APP_FULL_BASE_URL.",
			}
		}
	}
	return CheckItem{
		Name:    "app_full_base_url",
		Status:  StatusPass,
		Message: fmt.Sprintf("APP_FULL_BASE_URL is %s", strings.TrimRight(raw, "/")),
	}
}

func checkDatabaseAndMigrations(
	ctx context.Context,
	lookup func(string) (string, bool),
	timeout time.Duration,
	opts CheckOptions,
) (dsnItem, pingItem, migItem CheckItem) {
	dsn := strings.TrimSpace(envValue(lookup, "DATABASE_URL"))
	hasHook := opts.PingDB != nil || opts.Connection != nil

	var openedConn *database.Connection
	defer func() { //nolint:contextcheck // database.Connection.Close takes no context
		if openedConn != nil {
			_ = openedConn.Close()
		}
	}()

	switch {
	case dsn == "" && !hasHook:
		dsnItem = CheckItem{
			Name:        "database_url",
			Status:      StatusFail,
			Message:     "DATABASE_URL is not set",
			Remediation: "Set DATABASE_URL to your production database DSN (e.g. postgres://... or mysql://...).",
		}
		pingItem = CheckItem{
			Name:    "database_ping",
			Status:  StatusSkip,
			Message: "Skipped database connectivity check because DATABASE_URL is not configured",
		}
	case dsn == "" && hasHook:
		dsnItem = CheckItem{
			Name:    "database_url",
			Status:  StatusPass,
			Message: "Database connection configured explicitly",
		}
	default:
		cfg, err := datasource.ParseDSN(dsn)
		if err != nil {
			dsnItem = CheckItem{
				Name:        "database_url",
				Status:      StatusFail,
				Message:     fmt.Sprintf("DATABASE_URL is invalid: %v", err),
				Remediation: "Verify DATABASE_URL syntax (e.g. postgres://user:pass@host:5432/dbname?sslmode=require).",
			}
			pingItem = CheckItem{
				Name:    "database_ping",
				Status:  StatusSkip,
				Message: "Skipped database connectivity check because DATABASE_URL is invalid",
			}
		} else {
			driver, _ := cfg["driver"].(string)
			dsnItem = CheckItem{
				Name:    "database_url",
				Status:  StatusPass,
				Message: fmt.Sprintf("DATABASE_URL is configured (driver: %s)", driver),
			}
		}
	}

	var activeConn *database.Connection
	if pingItem.Name == "" {
		probeCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		switch {
		case opts.PingDB != nil:
			if err := opts.PingDB(probeCtx); err != nil {
				pingItem = CheckItem{
					Name:        "database_ping",
					Status:      StatusFail,
					Message:     fmt.Sprintf("Database ping failed: %v", err),
					Remediation: "Ensure the database server is reachable and credentials/network rules allow connections.",
				}
			} else {
				pingItem = CheckItem{
					Name:    "database_ping",
					Status:  StatusPass,
					Message: "Database connection succeeded",
				}
			}
			activeConn = opts.Connection
		case opts.Connection != nil:
			if err := opts.Connection.Connect(probeCtx); err != nil {
				pingItem = CheckItem{
					Name:        "database_ping",
					Status:      StatusFail,
					Message:     fmt.Sprintf("Database ping failed: %v", err),
					Remediation: "Ensure the database server is reachable and credentials/network rules allow connections.",
				}
			} else {
				pingItem = CheckItem{
					Name:    "database_ping",
					Status:  StatusPass,
					Message: "Database connection succeeded",
				}
				activeConn = opts.Connection
			}
		default:
			conn, err := database.Open("deploy-check", dsn)
			if err != nil {
				pingItem = CheckItem{
					Name:        "database_ping",
					Status:      StatusFail,
					Message:     fmt.Sprintf("Database connection failed: %v", err),
					Remediation: "Check DATABASE_URL driver and parameters.",
				}
			} else {
				openedConn = conn
				if err := conn.Connect(probeCtx); err != nil {
					pingItem = CheckItem{
						Name:        "database_ping",
						Status:      StatusFail,
						Message:     fmt.Sprintf("Database ping failed: %v", err),
						Remediation: "Ensure the database server is reachable and credentials/network rules allow connections.",
					}
				} else {
					pingItem = CheckItem{
						Name:    "database_ping",
						Status:  StatusPass,
						Message: "Database connection succeeded",
					}
					activeConn = conn
				}
			}
		}
	}

	migItem = checkPendingMigrations(ctx, timeout, opts, activeConn)
	return dsnItem, pingItem, migItem
}

func checkPendingMigrations(
	ctx context.Context,
	timeout time.Duration,
	opts CheckOptions,
	conn *database.Connection,
) CheckItem {
	switch {
	case opts.PendingMigrations != nil:
		probeCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		pending, err := opts.PendingMigrations(probeCtx)
		if err != nil {
			return CheckItem{
				Name:        "migrations",
				Status:      StatusFail,
				Message:     fmt.Sprintf("Failed to check pending migrations: %v", err),
				Remediation: "Verify database connectivity and migration table permissions.",
			}
		}
		return formatPendingMigrations(pending)

	case opts.MigrationSource != nil && conn != nil:
		probeCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		pending, err := inspectPendingMigrations(probeCtx, conn, opts.MigrationSource)
		if err != nil {
			return CheckItem{
				Name:        "migrations",
				Status:      StatusFail,
				Message:     fmt.Sprintf("Failed to check pending migrations: %v", err),
				Remediation: "Verify database connectivity and migration table permissions.",
			}
		}
		return formatPendingMigrations(pending)

	case opts.MigrationSource != nil:
		return CheckItem{
			Name:    "migrations",
			Status:  StatusSkip,
			Message: "Skipped pending migration check because no live database connection is available",
		}

	default:
		return CheckItem{
			Name:    "migrations",
			Status:  StatusSkip,
			Message: "Skipped pending migration check (no migration source or hook configured)",
		}
	}
}

func inspectPendingMigrations(ctx context.Context, conn *database.Connection, source *migrations.Source) ([]string, error) {
	all := source.Migrations()
	if len(all) == 0 {
		return nil, nil
	}
	adapter, err := migrations.NewAdapter(conn, migrations.SchemaTableNameForPlugin(""))
	if err != nil {
		return nil, err
	}
	hasLog, err := adapter.HasTable(ctx, adapter.SchemaTableName())
	if err != nil {
		return nil, err
	}
	if !hasLog {
		pending := make([]string, 0, len(all))
		for _, mig := range all {
			if vm, ok := mig.(interface {
				Version() int64
				Name() string
			}); ok {
				pending = append(pending, fmt.Sprintf("%d_%s", vm.Version(), vm.Name()))
			} else {
				pending = append(pending, fmt.Sprintf("%T", mig))
			}
		}
		return pending, nil
	}
	statuses, err := migrations.NewManager(adapter, source, nil).Status(ctx)
	if err != nil {
		return nil, err
	}
	var pending []string
	for _, st := range statuses {
		if st.Status == "down" {
			pending = append(pending, fmt.Sprintf("%d_%s", st.ID, st.Name))
		}
	}
	return pending, nil
}

func formatPendingMigrations(pending []string) CheckItem {
	if len(pending) > 0 {
		return CheckItem{
			Name:        "migrations",
			Status:      StatusFail,
			Message:     fmt.Sprintf("%d pending migration(s): %s", len(pending), strings.Join(pending, ", ")),
			Remediation: "Run `cake migrations migrate` before starting the production release.",
		}
	}
	return CheckItem{
		Name:    "migrations",
		Status:  StatusPass,
		Message: "No pending migrations",
	}
}

func checkMailerTransport(lookup func(string) (string, bool), opts CheckOptions) CheckItem {
	raw := strings.TrimSpace(opts.MailerTransport)
	if raw == "" {
		for _, key := range []string{"MAILER_URL", "MAILER_TRANSPORT", "EMAIL_TRANSPORT"} {
			if v := strings.TrimSpace(envValue(lookup, key)); v != "" {
				raw = v
				break
			}
		}
	}
	if raw == "" && opts.TransportFactory != nil {
		if cfg, ok := opts.TransportFactory.GetConfig("default"); ok {
			switch v := cfg["className"].(type) {
			case string:
				raw = strings.TrimSpace(v)
			case *mailer.DebugTransport:
				raw = "debug"
			case *mailer.MemoryTransport:
				raw = "memory"
			case mailer.Transport:
				raw = fmt.Sprintf("%T", v)
			}
		}
	}

	failOrWarn := StatusWarn
	if opts.Strict {
		failOrWarn = StatusFail
	}

	if raw == "" {
		return CheckItem{
			Name:        "mailer_transport",
			Status:      failOrWarn,
			Message:     "No production mailer transport configured (MAILER_URL / MAILER_TRANSPORT unset)",
			Remediation: "Configure MAILER_URL (e.g. smtp://..., resend://..., sendgrid://..., or postmark://...) for production email delivery.",
		}
	}

	transportName := raw
	if strings.Contains(raw, "://") {
		parsed, err := core.ParseDSN(raw, nil)
		if err != nil {
			return CheckItem{
				Name:        "mailer_transport",
				Status:      StatusFail,
				Message:     fmt.Sprintf("Mailer transport DSN is invalid: %v", err),
				Remediation: "Fix MAILER_URL DSN syntax (e.g. smtp://user:pass@smtp.example.com:587?tls=true).",
			}
		}
		scheme, _ := parsed["scheme"].(string)
		transportName = scheme
	}

	normalized := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(transportName)), "transport")
	switch normalized {
	case "", "debug", "memory", "null", "none":
		return CheckItem{
			Name:        "mailer_transport",
			Status:      failOrWarn,
			Message:     fmt.Sprintf("Mailer uses non-delivery %q transport in production", normalized),
			Remediation: "Switch mailer transport from debug/memory to SMTP, Resend, SendGrid, Postmark, or Mail before deploying.",
		}
	default:
		return CheckItem{
			Name:    "mailer_transport",
			Status:  StatusPass,
			Message: fmt.Sprintf("Mailer transport configured (%s)", normalized),
		}
	}
}

func envValue(lookup func(string) (string, bool), key string) string {
	v, ok := lookup(key)
	if !ok {
		return ""
	}
	return v
}
