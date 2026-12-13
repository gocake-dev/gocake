package authentication

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/orm"
)

// UserIdentitiesTableName is the default SQL table storing linked OAuth2/OIDC identities.
const UserIdentitiesTableName = "gocake_user_identities"

// Errors returned by AccountLinker and SQLAccountLinker.
var (
	ErrUnverifiedEmailCollision        = errors.New("authentication: unverified OAuth email matches an existing account")
	ErrEmailCollision                  = errors.New("authentication: verified OAuth email matches an existing account and auto-linking is disabled")
	ErrLinkedUserNotFound              = errors.New("authentication: linked user record was not found")
	ErrIdentityAlreadyLinked           = errors.New("authentication: OAuth identity is already linked to another account")
	ErrMissingUserIdentitiesConnection = errors.New("authentication: SQLAccountLinker requires UsersTable or Connection")
)

// AccountLinker resolves an existing local user or links/provisions one from a
// normalized OAuth2Profile during an OAuth2/OIDC callback.
type AccountLinker interface {
	LinkOrCreateUser(ctx context.Context, profile *OAuth2Profile) (any, error)
}

// AccountLinkerFunc adapts a function into an AccountLinker.
type AccountLinkerFunc func(ctx context.Context, profile *OAuth2Profile) (any, error)

// LinkOrCreateUser implements AccountLinker.
func (f AccountLinkerFunc) LinkOrCreateUser(ctx context.Context, profile *OAuth2Profile) (any, error) {
	return f(ctx, profile)
}

// UserIdentity represents a row in the gocake_user_identities table.
type UserIdentity struct {
	ID             int64      `json:"id" orm:"id"`
	UserID         any        `json:"user_id" orm:"user_id"`
	Provider       string     `json:"provider" orm:"provider"`
	ProviderUserID string     `json:"provider_user_id" orm:"provider_user_id"`
	Email          string     `json:"email" orm:"email"`
	RawProfile     string     `json:"raw_profile" orm:"raw_profile"`
	Created        *time.Time `json:"created,omitempty" orm:"created"`
	Modified       *time.Time `json:"modified,omitempty" orm:"modified"`
}

// CreateUserIdentities is a reversible migrations.Migration that creates the
// gocake_user_identities table across SQLite, PostgreSQL, and MySQL/MariaDB.
type CreateUserIdentities struct {
	migrations.BaseMigration
	// TableName overrides UserIdentitiesTableName when non-empty.
	TableName string
	// UserIDType overrides the user_id column type; migrations.TypeInteger when empty.
	UserIDType string
}

// Change defines the reversible gocake_user_identities schema.
func (m *CreateUserIdentities) Change(ctx context.Context) error {
	tableName := m.TableName
	if tableName == "" {
		tableName = UserIdentitiesTableName
	}
	t := buildUserIdentitiesTable(m.Table(tableName, nil), m.Adapter().AdapterType(), m.UserIDType)
	return t.Create(ctx)
}

// CreateUserIdentitiesTable idempotently creates the gocake_user_identities table
// on conn without modifying the phinxlog migrations table.
func CreateUserIdentitiesTable(ctx context.Context, conn *database.Connection, tableName ...string) error {
	if conn == nil {
		return ErrMissingUserIdentitiesConnection
	}
	name := UserIdentitiesTableName
	if len(tableName) > 0 && tableName[0] != "" {
		name = tableName[0]
	}
	adapter, err := migrations.NewAdapter(conn, "")
	if err != nil {
		return err
	}
	exists, err := adapter.HasTable(ctx, name)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	return buildUserIdentitiesTable(migrations.NewTable(name, nil, adapter), adapter.AdapterType(), "").Create(ctx)
}

func buildUserIdentitiesTable(t *migrations.Table, adapterType, userIDType string) *migrations.Table {
	if userIDType == "" {
		userIDType = migrations.TypeInteger
	}
	providerOpts := migrations.Options{"limit": 64, "null": false}
	providerUserIDOpts := migrations.Options{"limit": 191, "null": false}
	switch adapterType {
	case "mysql":
		providerOpts["collation"] = "utf8mb4_bin"
		providerUserIDOpts["collation"] = "utf8mb4_bin"
	case "postgres":
		providerOpts["collation"] = "C"
		providerUserIDOpts["collation"] = "C"
	}
	return t.
		AddColumn("user_id", userIDType, migrations.Options{"null": false}).
		AddColumn("provider", migrations.TypeString, providerOpts).
		AddColumn("provider_user_id", migrations.TypeString, providerUserIDOpts).
		AddColumn("email", migrations.TypeString, migrations.Options{"limit": 255, "null": true}).
		AddColumn("raw_profile", migrations.TypeText, migrations.Options{"null": true}).
		AddColumn("created", migrations.TypeDatetime, migrations.Options{"null": true}).
		AddColumn("modified", migrations.TypeDatetime, migrations.Options{"null": true}).
		AddIndex([]string{"provider", "provider_user_id"}, migrations.Options{"unique": true}).
		AddIndex([]string{"user_id"}, nil)
}

// SQLAccountLinkerConfig configures a SQLAccountLinker.
type SQLAccountLinkerConfig[U any] struct {
	// UsersTable is the ORM table holding local user records. Required unless
	// Connection and FindUserByID are supplied.
	UsersTable *orm.Table[U]
	// Connection overrides the database connection used for gocake_user_identities;
	// derived from UsersTable.ConnectionName() when nil.
	Connection *database.Connection
	// TableName overrides UserIdentitiesTableName when non-empty.
	TableName string
	// IDField is the user primary key column on UsersTable; defaults to
	// UsersTable.PrimaryKey()[0] or "id".
	IDField string
	// EmailField is the email column on UsersTable; "email" when empty.
	EmailField string
	// AutoLinkByVerifiedEmail enables linking an unlinked OAuth login to an
	// existing user whose email matches profile.Email ONLY when
	// profile.EmailVerified is true. Defaults to false.
	//
	// Unverified emails (EmailVerified == false) NEVER auto-link regardless of
	// this flag and return ErrUnverifiedEmailCollision on email collision.
	AutoLinkByVerifiedEmail bool
	// CreateUser creates a new local user when no existing link or auto-linked
	// user is found. If the returned user has a zero primary key and UsersTable
	// is set, SQLAccountLinker saves it inside the same transaction.
	CreateUser func(ctx context.Context, profile *OAuth2Profile) (*U, error)
	// FindUserByID optionally overrides loading a user by primary key.
	FindUserByID func(ctx context.Context, userID any) (*U, error)
	// FindUserByEmail optionally overrides looking up an existing user by email.
	FindUserByEmail func(ctx context.Context, email string) (*U, error)
	// Now overrides time.Now for created/modified timestamps on identity links.
	Now func() time.Time
}

// SQLAccountLinker is a database-backed AccountLinker storing external OAuth2/OIDC
// links in gocake_user_identities across SQLite, PostgreSQL, and MySQL/MariaDB.
type SQLAccountLinker[U any] struct {
	config     SQLAccountLinkerConfig[U]
	conn       *database.Connection
	tableName  string
	idField    string
	emailField string
	hasEmail   bool
}

// NewSQLAccountLinker constructs a SQLAccountLinker from config.
func NewSQLAccountLinker[U any](config SQLAccountLinkerConfig[U]) (*SQLAccountLinker[U], error) {
	conn := config.Connection
	if conn == nil && config.UsersTable != nil {
		var err error
		conn, err = config.UsersTable.Connection()
		if err != nil {
			return nil, fmt.Errorf("authentication: resolve UsersTable connection: %w", err)
		}
		if conn == nil {
			return nil, ErrMissingUserIdentitiesConnection
		}
	}
	if conn == nil {
		return nil, ErrMissingUserIdentitiesConnection
	}
	if config.UsersTable == nil && config.FindUserByID == nil {
		return nil, errors.New("authentication: SQLAccountLinker requires UsersTable or FindUserByID")
	}
	tableName := config.TableName
	if tableName == "" {
		tableName = UserIdentitiesTableName
	}
	idField := config.IDField
	if idField == "" && config.UsersTable != nil {
		if pk := config.UsersTable.PrimaryKey(); len(pk) > 0 && pk[0] != "" {
			idField = pk[0]
		}
	}
	if idField == "" {
		idField = "id"
	}
	emailField := config.EmailField
	if emailField == "" {
		emailField = "email"
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	hasEmail := config.FindUserByEmail != nil || (config.UsersTable != nil && orm.HasColumn(new(U), emailField))
	return &SQLAccountLinker[U]{
		config:     config,
		conn:       conn,
		tableName:  tableName,
		idField:    idField,
		emailField: emailField,
		hasEmail:   hasEmail,
	}, nil
}

// LinkOrCreateUser implements AccountLinker.
func (l *SQLAccountLinker[U]) LinkOrCreateUser(ctx context.Context, profile *OAuth2Profile) (any, error) {
	u, err := l.LinkOrCreate(ctx, profile)
	if err != nil || u == nil {
		return nil, err
	}
	return u, nil
}

// LinkOrCreate resolves an existing linked user or creates/links a user inside a
// database transaction.
func (l *SQLAccountLinker[U]) LinkOrCreate(ctx context.Context, profile *OAuth2Profile) (*U, error) {
	if profile == nil || profile.Provider == "" || profile.ProviderUserID == "" {
		return nil, ErrInvalidOAuth2Profile
	}

	email := strings.TrimSpace(profile.Email)
	rawProfile, err := marshalRawProfile(profile)
	if err != nil {
		return nil, err
	}
	now := l.config.Now().UTC().Truncate(time.Second)

	var resolved *U
	txErr := l.conn.Transactional(ctx, func(txCtx context.Context) error {
		existing, err := l.findIdentity(txCtx, profile.Provider, profile.ProviderUserID)
		if err != nil {
			return err
		}
		if existing != nil {
			user, err := l.findByID(txCtx, existing.UserID)
			if err != nil {
				return err
			}
			if user == nil {
				return fmt.Errorf("%w: user %v", ErrLinkedUserNotFound, existing.UserID)
			}
			if err := l.updateIdentity(txCtx, existing.ID, email, rawProfile, now); err != nil {
				return err
			}
			resolved = user
			return nil
		}

		if email != "" {
			existingUser, err := l.findByEmail(txCtx, email)
			if err != nil {
				return err
			}
			if existingUser != nil {
				if !profile.EmailVerified {
					return fmt.Errorf("%w: provider %q email collides with an existing account", ErrUnverifiedEmailCollision, profile.Provider)
				}
				if !l.config.AutoLinkByVerifiedEmail {
					return fmt.Errorf("%w: provider %q email matches an existing account", ErrEmailCollision, profile.Provider)
				}
				uid := fieldValue(existingUser, l.idField)
				if isZeroPrimaryKey(uid) {
					return fmt.Errorf("%w: matched user has empty primary key", ErrLinkedUserNotFound)
				}
				if err := l.insertIdentity(txCtx, uid, profile.Provider, profile.ProviderUserID, email, rawProfile, now); err != nil {
					return err
				}
				resolved = existingUser
				return nil
			}
		}

		if l.config.CreateUser == nil {
			resolved = nil
			return nil
		}
		created, err := l.config.CreateUser(txCtx, profile)
		if err != nil {
			return err
		}
		if created == nil {
			resolved = nil
			return nil
		}
		uid := fieldValue(created, l.idField)
		if isZeroPrimaryKey(uid) && l.config.UsersTable != nil {
			ok, err := l.config.UsersTable.Save(txCtx, created)
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("authentication: failed to save newly created OAuth2 user")
			}
			uid = fieldValue(created, l.idField)
		}
		if isZeroPrimaryKey(uid) {
			return errors.New("authentication: newly created OAuth2 user has empty primary key")
		}
		if err := l.insertIdentity(txCtx, uid, profile.Provider, profile.ProviderUserID, email, rawProfile, now); err != nil {
			return err
		}
		resolved = created
		return nil
	})
	if txErr != nil {
		if database.IsUniqueViolation(txErr) {
			if existing, err := l.findIdentity(ctx, profile.Provider, profile.ProviderUserID); err == nil && existing != nil {
				if user, err := l.findByID(ctx, existing.UserID); err == nil && user != nil {
					return user, nil
				}
			}
		}
		return nil, txErr
	}
	return resolved, nil
}

// LinkIdentity explicitly links an OAuth2Profile to an already authenticated local userID.
func (l *SQLAccountLinker[U]) LinkIdentity(ctx context.Context, userID any, profile *OAuth2Profile) error {
	if isZeroPrimaryKey(userID) {
		return ErrLinkedUserNotFound
	}
	if profile == nil || profile.Provider == "" || profile.ProviderUserID == "" {
		return ErrInvalidOAuth2Profile
	}
	email := strings.TrimSpace(profile.Email)
	rawProfile, err := marshalRawProfile(profile)
	if err != nil {
		return err
	}
	now := l.config.Now().UTC().Truncate(time.Second)

	return l.conn.Transactional(ctx, func(txCtx context.Context) error {
		existing, err := l.findIdentity(txCtx, profile.Provider, profile.ProviderUserID)
		if err != nil {
			return err
		}
		if existing != nil {
			if fmt.Sprint(existing.UserID) == fmt.Sprint(userID) {
				return l.updateIdentity(txCtx, existing.ID, email, rawProfile, now)
			}
			return fmt.Errorf("%w: provider %q", ErrIdentityAlreadyLinked, profile.Provider)
		}
		return l.insertIdentity(txCtx, userID, profile.Provider, profile.ProviderUserID, email, rawProfile, now)
	})
}

// UnlinkIdentity removes the linked identity for userID and provider.
func (l *SQLAccountLinker[U]) UnlinkIdentity(ctx context.Context, userID any, provider string) error {
	_, err := l.conn.DeleteQuery(l.tableName).
		Where(map[string]any{
			"user_id":  userID,
			"provider": provider,
		}).
		Execute(ctx)
	return err
}

// IdentitiesForUser returns all external identities linked to userID.
func (l *SQLAccountLinker[U]) IdentitiesForUser(ctx context.Context, userID any) ([]UserIdentity, error) {
	rows, err := l.conn.SelectQuery().
		Select("id", "user_id", "provider", "provider_user_id", "email", "raw_profile", "created", "modified").
		From(l.tableName).
		Where(map[string]any{"user_id": userID}).
		OrderByAsc("id").
		SetSelectTypeMap(database.NewTypeMap(map[string]string{
			"id":       "integer",
			"created":  "datetime",
			"modified": "datetime",
		})).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]UserIdentity, 0, len(rows))
	for _, row := range rows {
		out = append(out, rowToUserIdentity(row))
	}
	return out, nil
}

func (l *SQLAccountLinker[U]) findIdentity(ctx context.Context, provider, providerUserID string) (*UserIdentity, error) {
	rows, err := l.conn.SelectQuery().
		Select("id", "user_id", "provider", "provider_user_id", "email", "raw_profile", "created", "modified").
		From(l.tableName).
		Where(map[string]any{
			"provider":         provider,
			"provider_user_id": providerUserID,
		}).
		Limit(1).
		SetSelectTypeMap(database.NewTypeMap(map[string]string{
			"id":       "integer",
			"created":  "datetime",
			"modified": "datetime",
		})).
		All(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	id := rowToUserIdentity(rows[0])
	return &id, nil
}

func (l *SQLAccountLinker[U]) insertIdentity(ctx context.Context, userID any, provider, providerUserID, email, rawProfile string, now time.Time) error {
	var emailVal any
	if email != "" {
		emailVal = email
	}
	_, err := l.conn.InsertQuery(l.tableName).
		Types(map[string]string{
			"created":  "datetime",
			"modified": "datetime",
		}).
		Insert("user_id", "provider", "provider_user_id", "email", "raw_profile", "created", "modified").
		Values(map[string]any{
			"user_id":          userID,
			"provider":         provider,
			"provider_user_id": providerUserID,
			"email":            emailVal,
			"raw_profile":      rawProfile,
			"created":          now,
			"modified":         now,
		}).
		Execute(ctx)
	return err
}

func (l *SQLAccountLinker[U]) updateIdentity(ctx context.Context, id int64, email, rawProfile string, now time.Time) error {
	fields := map[string]any{
		"raw_profile": rawProfile,
		"modified":    now,
	}
	if email != "" {
		fields["email"] = email
	}
	_, err := l.conn.UpdateQuery(l.tableName).
		SetValues(fields, map[string]string{"modified": "datetime"}).
		Where(map[string]any{"id": id}).
		Execute(ctx)
	return err
}

func (l *SQLAccountLinker[U]) findByID(ctx context.Context, userID any) (*U, error) {
	if l.config.FindUserByID != nil {
		return l.config.FindUserByID(ctx, userID)
	}
	return l.config.UsersTable.Find().
		Where(map[string]any{l.config.UsersTable.AliasField(l.idField): userID}).
		First(ctx)
}

func (l *SQLAccountLinker[U]) findByEmail(ctx context.Context, email string) (*U, error) {
	if !l.hasEmail || email == "" {
		return nil, nil
	}
	if l.config.FindUserByEmail != nil {
		return l.config.FindUserByEmail(ctx, email)
	}
	cond := "LOWER(" + l.config.UsersTable.AliasField(l.emailField) + ")"
	return l.config.UsersTable.Find().
		Where(map[string]any{cond: strings.ToLower(email)}).
		First(ctx)
}

func marshalRawProfile(profile *OAuth2Profile) (string, error) {
	var data any = profile.Raw
	if len(profile.Raw) == 0 {
		data = profile
	}
	b, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func rowToUserIdentity(row map[string]any) UserIdentity {
	var out UserIdentity
	if id, ok := intValue(row["id"]); ok {
		out.ID = int64(id)
	} else if n, ok := row["id"].(int64); ok {
		out.ID = n
	}
	if b, ok := row["user_id"].([]byte); ok {
		out.UserID = string(b)
	} else {
		out.UserID = row["user_id"]
	}
	out.Provider = stringValue(row["provider"])
	out.ProviderUserID = stringValue(row["provider_user_id"])
	out.Email = stringValue(row["email"])
	out.RawProfile = stringValue(row["raw_profile"])
	if t, ok := row["created"].(time.Time); ok && !t.IsZero() {
		out.Created = &t
	}
	if t, ok := row["modified"].(time.Time); ok && !t.IsZero() {
		out.Modified = &t
	}
	return out
}

func stringValue(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case []byte:
		return string(s)
	default:
		return ""
	}
}

func isZeroPrimaryKey(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	return rv.IsZero()
}
