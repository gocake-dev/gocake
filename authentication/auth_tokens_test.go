package authentication_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/migrations"
)

func openAuthTokensDB(t *testing.T, dsn string) *database.Connection {
	t.Helper()
	conn := dbtest.Open(t, dsn)
	if err := authentication.EnsureTokenSchema(context.Background(), conn); err != nil {
		t.Fatalf("EnsureTokenSchema: %v", err)
	}
	return conn
}

func TestAuthTokensMigrationsAndEnsureSchema(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := dbtest.Open(t, dsn)

		migs := authentication.TokenMigrations()
		if len(migs) != 1 {
			t.Fatalf("len(TokenMigrations()) = %d, want 1", len(migs))
		}
		src := authentication.TokenMigrationSource()
		adapter, err := migrations.NewAdapter(conn, migrations.DefaultSchemaTable)
		if err != nil {
			t.Fatal(err)
		}
		if err := adapter.Connect(ctx); err != nil {
			t.Fatal(err)
		}

		out := consoletest.NewStubOutput()
		io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
		mgr := migrations.NewManager(adapter, src, io)
		if err := mgr.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
			t.Fatalf("Migrate up: %v", err)
		}
		has, err := adapter.HasTable(ctx, authentication.DefaultTokenTable)
		if err != nil || !has {
			t.Fatalf("HasTable after migrate = %v, %v; want true", has, err)
		}
		hasIdx, err := adapter.HasIndex(ctx, authentication.DefaultTokenTable, "token_hash")
		if err != nil || !hasIdx {
			t.Fatalf("HasIndex(token_hash) = %v, %v; want true", hasIdx, err)
		}

		// Idempotent EnsureTokenSchema succeeds when table already exists.
		if err := authentication.EnsureTokenSchema(ctx, conn); err != nil {
			t.Fatalf("EnsureTokenSchema existing table: %v", err)
		}

		// Reversible Change migration rolls back cleanly.
		if err := mgr.Rollback(ctx, "0", false, true, false); err != nil {
			t.Fatalf("Rollback: %v", err)
		}
		has, err = adapter.HasTable(ctx, authentication.DefaultTokenTable)
		if err != nil || has {
			t.Fatalf("HasTable after rollback = %v, %v; want false", has, err)
		}

		// EnsureTokenSchema creates the table cleanly when absent.
		if err := authentication.EnsureTokenSchema(ctx, conn); err != nil {
			t.Fatalf("EnsureTokenSchema fresh: %v", err)
		}
		has, err = adapter.HasTable(ctx, authentication.DefaultTokenTable)
		if err != nil || !has {
			t.Fatalf("HasTable after EnsureTokenSchema = %v, %v; want true", has, err)
		}
	})
}

func TestTokenStoreLifecycleAndHashStorage(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openAuthTokensDB(t, dsn)
		store := authentication.NewTokenStore(conn)

		meta := map[string]any{"email": "alice@example.com", "ip": "127.0.0.1"}
		rawToken, issued, err := store.Issue(ctx, "user-42", authentication.TokenPurposeEmailVerify, time.Hour, meta)
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}
		if rawToken == "" || issued == nil {
			t.Fatalf("expected rawToken and issued token, got %q %v", rawToken, issued)
		}
		if issued.TokenHash == rawToken || len(issued.TokenHash) != 64 {
			t.Fatalf("expected 64-char SHA-256 hash distinct from raw token, got %q", issued.TokenHash)
		}
		if issued.TokenHash != authentication.HashToken(rawToken) {
			t.Fatalf("TokenHash mismatch: got %q want %q", issued.TokenHash, authentication.HashToken(rawToken))
		}

		// Verify plaintext rawToken is never stored anywhere in the DB row.
		rows, err := conn.Query(ctx, "SELECT token_hash, metadata FROM "+conn.QuoteIdentifier(authentication.DefaultTokenTable)+" WHERE id = ?", issued.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		if !rows.Next() {
			t.Fatal("expected stored token row")
		}
		var dbHash, dbMeta string
		if err := rows.Scan(&dbHash, &dbMeta); err != nil {
			t.Fatal(err)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if dbHash == rawToken || dbHash != issued.TokenHash {
			t.Fatalf("db token_hash = %q, want %q (never raw %q)", dbHash, issued.TokenHash, rawToken)
		}

		// Tampered token fails.
		if _, err := store.Consume(ctx, authentication.TokenPurposeEmailVerify, rawToken+"x"); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("tampered Consume err = %v, want ErrInvalidOrExpiredToken", err)
		}

		// Wrong purpose fails without consuming the token.
		if _, err := store.Consume(ctx, authentication.TokenPurposePasswordReset, rawToken); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("wrong purpose Consume err = %v, want ErrInvalidOrExpiredToken", err)
		}

		// Valid single-use Consume succeeds once and returns metadata.
		consumed, err := store.Consume(ctx, authentication.TokenPurposeEmailVerify, rawToken)
		if err != nil {
			t.Fatalf("Consume: %v", err)
		}
		if consumed.UserID != "user-42" || consumed.UsedAt == nil {
			t.Fatalf("consumed = %+v", consumed)
		}
		if consumed.Metadata["email"] != "alice@example.com" {
			t.Fatalf("consumed metadata = %v", consumed.Metadata)
		}

		// Replay fails with ErrInvalidOrExpiredToken.
		if _, err := store.Consume(ctx, authentication.TokenPurposeEmailVerify, rawToken); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("replay Consume err = %v, want ErrInvalidOrExpiredToken", err)
		}
	})
}

func TestTokenStoreExpiryAndPruneCleanupJob(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openAuthTokensDB(t, dsn)
		if err := jobs.EnsureSchema(ctx, conn); err != nil {
			t.Fatalf("jobs.EnsureSchema: %v", err)
		}

		var mu sync.Mutex
		now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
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

		store := authentication.NewTokenStore(conn, authentication.WithTokenClock(clock))
		expiredRaw, _, err := store.Issue(ctx, "u1", authentication.TokenPurposePasswordReset, 10*time.Minute, nil)
		if err != nil {
			t.Fatal(err)
		}
		activeRaw, _, err := store.Issue(ctx, "u2", authentication.TokenPurposePasswordReset, time.Hour, nil)
		if err != nil {
			t.Fatal(err)
		}

		advance(15 * time.Minute)

		if _, err := store.Consume(ctx, authentication.TokenPurposePasswordReset, expiredRaw); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("expired Consume err = %v, want ErrInvalidOrExpiredToken", err)
		}
		if _, err := store.Verify(ctx, authentication.TokenPurposePasswordReset, expiredRaw); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("expired Verify err = %v, want ErrInvalidOrExpiredToken", err)
		}

		reg := jobs.NewRegistry()
		authentication.RegisterTokenCleanupJob(reg, store)
		q := jobs.NewQueue(conn)
		if _, err := q.Enqueue(ctx, authentication.TokenCleanupJobKind, nil); err != nil {
			t.Fatalf("Enqueue cleanup job: %v", err)
		}
		worker := jobs.NewWorker(conn, reg)
		processed, err := worker.ProcessAll(ctx)
		if err != nil || processed != 1 {
			t.Fatalf("ProcessAll = %d, %v; want 1, nil", processed, err)
		}

		// Active token remains valid after cleanup job ran.
		if _, err := store.Consume(ctx, authentication.TokenPurposePasswordReset, activeRaw); err != nil {
			t.Fatalf("active token after prune: %v", err)
		}

		// Direct PruneExpired returns 0 when nothing else is expired.
		n, err := store.PruneExpired(ctx)
		if err != nil || n != 0 {
			t.Fatalf("PruneExpired = %d, %v; want 0, nil", n, err)
		}
	})
}

func TestTokenStoreAPITokenVerifyAndRevokeForUser(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openAuthTokensDB(t, dsn)
		store := authentication.NewTokenStore(conn)

		apiRaw, _, err := store.Issue(ctx, "u-api", authentication.TokenPurposeAPIToken, 24*time.Hour, map[string]any{"scope": "read"})
		if err != nil {
			t.Fatal(err)
		}
		verifyRaw, _, err := store.Issue(ctx, "u-api", authentication.TokenPurposeEmailVerify, 24*time.Hour, nil)
		if err != nil {
			t.Fatal(err)
		}

		// Verify can be called repeatedly without consuming the API token.
		for i := range 3 {
			tok, err := store.Verify(ctx, authentication.TokenPurposeAPIToken, apiRaw)
			if err != nil || tok.UserID != "u-api" || tok.Metadata["scope"] != "read" {
				t.Fatalf("Verify attempt %d: tok=%+v err=%v", i, tok, err)
			}
		}

		// Revoking only email_verify leaves api_token active.
		if err := store.RevokeForUser(ctx, "u-api", authentication.TokenPurposeEmailVerify); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Consume(ctx, authentication.TokenPurposeEmailVerify, verifyRaw); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("revoked email_verify err = %v, want ErrInvalidOrExpiredToken", err)
		}
		if _, err := store.Verify(ctx, authentication.TokenPurposeAPIToken, apiRaw); err != nil {
			t.Fatalf("api_token should still verify: %v", err)
		}

		// Revoking all purposes invalidates api_token too.
		if err := store.RevokeForUser(ctx, "u-api", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Verify(ctx, authentication.TokenPurposeAPIToken, apiRaw); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("revoked api_token err = %v, want ErrInvalidOrExpiredToken", err)
		}
	})
}

func TestTokenStoreConcurrentConsumeRace(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openAuthTokensDB(t, dsn)
		store := authentication.NewTokenStore(conn)

		rawToken, _, err := store.Issue(ctx, "race-user", authentication.TokenPurposePasswordReset, time.Hour, nil)
		if err != nil {
			t.Fatal(err)
		}

		const workers = 10
		start := make(chan struct{})
		var wg sync.WaitGroup
		var successes atomic.Int32
		var invalid atomic.Int32

		for range workers {
			wg.Go(func() {
				<-start
				_, err := store.Consume(ctx, authentication.TokenPurposePasswordReset, rawToken)
				switch {
				case err == nil:
					successes.Add(1)
				case errors.Is(err, authentication.ErrInvalidOrExpiredToken):
					invalid.Add(1)
				default:
					t.Errorf("unexpected Consume error: %v", err)
				}
			})
		}

		close(start)
		wg.Wait()

		if successes.Load() != 1 || invalid.Load() != workers-1 {
			t.Fatalf("concurrent Consume: successes=%d invalid=%d, want 1 and %d", successes.Load(), invalid.Load(), workers-1)
		}
	})
}
