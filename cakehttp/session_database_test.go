package cakehttp_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/gocake-dev/gocake/cakehttp"
)

func openTestSQLiteDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "sessions.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func extractAuthUserID(raw []byte) string {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	switch v := m["Auth"].(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return fmt.Sprintf("%.0f", v)
	case map[string]any:
		if id, ok := v["id"]; ok && id != nil {
			return fmt.Sprint(id)
		}
	}
	return ""
}

func TestDatabaseSessionLegacyThreeColumnCompatibility(t *testing.T) {
	ctx := context.Background()
	db := openTestSQLiteDB(t)
	if _, err := db.ExecContext(ctx, `CREATE TABLE sessions (id TEXT PRIMARY KEY, data BLOB, expires INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}

	handler, err := cakehttp.NewDatabaseSessionHandler(cakehttp.DatabaseSessionConfig{DB: db})
	if err != nil {
		t.Fatal(err)
	}
	if err := handler.Write(ctx, "s1", []byte(`{"Auth":42}`), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatalf("Write on 3-column table: %v", err)
	}
	got, found, err := handler.Read(ctx, "s1")
	if err != nil || !found || string(got) != `{"Auth":42}` {
		t.Fatalf("Read = (%q, %v, %v)", got, found, err)
	}
	if err := handler.InvalidateByUserID(ctx, "42"); !errors.Is(err, cakehttp.ErrMissingUserIDColumn) {
		t.Fatalf("InvalidateByUserID without UserIDColumn = %v, want ErrMissingUserIDColumn", err)
	}
}

func TestDatabaseSessionUserIDColumnAndBulkInvalidation(t *testing.T) {
	ctx := context.Background()
	db := openTestSQLiteDB(t)
	if _, err := db.ExecContext(ctx, `CREATE TABLE sessions (
		id TEXT PRIMARY KEY,
		data BLOB,
		expires INTEGER NOT NULL,
		user_id TEXT NULL
	)`); err != nil {
		t.Fatal(err)
	}

	handler, err := cakehttp.NewDatabaseSessionHandler(cakehttp.DatabaseSessionConfig{
		DB:            db,
		UserIDColumn:  "user_id",
		ExtractUserID: extractAuthUserID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Signature matches authentication.SessionInvalidatorFunc.
	invalidator := handler.InvalidateByUserID

	// Anonymous session writes NULL into user_id; authenticated sessions write user_id.
	if err := handler.Write(ctx, "anon", []byte(`{"Flash":"hi"}`), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if err := handler.Write(ctx, "u42_web", []byte(`{"Auth":42}`), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if err := handler.Write(ctx, "u42_mobile", []byte(`{"Auth":{"id":"42"}}`), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if err := handler.Write(ctx, "u99_web", []byte(`{"Auth":99}`), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatal(err)
	}

	var anonUserID sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT user_id FROM sessions WHERE id = 'anon'`).Scan(&anonUserID); err != nil {
		t.Fatal(err)
	}
	if anonUserID.Valid {
		t.Fatalf("expected NULL user_id for anonymous session, got %q", anonUserID.String)
	}

	// Loaded update clears user_id to NULL if Auth is removed.
	if err := handler.Write(ctx, "anon", []byte(`{"Auth":42}`), cakehttp.SessionWrite{Lifetime: time.Hour, Loaded: true}); err != nil {
		t.Fatal(err)
	}
	if err := handler.Write(ctx, "anon", []byte(`{"Flash":"logged_out"}`), cakehttp.SessionWrite{Lifetime: time.Hour, Loaded: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT user_id FROM sessions WHERE id = 'anon'`).Scan(&anonUserID); err != nil || anonUserID.Valid {
		t.Fatalf("expected NULL user_id after clearing Auth, got (%+v, %v)", anonUserID, err)
	}

	// Empty userID is a safe no-op.
	if err := invalidator(ctx, ""); err != nil {
		t.Fatal(err)
	}

	// Bulk invalidation for user 42 removes both u42 sessions while preserving u99 and anon.
	if err := invalidator(ctx, "42"); err != nil {
		t.Fatalf("InvalidateByUserID(42): %v", err)
	}
	for _, gone := range []string{"u42_web", "u42_mobile"} {
		if _, found, err := handler.Read(ctx, gone); err != nil || found {
			t.Errorf("session %q should be deleted, got found=%v err=%v", gone, found, err)
		}
	}
	for _, kept := range []string{"anon", "u99_web"} {
		if _, found, err := handler.Read(ctx, kept); err != nil || !found {
			t.Errorf("session %q should remain, got found=%v err=%v", kept, found, err)
		}
	}
}

type minimalSessionTable struct{}

func (minimalSessionTable) Alias() string      { return "Sessions" }
func (minimalSessionTable) Table() string      { return "sessions" }
func (minimalSessionTable) PrimaryKey() string { return "id" }
func (minimalSessionTable) FindSession(context.Context, string) ([]byte, bool, error) {
	return nil, false, nil
}
func (minimalSessionTable) SaveSession(context.Context, string, []byte, int64, bool) error {
	return nil
}
func (minimalSessionTable) DeleteSession(context.Context, string) error       { return nil }
func (minimalSessionTable) DeleteExpired(context.Context, int64) (int, error) { return 0, nil }

func TestDatabaseSessionInvalidateUnsupportedBackend(t *testing.T) {
	handler, err := cakehttp.NewDatabaseSessionHandler(cakehttp.DatabaseSessionConfig{
		TableBackend: minimalSessionTable{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := handler.InvalidateByUserID(context.Background(), "42"); !errors.Is(err, cakehttp.ErrUserSessionInvalidationUnsupported) {
		t.Fatalf("err = %v, want ErrUserSessionInvalidationUnsupported", err)
	}
}

func TestDatabaseSessionSQLIdentifierValidation(t *testing.T) {
	db := openTestSQLiteDB(t)

	for _, bad := range []cakehttp.DatabaseSessionConfig{
		{DB: db, Table: "sessions; DROP TABLE users"},
		{DB: db, Table: "1sessions"},
		{DB: db, PrimaryKey: "id OR 1=1"},
		{DB: db, UserIDColumn: "user_id--"},
		{DB: db, UserIDColumn: "user.id"},
	} {
		if _, err := cakehttp.NewDatabaseSessionHandler(bad); !errors.Is(err, cakehttp.ErrInvalidSessionIdentifier) {
			t.Fatalf("NewDatabaseSessionHandler(%+v) err = %v, want ErrInvalidSessionIdentifier", bad, err)
		}
	}

	for _, pair := range [][2]string{
		{"bad table", "id"},
		{"sessions", "bad-pk"},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatalf("expected NewSQLSessionTable(%q, %q) to panic", pair[0], pair[1])
				}
			}()
			_ = cakehttp.NewSQLSessionTable(db, pair[0], pair[1])
		}()
	}

	// Post-construction mutation of UserIDColumn is also rejected at query time.
	tbl := cakehttp.NewSQLSessionTable(db, "sessions", "id")
	tbl.UserIDColumn = "user_id; --"
	tbl.ExtractUserID = extractAuthUserID
	if err := tbl.SaveSession(context.Background(), "s1", []byte(`{"Auth":1}`), 9999999999, false); !errors.Is(err, cakehttp.ErrInvalidSessionIdentifier) {
		t.Fatalf("SaveSession with invalid UserIDColumn = %v, want ErrInvalidSessionIdentifier", err)
	}
	if err := tbl.DeleteByUserID(context.Background(), "1"); !errors.Is(err, cakehttp.ErrInvalidSessionIdentifier) {
		t.Fatalf("DeleteByUserID with invalid UserIDColumn = %v, want ErrInvalidSessionIdentifier", err)
	}
}
