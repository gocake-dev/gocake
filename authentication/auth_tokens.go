package authentication

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/migrations"
)

const (
	// DefaultTokenTable is the default database table used by TokenStore and
	// CreateAuthTokens.
	DefaultTokenTable = "gocake_auth_tokens" //nolint:gosec // table identifier, not a credential

	// TokenMigrationVersion is the timestamp version of CreateAuthTokens.
	TokenMigrationVersion int64 = 20260102000000

	// TokenCleanupJobKind is the jobs kind registered by RegisterTokenCleanupJob.
	TokenCleanupJobKind = "gocake.auth.prune_tokens" //nolint:gosec // background job kind name, not a credential

	// Token purposes stored in gocake_auth_tokens.purpose.
	TokenPurposeEmailVerify   = "email_verify"
	TokenPurposePasswordReset = "password_reset"
	TokenPurposeAPIToken      = "api_token"
	TokenPurposeRefresh       = "refresh_token"

	tokenRawBytes   = 32
	tokenTimeLayout = "2006-01-02 15:04:05.000000"
)

var (
	// ErrInvalidOrExpiredToken is returned when a token is missing, unknown,
	// mismatched for the requested purpose, expired, or already consumed/revoked.
	ErrInvalidOrExpiredToken = errors.New("authentication: token is invalid, expired, or already used")

	// ErrRefreshTokenReused is returned by TokenStore.Rotate when an already
	// consumed refresh token is replayed, after revoking the entire token family.
	ErrRefreshTokenReused = errors.New("authentication: refresh token reuse detected; token family revoked")

	// ErrNilConnection is returned when TokenStore is called without a database
	// connection.
	ErrNilConnection = errors.New("authentication: database connection is required")
)

// CreateAuthTokens creates the gocake_auth_tokens table and its indexes across
// SQLite, MySQL/MariaDB, and PostgreSQL.
type CreateAuthTokens struct {
	migrations.BaseMigration
}

// Change defines the reversible schema creation for gocake_auth_tokens.
func (m *CreateAuthTokens) Change(ctx context.Context) error {
	tbl := buildAuthTokensTable(m.Adapter(), DefaultTokenTable, m.Table)
	return tbl.Create(ctx)
}

// TokenMigrations returns the migrations required by authentication tokens.
func TokenMigrations() []migrations.Migration {
	return []migrations.Migration{&CreateAuthTokens{}}
}

// TokenMigrationSource returns a new migrations.Source containing the token migrations.
func TokenMigrationSource() *migrations.Source {
	return RegisterTokenMigrations(migrations.NewSource())
}

// RegisterTokenMigrations adds the token migrations to src and returns src.
func RegisterTokenMigrations(src *migrations.Source) *migrations.Source {
	if src == nil {
		src = migrations.NewSource()
	}
	return src.Add(TokenMigrationVersion, &CreateAuthTokens{})
}

// EnsureTokenSchema creates the default gocake_auth_tokens table and indexes on
// conn if they do not already exist.
func EnsureTokenSchema(ctx context.Context, conn *database.Connection) error {
	return EnsureTokenTable(ctx, conn, DefaultTokenTable)
}

// EnsureTokenTable creates the named auth tokens table and indexes on conn if
// they do not already exist.
func EnsureTokenTable(ctx context.Context, conn *database.Connection, table string) error {
	if conn == nil {
		return ErrNilConnection
	}
	if table == "" {
		table = DefaultTokenTable
	}
	adapter, err := migrations.NewAdapter(conn, migrations.DefaultSchemaTable)
	if err != nil {
		return fmt.Errorf("authentication: create schema adapter: %w", err)
	}
	exists, err := adapter.HasTable(ctx, table)
	if err != nil {
		return fmt.Errorf("authentication: check table %q: %w", table, err)
	}
	if exists {
		return nil
	}

	err = retrySQLiteBusy(ctx, conn, func() error {
		exists, checkErr := adapter.HasTable(ctx, table)
		if checkErr != nil {
			return checkErr
		}
		if exists {
			return nil
		}
		tbl := buildAuthTokensTable(adapter, table, func(name string, opts migrations.Options) *migrations.Table {
			return migrations.NewTable(name, opts, adapter)
		})
		return tbl.Create(ctx)
	})
	if err == nil {
		return nil
	}
	if existsNow, checkErr := adapter.HasTable(ctx, table); checkErr == nil && existsNow {
		return nil
	}
	return fmt.Errorf("authentication: create table %q: %w", table, err)
}

func buildAuthTokensTable(
	adapter migrations.Adapter,
	tableName string,
	newTable func(name string, options migrations.Options) *migrations.Table,
) *migrations.Table {
	adapterType := ""
	if adapter != nil {
		adapterType = adapter.AdapterType()
	}

	var t *migrations.Table
	if adapterType == "sqlite" {
		// SQLite auto-increment requires INTEGER PRIMARY KEY AUTOINCREMENT (already 64-bit).
		t = newTable(tableName, nil)
	} else {
		t = newTable(tableName, migrations.Options{"id": false, "primary_key": "id"}).
			AddColumn("id", migrations.TypeBigInteger, migrations.Options{"identity": true, "null": false})
	}

	return t.
		AddColumn("user_id", migrations.TypeString, migrations.Options{"limit": 255, "null": false}).
		AddColumn("purpose", migrations.TypeString, migrations.Options{"limit": 64, "null": false}).
		AddColumn("token_hash", migrations.TypeString, migrations.Options{"limit": 64, "null": false}).
		AddColumn("family_id", migrations.TypeString, migrations.Options{"limit": 64, "null": true}).
		AddColumn("expires_at", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": false}).
		AddColumn("used_at", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": true}).
		AddColumn("consumed_at", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": true}).
		AddColumn("revoked_at", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": true}).
		AddColumn("metadata", migrations.TypeText, migrations.Options{"null": true}).
		AddColumn("created", migrations.TypeDatetime, migrations.Options{"limit": 6, "null": false, "default": "CURRENT_TIMESTAMP"}).
		AddIndex([]string{"token_hash"}, migrations.Options{"name": "idx_" + tableName + "_token_hash", "unique": true}).
		AddIndex([]string{"user_id", "purpose"}, migrations.Options{"name": "idx_" + tableName + "_user_purpose"}).
		AddIndex([]string{"family_id"}, migrations.Options{"name": "idx_" + tableName + "_family_id"}).
		AddIndex([]string{"expires_at"}, migrations.Options{"name": "idx_" + tableName + "_expires_at"})
}

// AuthToken represents a stored hashed token record in gocake_auth_tokens.
// The plaintext raw token is never persisted or attached to AuthToken.
type AuthToken struct {
	ID         int64
	UserID     string
	Purpose    string
	TokenHash  string `json:"-"`
	FamilyID   string
	ExpiresAt  time.Time
	UsedAt     *time.Time
	ConsumedAt *time.Time
	RevokedAt  *time.Time
	Metadata   map[string]any
	Created    time.Time
}

// TokenStore issues, consumes, verifies, revokes, and prunes SHA-256 hashed
// authentication tokens backed by SQLite, MySQL/MariaDB, or PostgreSQL.
type TokenStore struct {
	conn  *database.Connection
	table string
	now   func() time.Time
}

// TokenStoreOption configures a TokenStore created with NewTokenStore.
type TokenStoreOption func(*TokenStore)

// WithTokenTable overrides the database table used by TokenStore (defaults to
// DefaultTokenTable).
func WithTokenTable(name string) TokenStoreOption {
	return func(s *TokenStore) {
		if name != "" {
			s.table = name
		}
	}
}

// WithTokenClock overrides the clock used by TokenStore (intended for testing).
func WithTokenClock(fn func() time.Time) TokenStoreOption {
	return func(s *TokenStore) {
		if fn != nil {
			s.now = fn
		}
	}
}

// NewTokenStore constructs a TokenStore backed by conn.
func NewTokenStore(conn *database.Connection, opts ...TokenStoreOption) *TokenStore {
	s := &TokenStore{
		conn:  conn,
		table: DefaultTokenTable,
		now:   time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// HashToken returns the lowercase 64-character hex SHA-256 digest of rawToken.
func HashToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

// Issue generates a 32-byte CSPRNG raw token, stores only its SHA-256 hex
// digest in the database, and returns the raw token (once) alongside the saved
// AuthToken metadata. Plaintext rawToken is never persisted or logged.
func (s *TokenStore) Issue(ctx context.Context, userID, purpose string, ttl time.Duration, metadata map[string]any) (string, *AuthToken, error) {
	if s == nil || s.conn == nil {
		return "", nil, ErrNilConnection
	}
	if userID == "" {
		return "", nil, errors.New("authentication: userID must not be empty")
	}
	if purpose == "" {
		return "", nil, errors.New("authentication: purpose must not be empty")
	}
	if ttl <= 0 {
		return "", nil, errors.New("authentication: token ttl must be positive")
	}

	var metaVal any
	var metaCopy map[string]any
	if len(metadata) > 0 {
		rawMeta, err := json.Marshal(metadata)
		if err != nil {
			return "", nil, fmt.Errorf("authentication: marshal token metadata: %w", err)
		}
		metaVal = string(rawMeta)
		metaCopy = maps.Clone(metadata)
	}

	rawBytes := make([]byte, tokenRawBytes)
	if _, err := rand.Read(rawBytes); err != nil {
		return "", nil, fmt.Errorf("authentication: generate random token: %w", err)
	}
	rawToken := base64.RawURLEncoding.EncodeToString(rawBytes)
	tokenHash := HashToken(rawToken)

	familyID := ""
	var familyVal any
	if purpose == TokenPurposeRefresh {
		if fid, ok := metadata["family_id"].(string); ok && fid != "" {
			familyID = fid
		} else {
			fb := make([]byte, 16)
			if _, err := rand.Read(fb); err != nil {
				return "", nil, fmt.Errorf("authentication: generate refresh family id: %w", err)
			}
			familyID = hex.EncodeToString(fb)
		}
		familyVal = familyID
	}

	now := s.now().UTC().Truncate(time.Microsecond)
	expiresAt := now.Add(ttl)
	nowText := formatTokenTime(now)
	expiresText := formatTokenTime(expiresAt)

	qi := s.conn.QuoteIdentifier
	insertSQL := fmt.Sprintf(
		"INSERT INTO %s (%s, %s, %s, %s, %s, %s, %s, %s, %s, %s) VALUES (?, ?, ?, ?, ?, NULL, NULL, NULL, ?, ?)",
		qi(s.table),
		qi("user_id"), qi("purpose"), qi("token_hash"), qi("family_id"),
		qi("expires_at"), qi("used_at"), qi("consumed_at"), qi("revoked_at"),
		qi("metadata"), qi("created"),
	)

	var id int64
	if err := retrySQLiteBusy(ctx, s.conn, func() error {
		if s.conn.Driver().InsertIDReturning() {
			rows, qErr := s.conn.Query(ctx, insertSQL+" RETURNING "+qi("id"), userID, purpose, tokenHash, familyVal, expiresText, metaVal, nowText)
			if qErr != nil {
				return qErr
			}
			defer func() { _ = rows.Close() }()
			if !rows.Next() {
				if rErr := rows.Err(); rErr != nil {
					return rErr
				}
				return database.ErrNoRowInserted
			}
			if sErr := rows.Scan(&id); sErr != nil {
				return sErr
			}
			return rows.Err()
		}
		res, eErr := s.conn.Execute(ctx, insertSQL, userID, purpose, tokenHash, familyVal, expiresText, metaVal, nowText)
		if eErr != nil {
			return eErr
		}
		var lErr error
		id, lErr = res.LastInsertId()
		return lErr
	}); err != nil {
		return "", nil, err
	}

	return rawToken, &AuthToken{
		ID:        id,
		UserID:    userID,
		Purpose:   purpose,
		TokenHash: tokenHash,
		FamilyID:  familyID,
		ExpiresAt: expiresAt,
		Metadata:  metaCopy,
		Created:   now,
	}, nil
}

// Rotate atomically consumes a refresh token (purpose TokenPurposeRefresh)
// and issues a successor refresh token in the same family_id inside a single
// database transaction.
//
// If rawToken was already consumed (replay detected), Rotate revokes the
// entire token family and returns ErrRefreshTokenReused. Unknown, expired, or
// previously revoked tokens return ErrInvalidOrExpiredToken.
func (s *TokenStore) Rotate(ctx context.Context, rawToken string, ttl time.Duration) (string, *AuthToken, error) {
	if s == nil || s.conn == nil {
		return "", nil, ErrNilConnection
	}
	if rawToken == "" {
		return "", nil, ErrInvalidOrExpiredToken
	}
	if ttl <= 0 {
		return "", nil, errors.New("authentication: token ttl must be positive")
	}

	tokenHash := HashToken(rawToken)
	now := s.now().UTC().Truncate(time.Microsecond)
	expiresAt := now.Add(ttl)
	nowText := formatTokenTime(now)
	expiresText := formatTokenTime(expiresAt)
	qi := s.conn.QuoteIdentifier

	claimSQL := fmt.Sprintf(
		"UPDATE %s SET %s = ?, %s = ? WHERE %s = ? AND %s = ? AND %s IS NULL AND %s IS NULL AND %s IS NULL AND %s > ?",
		qi(s.table),
		qi("consumed_at"), qi("used_at"),
		qi("token_hash"), qi("purpose"),
		qi("consumed_at"), qi("used_at"), qi("revoked_at"),
		qi("expires_at"),
	)
	selectSQL := fmt.Sprintf(
		"SELECT %s FROM %s WHERE %s = ? AND %s = ?",
		tokenSelectColumns(s.conn), qi(s.table), qi("token_hash"), qi("purpose"),
	)
	if drv := s.conn.Driver().Name(); drv == "Mysql" || drv == "Postgres" {
		// Use a locking current read so concurrent Rotate callers under
		// REPEATABLE READ (MySQL) observe the freshly committed consumed_at
		// timestamp instead of a stale MVCC snapshot.
		selectSQL += " FOR UPDATE"
	}
	revokeFamilySQL := fmt.Sprintf(
		"UPDATE %s SET %s = ?, %s = COALESCE(%s, ?) WHERE %s = ? AND %s IS NULL",
		qi(s.table),
		qi("revoked_at"), qi("used_at"), qi("used_at"),
		qi("family_id"), qi("revoked_at"),
	)
	insertSQL := fmt.Sprintf(
		"INSERT INTO %s (%s, %s, %s, %s, %s, %s, %s, %s, %s, %s) VALUES (?, ?, ?, ?, ?, NULL, NULL, NULL, ?, ?)",
		qi(s.table),
		qi("user_id"), qi("purpose"), qi("token_hash"), qi("family_id"),
		qi("expires_at"), qi("used_at"), qi("consumed_at"), qi("revoked_at"),
		qi("metadata"), qi("created"),
	)

	var (
		newRaw   string
		newTok   *AuthToken
		reused   bool
		notFound bool
	)

	err := retryTx(ctx, s.conn, func() error {
		newRaw = ""
		newTok = nil
		reused = false
		notFound = false

		run := func(txCtx context.Context) error {
			res, eErr := s.conn.Execute(txCtx, claimSQL, nowText, nowText, tokenHash, TokenPurposeRefresh, nowText)
			if eErr != nil {
				return eErr
			}
			n, aErr := res.RowsAffected()
			if aErr != nil {
				return aErr
			}
			if n == 0 {
				// Inspect why the claim failed: replay of an already-consumed token revokes the entire family.
				rows, qErr := s.conn.Query(txCtx, selectSQL, tokenHash, TokenPurposeRefresh)
				if qErr != nil {
					return qErr
				}
				defer func() { _ = rows.Close() }()
				if !rows.Next() {
					if rErr := rows.Err(); rErr != nil {
						return rErr
					}
					notFound = true
					return nil
				}
				existing, sErr := scanAuthToken(rows)
				if sErr != nil {
					return sErr
				}
				if rErr := rows.Err(); rErr != nil {
					return rErr
				}
				_ = rows.Close()

				if existing.ConsumedAt != nil {
					if existing.FamilyID != "" {
						if _, revErr := s.conn.Execute(txCtx, revokeFamilySQL, nowText, nowText, existing.FamilyID); revErr != nil {
							return revErr
						}
					}
					reused = true
					return nil
				}
				notFound = true
				return nil
			}

			// Claim succeeded: load the claimed token to preserve user_id, family_id, and metadata.
			rows, qErr := s.conn.Query(txCtx, selectSQL, tokenHash, TokenPurposeRefresh)
			if qErr != nil {
				return qErr
			}
			defer func() { _ = rows.Close() }()
			if !rows.Next() {
				if rErr := rows.Err(); rErr != nil {
					return rErr
				}
				notFound = true
				return nil
			}
			claimed, sErr := scanAuthToken(rows)
			if sErr != nil {
				return sErr
			}
			if rErr := rows.Err(); rErr != nil {
				return rErr
			}
			_ = rows.Close()

			familyID := claimed.FamilyID
			if familyID == "" {
				fb := make([]byte, 16)
				if _, rErr := rand.Read(fb); rErr != nil {
					return fmt.Errorf("authentication: generate refresh family id: %w", rErr)
				}
				familyID = hex.EncodeToString(fb)
			}

			var metaVal any
			var metaCopy map[string]any
			if len(claimed.Metadata) > 0 {
				rawMeta, mErr := json.Marshal(claimed.Metadata)
				if mErr != nil {
					return mErr
				}
				metaVal = string(rawMeta)
				metaCopy = maps.Clone(claimed.Metadata)
			}

			rawBytes := make([]byte, tokenRawBytes)
			if _, rErr := rand.Read(rawBytes); rErr != nil {
				return fmt.Errorf("authentication: generate random token: %w", rErr)
			}
			candidateRaw := base64.RawURLEncoding.EncodeToString(rawBytes)
			candidateHash := HashToken(candidateRaw)

			var newID int64
			if s.conn.Driver().InsertIDReturning() {
				insRows, insErr := s.conn.Query(txCtx, insertSQL+" RETURNING "+qi("id"),
					claimed.UserID, TokenPurposeRefresh, candidateHash, familyID, expiresText, metaVal, nowText)
				if insErr != nil {
					return insErr
				}
				defer func() { _ = insRows.Close() }()
				if !insRows.Next() {
					if rErr := insRows.Err(); rErr != nil {
						return rErr
					}
					return database.ErrNoRowInserted
				}
				if scErr := insRows.Scan(&newID); scErr != nil {
					return scErr
				}
				if rErr := insRows.Err(); rErr != nil {
					return rErr
				}
			} else {
				insRes, insErr := s.conn.Execute(txCtx, insertSQL,
					claimed.UserID, TokenPurposeRefresh, candidateHash, familyID, expiresText, metaVal, nowText)
				if insErr != nil {
					return insErr
				}
				var lErr error
				newID, lErr = insRes.LastInsertId()
				if lErr != nil {
					return lErr
				}
			}

			newRaw = candidateRaw
			newTok = &AuthToken{
				ID:        newID,
				UserID:    claimed.UserID,
				Purpose:   TokenPurposeRefresh,
				TokenHash: candidateHash,
				FamilyID:  familyID,
				ExpiresAt: expiresAt,
				Metadata:  metaCopy,
				Created:   now,
			}
			return nil
		}

		if s.conn.InTransaction(ctx) {
			return run(ctx)
		}
		return s.conn.Transactional(ctx, run)
	})
	if err != nil {
		return "", nil, err
	}
	if reused {
		return "", nil, ErrRefreshTokenReused
	}
	if notFound || newTok == nil {
		return "", nil, ErrInvalidOrExpiredToken
	}
	return newRaw, newTok, nil
}

// RevokeFamily revokes all active tokens belonging to familyID.
func (s *TokenStore) RevokeFamily(ctx context.Context, familyID string) error {
	if s == nil || s.conn == nil {
		return ErrNilConnection
	}
	if familyID == "" {
		return errors.New("authentication: familyID must not be empty")
	}
	nowText := formatTokenTime(s.now().UTC().Truncate(time.Microsecond))
	qi := s.conn.QuoteIdentifier
	query := fmt.Sprintf(
		"UPDATE %s SET %s = ?, %s = COALESCE(%s, ?) WHERE %s = ? AND %s IS NULL",
		qi(s.table), qi("revoked_at"), qi("used_at"), qi("used_at"), qi("family_id"), qi("revoked_at"),
	)
	return retrySQLiteBusy(ctx, s.conn, func() error {
		_, err := s.conn.Execute(ctx, query, nowText, nowText, familyID)
		return err
	})
}

// Consume atomically validates and marks a single-use token as used, returning
// ErrInvalidOrExpiredToken if the token does not exist, matches another
// purpose, has expired, or has already been consumed or revoked. Concurrent
// Consume calls with the same rawToken succeed at most once.
func (s *TokenStore) Consume(ctx context.Context, purpose, rawToken string) (*AuthToken, error) {
	if s == nil || s.conn == nil {
		return nil, ErrNilConnection
	}
	if purpose == "" || rawToken == "" {
		return nil, ErrInvalidOrExpiredToken
	}

	tokenHash := HashToken(rawToken)
	now := s.now().UTC().Truncate(time.Microsecond)
	nowText := formatTokenTime(now)
	qi := s.conn.QuoteIdentifier

	updateSQL := fmt.Sprintf(
		"UPDATE %s SET %s = ?, %s = ? WHERE %s = ? AND %s = ? AND %s IS NULL AND %s IS NULL AND %s > ?",
		qi(s.table),
		qi("used_at"), qi("consumed_at"),
		qi("token_hash"), qi("purpose"), qi("used_at"), qi("revoked_at"), qi("expires_at"),
	)

	if s.conn.Driver().Name() == "Postgres" {
		query := updateSQL + " RETURNING " + tokenSelectColumns(s.conn)
		rows, err := s.conn.Query(ctx, query, nowText, nowText, tokenHash, purpose, nowText)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		if !rows.Next() {
			if rErr := rows.Err(); rErr != nil {
				return nil, rErr
			}
			return nil, ErrInvalidOrExpiredToken
		}
		tok, err := scanAuthToken(rows)
		if err != nil {
			return nil, err
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return tok, nil
	}

	selectSQL := fmt.Sprintf(
		"SELECT %s FROM %s WHERE %s = ? AND %s = ?",
		tokenSelectColumns(s.conn), qi(s.table), qi("token_hash"), qi("purpose"),
	)
	if drv := s.conn.Driver().Name(); drv == "Mysql" || drv == "Postgres" {
		// Use a locking current read so concurrent Rotate callers under
		// REPEATABLE READ (MySQL) observe the freshly committed consumed_at
		// timestamp instead of a stale MVCC snapshot.
		selectSQL += " FOR UPDATE"
	}

	var tok *AuthToken
	err := retrySQLiteBusy(ctx, s.conn, func() error {
		tok = nil
		run := func(qCtx context.Context) error {
			res, eErr := s.conn.Execute(qCtx, updateSQL, nowText, nowText, tokenHash, purpose, nowText)
			if eErr != nil {
				return eErr
			}
			n, aErr := res.RowsAffected()
			if aErr != nil {
				return aErr
			}
			if n != 1 {
				return nil
			}
			rows, qErr := s.conn.Query(qCtx, selectSQL, tokenHash, purpose)
			if qErr != nil {
				return qErr
			}
			defer func() { _ = rows.Close() }()
			if !rows.Next() {
				return rows.Err()
			}
			scanned, sErr := scanAuthToken(rows)
			if sErr != nil {
				return sErr
			}
			if rErr := rows.Err(); rErr != nil {
				return rErr
			}
			tok = scanned
			return nil
		}
		if s.conn.InTransaction(ctx) {
			return run(ctx)
		}
		return s.conn.Transactional(ctx, run)
	})
	if err != nil {
		return nil, err
	}
	if tok == nil {
		return nil, ErrInvalidOrExpiredToken
	}
	return tok, nil
}

// Verify checks a non-single-use token (such as an API token) without marking
// it as used, returning ErrInvalidOrExpiredToken if missing, wrong purpose,
// revoked, or expired.
func (s *TokenStore) Verify(ctx context.Context, purpose, rawToken string) (*AuthToken, error) {
	if s == nil || s.conn == nil {
		return nil, ErrNilConnection
	}
	if purpose == "" || rawToken == "" {
		return nil, ErrInvalidOrExpiredToken
	}

	tokenHash := HashToken(rawToken)
	nowText := formatTokenTime(s.now().UTC().Truncate(time.Microsecond))
	qi := s.conn.QuoteIdentifier
	query := fmt.Sprintf(
		"SELECT %s FROM %s WHERE %s = ? AND %s = ? AND %s IS NULL AND %s IS NULL AND %s > ?",
		tokenSelectColumns(s.conn), qi(s.table),
		qi("token_hash"), qi("purpose"), qi("used_at"), qi("revoked_at"), qi("expires_at"),
	)

	var tok *AuthToken
	err := retrySQLiteBusy(ctx, s.conn, func() error {
		tok = nil
		rows, qErr := s.conn.Query(ctx, query, tokenHash, purpose, nowText)
		if qErr != nil {
			return qErr
		}
		defer func() { _ = rows.Close() }()
		if !rows.Next() {
			return rows.Err()
		}
		scanned, sErr := scanAuthToken(rows)
		if sErr != nil {
			return sErr
		}
		if rErr := rows.Err(); rErr != nil {
			return rErr
		}
		tok = scanned
		return nil
	})
	if err != nil {
		return nil, err
	}
	if tok == nil {
		return nil, ErrInvalidOrExpiredToken
	}
	return tok, nil
}

// RevokeForUser marks all active tokens for userID as revoked (setting used_at).
// If purpose is non-empty, only tokens for that purpose are revoked; if purpose
// is empty, all active tokens for userID are revoked.
func (s *TokenStore) RevokeForUser(ctx context.Context, userID, purpose string) error {
	if s == nil || s.conn == nil {
		return ErrNilConnection
	}
	if userID == "" {
		return errors.New("authentication: userID must not be empty")
	}

	nowText := formatTokenTime(s.now().UTC().Truncate(time.Microsecond))
	qi := s.conn.QuoteIdentifier

	var query string
	var args []any
	if purpose == "" {
		query = fmt.Sprintf(
			"UPDATE %s SET %s = ?, %s = ? WHERE %s = ? AND %s IS NULL AND %s IS NULL",
			qi(s.table), qi("used_at"), qi("revoked_at"), qi("user_id"), qi("used_at"), qi("revoked_at"),
		)
		args = []any{nowText, nowText, userID}
	} else {
		query = fmt.Sprintf(
			"UPDATE %s SET %s = ?, %s = ? WHERE %s = ? AND %s = ? AND %s IS NULL AND %s IS NULL",
			qi(s.table), qi("used_at"), qi("revoked_at"), qi("user_id"), qi("purpose"), qi("used_at"), qi("revoked_at"),
		)
		args = []any{nowText, nowText, userID, purpose}
	}

	return retrySQLiteBusy(ctx, s.conn, func() error {
		_, err := s.conn.Execute(ctx, query, args...)
		return err
	})
}

// RevokeByID revokes a single active token by id scoped to userID (returns false
// when no active matching token exists).
func (s *TokenStore) RevokeByID(ctx context.Context, userID string, tokenID int64) (bool, error) {
	if s == nil || s.conn == nil {
		return false, ErrNilConnection
	}
	if userID == "" || tokenID <= 0 {
		return false, nil
	}
	nowText := formatTokenTime(s.now().UTC().Truncate(time.Microsecond))
	qi := s.conn.QuoteIdentifier
	query := fmt.Sprintf(
		"UPDATE %s SET %s = ?, %s = ? WHERE %s = ? AND %s = ? AND %s IS NULL",
		qi(s.table), qi("used_at"), qi("revoked_at"), qi("id"), qi("user_id"), qi("revoked_at"),
	)
	var affected int64
	err := retrySQLiteBusy(ctx, s.conn, func() error {
		res, eErr := s.conn.Execute(ctx, query, nowText, nowText, tokenID, userID)
		if eErr != nil {
			return eErr
		}
		n, aErr := res.RowsAffected()
		if aErr != nil {
			return aErr
		}
		affected = n
		return nil
	})
	return affected > 0, err
}

// ListForUser returns non-revoked, non-expired tokens for userID and purpose
// (without plaintext secrets) ordered newest-first.
func (s *TokenStore) ListForUser(ctx context.Context, userID, purpose string) ([]*AuthToken, error) {
	if s == nil || s.conn == nil {
		return nil, ErrNilConnection
	}
	nowText := formatTokenTime(s.now().UTC().Truncate(time.Microsecond))
	qi := s.conn.QuoteIdentifier
	query := fmt.Sprintf(
		"SELECT %s, %s, %s, %s, %s, %s, %s FROM %s WHERE %s = ? AND %s = ? AND %s IS NULL AND %s > ? ORDER BY %s DESC",
		qi("id"), qi("user_id"), qi("purpose"), qi("family_id"), qi("expires_at"), qi("metadata"), qi("created"),
		qi(s.table), qi("user_id"), qi("purpose"), qi("revoked_at"), qi("expires_at"), qi("id"),
	)
	rows, err := s.conn.Query(ctx, query, userID, purpose, nowText)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []*AuthToken
	for rows.Next() {
		var (
			tok      AuthToken
			famRaw   sql.NullString
			expRaw   any
			metaRaw  sql.NullString
			creatRaw any
		)
		if err := rows.Scan(&tok.ID, &tok.UserID, &tok.Purpose, &famRaw, &expRaw, &metaRaw, &creatRaw); err != nil {
			return nil, err
		}
		if famRaw.Valid {
			tok.FamilyID = famRaw.String
		}
		if t, ok := parseTokenTimestamp(expRaw); ok {
			tok.ExpiresAt = t
		}
		if t, ok := parseTokenTimestamp(creatRaw); ok {
			tok.Created = t
		}
		if metaRaw.Valid && strings.TrimSpace(metaRaw.String) != "" {
			var m map[string]any
			if err := json.Unmarshal([]byte(metaRaw.String), &m); err == nil {
				tok.Metadata = m
			}
		}
		out = append(out, &tok)
	}
	return out, rows.Err()
}

func parseTokenTimestamp(raw any) (time.Time, bool) {
	switch v := raw.(type) {
	case time.Time:
		return v, true
	case string:
		for _, layout := range []string{tokenTimeLayout, time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, strings.TrimSpace(v)); err == nil {
				return t, true
			}
		}
	case []byte:
		return parseTokenTimestamp(string(v))
	}
	return time.Time{}, false
}

// PruneExpired deletes all token rows whose expires_at is at or before the
// current store time and returns the number of deleted rows.
func (s *TokenStore) PruneExpired(ctx context.Context) (int64, error) {
	if s == nil || s.conn == nil {
		return 0, ErrNilConnection
	}
	nowText := formatTokenTime(s.now().UTC().Truncate(time.Microsecond))
	qi := s.conn.QuoteIdentifier
	query := fmt.Sprintf("DELETE FROM %s WHERE %s <= ?", qi(s.table), qi("expires_at"))

	var deleted int64
	err := retrySQLiteBusy(ctx, s.conn, func() error {
		res, eErr := s.conn.Execute(ctx, query, nowText)
		if eErr != nil {
			return eErr
		}
		n, aErr := res.RowsAffected()
		if aErr != nil {
			return aErr
		}
		deleted = n
		return nil
	})
	return deleted, err
}

// RegisterTokenCleanupJob registers TokenCleanupJobKind ("gocake.auth.prune_tokens")
// on reg to prune expired tokens via store.PruneExpired. Panics if store is nil.
func RegisterTokenCleanupJob(reg *jobs.Registry, store *TokenStore) {
	if store == nil {
		panic("authentication: RegisterTokenCleanupJob requires a non-nil TokenStore")
	}
	jobs.Register(reg, TokenCleanupJobKind, func(ctx context.Context, _ struct{}) error {
		_, err := store.PruneExpired(ctx)
		return err
	})
}

func tokenSelectColumns(conn *database.Connection) string {
	cols := []string{"id", "user_id", "purpose", "token_hash", "family_id", "expires_at", "used_at", "consumed_at", "revoked_at", "metadata", "created"}
	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = conn.QuoteIdentifier(c)
	}
	return strings.Join(quoted, ", ")
}

type tokenRowScanner interface {
	Scan(dest ...any) error
}

func scanAuthToken(s tokenRowScanner) (*AuthToken, error) {
	var (
		tok         AuthToken
		familyID    sql.NullString
		expRaw      any
		usedRaw     any
		consumedRaw any
		revokedRaw  any
		meta        sql.NullString
		created     any
	)
	if err := s.Scan(&tok.ID, &tok.UserID, &tok.Purpose, &tok.TokenHash, &familyID, &expRaw, &usedRaw, &consumedRaw, &revokedRaw, &meta, &created); err != nil {
		return nil, err
	}
	if familyID.Valid {
		tok.FamilyID = familyID.String
	}
	if tm, ok, err := parseTokenTime(expRaw); err != nil {
		return nil, err
	} else if ok {
		tok.ExpiresAt = tm
	}
	if tm, ok, err := parseTokenTime(usedRaw); err != nil {
		return nil, err
	} else if ok {
		tok.UsedAt = &tm
	}
	if tm, ok, err := parseTokenTime(consumedRaw); err != nil {
		return nil, err
	} else if ok {
		tok.ConsumedAt = &tm
	}
	if tm, ok, err := parseTokenTime(revokedRaw); err != nil {
		return nil, err
	} else if ok {
		tok.RevokedAt = &tm
	}
	if meta.Valid && strings.TrimSpace(meta.String) != "" {
		if err := json.Unmarshal([]byte(meta.String), &tok.Metadata); err != nil {
			return nil, fmt.Errorf("authentication: decode token metadata: %w", err)
		}
	}
	if tm, ok, err := parseTokenTime(created); err != nil {
		return nil, err
	} else if ok {
		tok.Created = tm
	}
	return &tok, nil
}

func formatTokenTime(t time.Time) string {
	return t.UTC().Format(tokenTimeLayout)
}

var tokenTimeLayouts = []string{
	tokenTimeLayout,
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05",
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05",
}

func parseTokenTime(v any) (time.Time, bool, error) {
	if v == nil {
		return time.Time{}, false, nil
	}
	switch x := v.(type) {
	case time.Time:
		if x.IsZero() {
			return time.Time{}, false, nil
		}
		return x.UTC(), true, nil
	case []byte:
		return parseTokenTimeString(string(x))
	case string:
		return parseTokenTimeString(x)
	default:
		return time.Time{}, false, fmt.Errorf("authentication: unexpected timestamp type %T", v)
	}
}

func parseTokenTimeString(s string) (time.Time, bool, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "0000-00-00") {
		return time.Time{}, false, nil
	}
	for _, layout := range tokenTimeLayouts {
		if tm, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return tm.UTC(), true, nil
		}
	}
	return time.Time{}, false, fmt.Errorf("authentication: cannot parse timestamp %q", s)
}

func isSQLiteConn(conn *database.Connection) bool {
	return conn != nil && conn.Driver().Name() == "Sqlite"
}

func isSQLiteBusyErr(err error) bool {
	codeStr, ok := database.DriverErrorCode(err)
	if !ok {
		return false
	}
	code, convErr := strconv.Atoi(codeStr)
	if convErr != nil {
		return false
	}
	base := code & 0xff
	return base == 5 || base == 6 // SQLITE_BUSY or SQLITE_LOCKED
}

func isRetryableTxErr(conn *database.Connection, err error) bool {
	if isSQLiteConn(conn) {
		return isSQLiteBusyErr(err)
	}
	if codeStr, ok := database.DriverErrorCode(err); ok && codeStr == "1213" {
		return true // MySQL ER_LOCK_DEADLOCK
	}
	var sqlStateErr interface {
		error
		SQLState() string
	}
	if errors.As(err, &sqlStateErr) {
		switch sqlStateErr.SQLState() {
		case "40001", "40P01":
			return true
		}
	}
	return false
}

func retryTx(ctx context.Context, conn *database.Connection, fn func() error) error {
	if conn != nil && conn.InTransaction(ctx) {
		return fn()
	}
	const maxTries = 25
	wait := 5 * time.Millisecond
	for attempt := 0; ; attempt++ {
		err := fn()
		if err == nil || attempt >= maxTries || !isRetryableTxErr(conn, err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		wait = min(wait*2, 50*time.Millisecond)
	}
}

func retrySQLiteBusy(ctx context.Context, conn *database.Connection, fn func() error) error {
	if !isSQLiteConn(conn) {
		return fn()
	}
	const maxTries = 25
	wait := 5 * time.Millisecond
	for attempt := 0; ; attempt++ {
		err := fn()
		if err == nil || attempt >= maxTries || !isSQLiteBusyErr(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		wait = min(wait*2, 50*time.Millisecond)
	}
}
