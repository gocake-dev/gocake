package authentication

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"

	"golang.org/x/crypto/bcrypt"

	"github.com/gocake-dev/gocake/orm"
)

// The credential keys an authenticator passes to an identifier,
// AbstractIdentifier's constants.
const (
	CredentialUsername = "username"
	CredentialPassword = "password"
)

// Identifier finds the identity that credentials belong to, CakePHP's
// IdentifierInterface. Identify returns nil, nil when there is none; an
// error is a failure to look (a database error), not a wrong password.
type Identifier interface {
	Identify(ctx context.Context, credentials map[string]string) (any, error)
	// Errors returns messages about the last identification.
	Errors() []string
}

// The ways a Resolver joins its conditions, ResolverInterface's types.
const (
	ResolverAnd = "AND"
	ResolverOr  = "OR"
)

// Resolver finds identity data by conditions on its fields, CakePHP's
// ResolverInterface. It returns nil, nil when nothing matches.
type Resolver interface {
	Find(ctx context.Context, conditions map[string]any, joinType string) (any, error)
}

// OrmResolverFinder describes one finder call applied by OrmResolver.
type OrmResolverFinder struct {
	Name string
	Args []any
}

// OrmResolver finds identities in an ORM table, CakePHP's OrmResolver.
// It returns a *E, or nil. It is safe for concurrent use.
type OrmResolver[E any] struct {
	table   *orm.Table[E]
	finders []OrmResolverFinder
}

// NewOrmResolver returns a resolver on table. CakePHP's `userModel`
// names the table through the locator; gocake passes the table itself.
func NewOrmResolver[E any](table *orm.Table[E]) *OrmResolver[E] {
	if table == nil {
		panic("authentication: an OrmResolver needs a table")
	}
	return &OrmResolver[E]{table: table}
}

// WithFinder returns a copy of the resolver that applies the named table
// finder (and optional arguments) when resolving identities, CakePHP's
// OrmResolver `finder` option. Multiple calls chain finders in order.
func (r *OrmResolver[E]) WithFinder(name string, args ...any) *OrmResolver[E] {
	copied := make([]OrmResolverFinder, len(r.finders)+1)
	copy(copied, r.finders)
	copied[len(r.finders)] = OrmResolverFinder{Name: name, Args: args}
	return &OrmResolver[E]{table: r.table, finders: copied}
}

// Find returns the first entity whose fields match conditions, joined by
// joinType (ResolverAnd or ResolverOr). Field names are qualified with
// the table's alias; a slice value matches any of its values (IN).
func (r *OrmResolver[E]) Find(ctx context.Context, conditions map[string]any, joinType string) (any, error) {
	where := make(map[string]any, len(conditions))
	for field, value := range conditions {
		field = r.table.AliasField(field)
		if v := reflect.ValueOf(value); value != nil && v.Kind() == reflect.Slice {
			field += " IN"
		}
		where[field] = value
	}
	if joinType != ResolverAnd && joinType != ResolverOr {
		return nil, fmt.Errorf("authentication: unknown resolver join type %q", joinType)
	}
	q := r.table.Find()
	for _, f := range r.finders {
		q = q.Find(f.Name, f.Args...)
	}
	e, err := q.Where(map[string]any{joinType: where}).First(ctx)
	if err != nil || e == nil {
		return nil, err
	}
	return e, nil
}

// PasswordIdentifierConfig configures a PasswordIdentifier.
type PasswordIdentifierConfig struct {
	// UsernameFields are the columns the username is looked up in, any of
	// which may match; ["username"] when empty.
	UsernameFields []string
	// PasswordField is the column holding the password hash; "password"
	// when empty.
	PasswordField string
	// Resolver finds the identity; it is required.
	Resolver Resolver
	// PasswordHasher checks passwords; DefaultPasswordHasher when nil.
	PasswordHasher PasswordHasher
}

// PasswordIdentifier identifies a user by username and password,
// CakePHP's PasswordIdentifier. It remembers whether the last checked
// hash needs rehashing, so make one per request (in the
// ServiceProvider); its resolver and hasher may be shared.
type PasswordIdentifier struct {
	config      PasswordIdentifierConfig
	needsRehash bool
	claimed     atomic.Bool
}

func (p *PasswordIdentifier) claim() bool {
	return p == nil || p.claimed.CompareAndSwap(false, true)
}

// NewPasswordIdentifier returns the identifier. A nil Resolver is a
// programming error and panics.
func NewPasswordIdentifier(config PasswordIdentifierConfig) *PasswordIdentifier {
	if config.Resolver == nil {
		panic("authentication: a PasswordIdentifier needs a Resolver")
	}
	if len(config.UsernameFields) == 0 {
		config.UsernameFields = []string{"username"}
	}
	if config.PasswordField == "" {
		config.PasswordField = "password"
	}
	if config.PasswordHasher == nil {
		config.PasswordHasher = DefaultPasswordHasher{}
	}
	return &PasswordIdentifier{config: config}
}

// PasswordHasher returns the hasher that checks passwords.
func (p *PasswordIdentifier) PasswordHasher() PasswordHasher { return p.config.PasswordHasher }

// SetPasswordHasher replaces the hasher that checks passwords.
func (p *PasswordIdentifier) SetPasswordHasher(hasher PasswordHasher) {
	if hasher == nil {
		hasher = DefaultPasswordHasher{}
	}
	p.config.PasswordHasher = hasher
}

// Resolver returns the resolver used to look up identities.
func (p *PasswordIdentifier) Resolver() Resolver { return p.config.Resolver }

// SetResolver replaces the resolver used to look up identities.
func (p *PasswordIdentifier) SetResolver(resolver Resolver) {
	if resolver == nil {
		panic("authentication: a PasswordIdentifier needs a Resolver")
	}
	p.config.Resolver = resolver
}

// NeedsPasswordRehash reports whether the hash of the last identified
// user should be replaced by a fresh one (PasswordHasherTrait).
func (p *PasswordIdentifier) NeedsPasswordRehash() bool { return p.needsRehash }

// Errors returns nothing: the Password identifier reports no messages.
func (p *PasswordIdentifier) Errors() []string { return nil }

// Identify finds the user whose username field matches
// credentials[CredentialUsername] and, when credentials has a password,
// checks it against the stored hash. Without a username it finds
// nothing. A password is checked even when no user matches, as CakePHP
// does.
func (p *PasswordIdentifier) Identify(ctx context.Context, credentials map[string]string) (any, error) {
	username, ok := credentials[CredentialUsername]
	if !ok {
		return nil, nil
	}
	conditions := make(map[string]any, len(p.config.UsernameFields))
	for _, f := range p.config.UsernameFields {
		conditions[f] = username
	}
	identity, err := p.config.Resolver.Find(ctx, conditions, ResolverOr)
	if err != nil {
		return nil, err
	}
	if password, ok := credentials[CredentialPassword]; ok {
		if !p.checkPassword(identity, password) {
			return nil, nil
		}
	}
	return identity, nil
}

// checkPassword checks password against the identity's hash. When there
// is no identity, or its hash is not a string, the password is checked
// against a dummy hash made by the same hasher and refused, so that a
// failed login costs the same whether or not the account exists. (PHP
// checks against "", which bcrypt refuses without hashing: timing then
// tells which accounts exist.) The dummy has the hasher's cost, so this
// holds for accounts whose hash has that cost: while stored hashes of an
// older cost remain (until each user's next login rehashes it, see
// NeedsPasswordRehash), a login to such an account takes a different time
// than one to a missing account. After changing the cost, rehash or
// expire the old hashes if account names must not leak.
func (p *PasswordIdentifier) checkPassword(identity any, password string) bool {
	hasher := p.config.PasswordHasher
	hash, ok := "", false
	if identity != nil {
		switch v := fieldValue(identity, p.config.PasswordField).(type) {
		case string:
			hash, ok = v, true
		case []byte:
			hash, ok = string(v), true
		}
	}
	if !ok || hash == "" {
		hasher.Check(password, dummyHash(hasher))
		return false
	}
	if !hasher.Check(password, hash) {
		return false
	}
	p.needsRehash = hasher.NeedsRehash(hash)
	return true
}

// dummyHashes caches a hash per comparable hasher value, so the dummy
// costs one hashing per hasher configuration and process.
var (
	dummyHashes      sync.Map
	defaultDummyHash string
)

func init() {
	if h, err := (DefaultPasswordHasher{}).Hash("gocake: no such account"); err == nil {
		defaultDummyHash = h
	}
}

// dummyHash returns a hash made by hasher of a password nobody types. It
// is "" when the hasher fails, which still refuses the password.
func dummyHash(hasher PasswordHasher) string {
	switch h := hasher.(type) {
	case DefaultPasswordHasher:
		if h.Cost() == bcrypt.DefaultCost && defaultDummyHash != "" {
			return defaultDummyHash
		}
	case *DefaultPasswordHasher:
		if h != nil && h.Cost() == bcrypt.DefaultCost && defaultDummyHash != "" {
			return defaultDummyHash
		}
	}
	cacheable := reflect.ValueOf(hasher).Comparable()
	if cacheable {
		if v, ok := dummyHashes.Load(hasher); ok {
			if h, ok := v.(string); ok {
				return h
			}
		}
	}
	h, err := hasher.Hash("gocake: no such account")
	if err != nil {
		return ""
	}
	if cacheable {
		dummyHashes.Store(hasher, h)
	}
	return h
}
