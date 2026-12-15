package authentication_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/golang-jwt/jwt/v5"
)

func TestRefreshTokenRotationAndReplayDetectionAllDatabases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		ctx := context.Background()
		conn := openAuthTokensDB(t, dsn)

		now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
		clock := func() time.Time { return now }
		store := authentication.NewTokenStore(conn, authentication.WithTokenClock(clock))

		// 1. Issue initial refresh token -> assigns family_id.
		raw1, tok1, err := store.Issue(ctx, "user-7", authentication.TokenPurposeRefresh, 24*time.Hour, map[string]any{"device": "ios"})
		if err != nil {
			t.Fatalf("Issue refresh token: %v", err)
		}
		if tok1.FamilyID == "" {
			t.Fatal("expected non-empty FamilyID on refresh token")
		}

		// 2. Rotate once -> new token inherits same FamilyID and metadata.
		raw2, tok2, err := store.Rotate(ctx, raw1, 24*time.Hour)
		if err != nil {
			t.Fatalf("Rotate 1: %v", err)
		}
		if raw2 == "" || raw2 == raw1 || tok2.FamilyID != tok1.FamilyID {
			t.Fatalf("Rotate 1 mismatch: raw2=%q fam1=%q fam2=%q", raw2, tok1.FamilyID, tok2.FamilyID)
		}
		if tok2.Metadata["device"] != "ios" {
			t.Fatalf("Rotate 1 metadata = %v, want device=ios", tok2.Metadata)
		}

		// 3. Replay of already-consumed raw1 triggers ErrRefreshTokenReused AND revokes the whole family.
		if _, _, err := store.Rotate(ctx, raw1, 24*time.Hour); !errors.Is(err, authentication.ErrRefreshTokenReused) {
			t.Fatalf("replay err = %v, want ErrRefreshTokenReused", err)
		}

		// 4. Successor raw2 in the compromised family is now revoked and rejected.
		if _, _, err := store.Rotate(ctx, raw2, 24*time.Hour); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("post-revocation rotate(raw2) err = %v, want ErrInvalidOrExpiredToken", err)
		}
		if _, err := store.Verify(ctx, authentication.TokenPurposeRefresh, raw2); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("post-revocation Verify(raw2) err = %v, want ErrInvalidOrExpiredToken", err)
		}

		// 5. Concurrent Rotate race test on a fresh token: exactly one caller wins.
		rawRace, _, err := store.Issue(ctx, "user-8", authentication.TokenPurposeRefresh, 24*time.Hour, nil)
		if err != nil {
			t.Fatal(err)
		}
		var wins, reuses, otherErrs atomic.Int32
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				_, _, rErr := store.Rotate(ctx, rawRace, 24*time.Hour)
				switch {
				case rErr == nil:
					wins.Add(1)
				case errors.Is(rErr, authentication.ErrRefreshTokenReused):
					reuses.Add(1)
				default:
					otherErrs.Add(1)
				}
			})
		}
		wg.Wait()
		if wins.Load() != 1 {
			t.Fatalf("concurrent Rotate wins = %d, want 1 (reuses=%d otherErrs=%d)", wins.Load(), reuses.Load(), otherErrs.Load())
		}
		if reuses.Load() == 0 {
			t.Fatalf("expected concurrent replays to report ErrRefreshTokenReused, got 0")
		}

		// 6. Expired refresh token fails with ErrInvalidOrExpiredToken.
		rawExp, _, err := store.Issue(ctx, "user-9", authentication.TokenPurposeRefresh, time.Minute, nil)
		if err != nil {
			t.Fatal(err)
		}
		now = now.Add(2 * time.Minute)
		if _, _, err := store.Rotate(ctx, rawExp, time.Hour); !errors.Is(err, authentication.ErrInvalidOrExpiredToken) {
			t.Fatalf("expired Rotate err = %v, want ErrInvalidOrExpiredToken", err)
		}
	})
}

type versionedUser struct {
	ID           int    `orm:"id"`
	Email        string `orm:"email"`
	TokenVersion int    `orm:"token_version"`
}

type staticVersionIdentifier struct {
	user any
}

func (s *staticVersionIdentifier) Identify(_ context.Context, _ map[string]string) (any, error) {
	return s.user, nil
}
func (*staticVersionIdentifier) Errors() []string { return nil }

func TestJwtAuthenticatorTokenVersionRevocation(t *testing.T) {
	secret := "0123456789abcdef0123456789abcdef"
	sign := func(claims jwt.MapClaims) string {
		t.Helper()
		tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
		s, err := tok.SignedString([]byte(secret))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	user := &versionedUser{ID: 42, Email: "alice@example.com", TokenVersion: 3}
	ident := &staticVersionIdentifier{user: user}

	makeReq := func(tokenStr string) *cakehttp.ServerRequest {
		hr := httptest.NewRequest(http.MethodGet, "/api/me", nil)
		hr.Header.Set("Authorization", "Bearer "+tokenStr)
		return cakehttp.NewServerRequest(hr)
	}

	newAuth := func() *authentication.JwtAuthenticator {
		a, err := authentication.NewJwtAuthenticator(ident, authentication.JwtAuthenticatorConfig{
			SecretKey:         secret,
			UseIdentifier:     true,
			TokenVersionClaim: "ver",
			TokenVersionField: "token_version",
		})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}

	// 1. Matching token version succeeds.
	validTok := sign(jwt.MapClaims{"sub": "42", "ver": 3})
	res, err := newAuth().Authenticate(makeReq(validTok))
	if err != nil || !res.IsValid() {
		t.Fatalf("matching version: valid=%v status=%s err=%v", res.IsValid(), res.Status(), err)
	}

	// 2. User logs out / changes password -> token_version incremented to 4 -> old JWT rejected immediately!
	user.TokenVersion = 4
	res2, err := newAuth().Authenticate(makeReq(validTok))
	if err != nil {
		t.Fatal(err)
	}
	if res2.IsValid() || res2.Status() != authentication.StatusFailureCredentialsInvalid {
		t.Fatalf("revoked token: valid=%v status=%s, want FAILURE_CREDENTIALS_INVALID", res2.IsValid(), res2.Status())
	}

	// 3. JWT missing the version claim is also rejected.
	noVerTok := sign(jwt.MapClaims{"sub": "42"})
	res3, err := newAuth().Authenticate(makeReq(noVerTok))
	if err != nil {
		t.Fatal(err)
	}
	if res3.IsValid() || res3.Status() != authentication.StatusFailureCredentialsInvalid {
		t.Fatalf("missing ver claim: valid=%v status=%s", res3.IsValid(), res3.Status())
	}
}
