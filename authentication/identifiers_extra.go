package authentication

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/gocake-dev/gocake/utility"
)

// Additional credential keys used by Token and JWT identifiers.
const (
	CredentialToken      = "token"
	CredentialJWTSubject = "sub"
)

// Errors returned by ResolverAware, CallbackIdentifier, and LdapIdentifier.
var (
	ErrResolverNotSet           = errors.New("resolver has not been set")
	ErrResolverNotFound         = errors.New("resolver class does not exist")
	ErrMissingResolverClassName = errors.New("option `className` is not present")
	ErrInvalidResolver          = errors.New("resolver must implement Resolver")
	ErrInvalidCallback          = errors.New("the `callback` option is not a callable")
	ErrInvalidCallbackReturn    = errors.New("invalid return type from callback identifier")
	ErrMissingBindDN            = errors.New("config `bindDN` is not set")
	ErrMissingHost              = errors.New("config `host` is not set")
	ErrInvalidLdapAdapter       = errors.New("option `ldap` must implement LdapAdapter")
)

// ResolverConstructor builds a Resolver from a config map.
type ResolverConstructor func(config map[string]any) (Resolver, error)

var (
	resolverRegistryMu sync.RWMutex
	resolverRegistry   = map[string]ResolverConstructor{}
)

// RegisterResolver registers a named Resolver constructor for BuildResolver.
func RegisterResolver(name string, ctor ResolverConstructor) {
	if name == "" || ctor == nil {
		panic("authentication: RegisterResolver requires a name and constructor")
	}
	resolverRegistryMu.Lock()
	defer resolverRegistryMu.Unlock()
	resolverRegistry[name] = ctor
}

// UnregisterResolver removes a registered Resolver constructor.
func UnregisterResolver(name string) {
	resolverRegistryMu.Lock()
	defer resolverRegistryMu.Unlock()
	delete(resolverRegistry, name)
}

// BuildResolver constructs a Resolver from a registered name and optional
// config map (CakePHP's ResolverAwareTrait::buildResolver). When name is empty,
// config["className"] must be a non-empty string.
func BuildResolver(name string, config map[string]any) (Resolver, error) {
	if name == "" {
		if config == nil {
			return nil, ErrMissingResolverClassName
		}
		cn, ok := config["className"].(string)
		if !ok || cn == "" {
			return nil, ErrMissingResolverClassName
		}
		name = cn
	}
	lookup := strings.TrimPrefix(name, "Authentication.")
	resolverRegistryMu.RLock()
	ctor, ok := resolverRegistry[name]
	if !ok {
		ctor, ok = resolverRegistry[lookup]
	}
	resolverRegistryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: `%s`", ErrResolverNotFound, name)
	}
	r, err := ctor(config)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, ErrInvalidResolver
	}
	return r, nil
}

// ResolverAware holds a Resolver and lazily builds one from ResolverConfig if
// configured, CakePHP's ResolverAwareTrait.
type ResolverAware struct {
	resolver       Resolver
	resolverName   string
	resolverConfig map[string]any
}

// SetResolver sets the resolver instance.
func (r *ResolverAware) SetResolver(resolver Resolver) {
	r.resolver = resolver
}

// SetResolverConfig configures lazy resolver construction by name or config map.
func (r *ResolverAware) SetResolverConfig(name string, config map[string]any) {
	r.resolverName = name
	r.resolverConfig = config
}

// Resolver returns the resolver, building it from config if needed, or
// ErrResolverNotSet when neither a resolver nor a config was provided.
func (r *ResolverAware) Resolver() (Resolver, error) {
	if r.resolver != nil {
		return r.resolver, nil
	}
	if r.resolverName == "" && r.resolverConfig == nil {
		return nil, ErrResolverNotSet
	}
	built, err := BuildResolver(r.resolverName, r.resolverConfig)
	if err != nil {
		return nil, err
	}
	r.resolver = built
	return r.resolver, nil
}

// TokenIdentifierConfig configures a TokenIdentifier.
type TokenIdentifierConfig struct {
	// TokenField is the database column storing the token; "token" when empty.
	TokenField string
	// DataField is the credentials map key carrying the token; "token" when empty.
	DataField string
	// Resolver looks up the identity; may also be set via SetResolver.
	Resolver Resolver
	// HashAlgorithm optionally hashes the incoming token before lookup
	// (via utility.Hash with no salt), e.g. "sha256".
	HashAlgorithm string
}

// TokenIdentifier identifies a user by a token credential, CakePHP's
// TokenIdentifier.
type TokenIdentifier struct {
	config TokenIdentifierConfig
}

// NewTokenIdentifier returns a TokenIdentifier with config.
func NewTokenIdentifier(config TokenIdentifierConfig) *TokenIdentifier {
	if config.TokenField == "" {
		config.TokenField = "token"
	}
	if config.DataField == "" {
		config.DataField = CredentialToken
	}
	return &TokenIdentifier{config: config}
}

// Resolver returns the identifier's resolver.
func (t *TokenIdentifier) Resolver() Resolver { return t.config.Resolver }

// SetResolver sets the identifier's resolver.
func (t *TokenIdentifier) SetResolver(resolver Resolver) { t.config.Resolver = resolver }

// Errors returns nothing: TokenIdentifier reports no error messages.
func (t *TokenIdentifier) Errors() []string { return nil }

// Identify looks up the user whose TokenField matches credentials[DataField],
// hashing the credential first when HashAlgorithm is set.
func (t *TokenIdentifier) Identify(ctx context.Context, credentials map[string]string) (any, error) {
	token, ok := credentials[t.config.DataField]
	if !ok {
		return nil, nil
	}
	if t.config.HashAlgorithm != "" {
		hashed, err := utility.Hash(token, t.config.HashAlgorithm, "")
		if err != nil {
			return nil, err
		}
		token = hashed
	}
	if t.config.Resolver == nil {
		return nil, ErrResolverNotSet
	}
	return t.config.Resolver.Find(ctx, map[string]any{
		t.config.TokenField: token,
	}, ResolverAnd)
}

// JwtSubjectIdentifierConfig configures a JwtSubjectIdentifier.
type JwtSubjectIdentifierConfig struct {
	// TokenField is the column storing the subject id; "id" when empty.
	TokenField string
	// DataField is the credentials key carrying the subject; "sub" when empty.
	DataField string
	// Resolver looks up the identity.
	Resolver Resolver
}

// JwtSubjectIdentifier is a TokenIdentifier with defaults matching JWT "sub"
// claims looked up against the user's "id" column, CakePHP's
// JwtSubjectIdentifier.
type JwtSubjectIdentifier struct {
	*TokenIdentifier
}

// NewJwtSubjectIdentifier returns a JwtSubjectIdentifier with config.
func NewJwtSubjectIdentifier(config JwtSubjectIdentifierConfig) *JwtSubjectIdentifier {
	if config.TokenField == "" {
		config.TokenField = "id"
	}
	if config.DataField == "" {
		config.DataField = CredentialJWTSubject
	}
	return &JwtSubjectIdentifier{
		TokenIdentifier: NewTokenIdentifier(TokenIdentifierConfig{
			TokenField: config.TokenField,
			DataField:  config.DataField,
			Resolver:   config.Resolver,
		}),
	}
}

// CallbackFunc is the function a CallbackIdentifier invokes to identify
// credentials. It may return an identity (struct, pointer to struct, map, or
// Identity), a *Result (whose Data and Errors are extracted), or nil.
type CallbackFunc func(ctx context.Context, credentials map[string]string) (any, error)

// CallbackIdentifier identifies credentials using a user-supplied function,
// CakePHP's CallbackIdentifier. It stores errors from the last *Result
// returned, so create one per request in a ServiceProvider.
type CallbackIdentifier struct {
	callback CallbackFunc
	errors   []string
	claimed  atomic.Bool
}

func (c *CallbackIdentifier) claim() bool {
	return c == nil || c.claimed.CompareAndSwap(false, true)
}

// NewCallbackIdentifier returns a CallbackIdentifier wrapping callback.
// Passing a nil callback panics.
func NewCallbackIdentifier(callback CallbackFunc) *CallbackIdentifier {
	if callback == nil {
		panic("authentication: CallbackIdentifier requires a non-nil callback")
	}
	return &CallbackIdentifier{callback: callback}
}

// NewCallbackIdentifierChecked returns a CallbackIdentifier or ErrInvalidCallback
// when callback is nil.
func NewCallbackIdentifierChecked(callback CallbackFunc) (*CallbackIdentifier, error) {
	if callback == nil {
		return nil, ErrInvalidCallback
	}
	return &CallbackIdentifier{callback: callback}, nil
}

// Errors returns the error messages from the last Identify call.
func (c *CallbackIdentifier) Errors() []string {
	return append([]string(nil), c.errors...)
}

// Identify invokes the callback and returns the identified user data.
// A *Result return sets Errors from the result and returns result.Data().
// Returning a non-identity scalar (such as a string or int) returns
// ErrInvalidCallbackReturn.
func (c *CallbackIdentifier) Identify(ctx context.Context, credentials map[string]string) (any, error) {
	c.errors = nil
	res, err := c.callback(ctx, credentials)
	if err != nil {
		return nil, err
	}
	if r, ok := res.(*Result); ok {
		if r == nil {
			return nil, nil
		}
		c.errors = r.Errors()
		return r.Data(), nil
	}
	if res == nil {
		return nil, nil
	}
	if !isValidIdentityData(res) {
		return nil, fmt.Errorf("%w: got %T", ErrInvalidCallbackReturn, res)
	}
	return res, nil
}

// isValidIdentityData reports whether v is an acceptable identity payload
// (Identity, map, struct, or pointer to struct/map), rejecting bare scalars.
func isValidIdentityData(v any) bool {
	if _, ok := v.(Identity); ok {
		return true
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return true
		}
		rv = rv.Elem()
	}
	return rv.Kind() == reflect.Map || rv.Kind() == reflect.Struct
}

// LdapAdapter abstracts an LDAP client connection, CakePHP's
// Authentication\Identifier\Ldap\AdapterInterface.
type LdapAdapter interface {
	Connect(host string, port int, options map[string]any) error
	Bind(bindDN, password string) (bool, error)
	Unbind() error
	DiagnosticMessage() string
}

// LdapIdentifierConfig configures an LdapIdentifier.
type LdapIdentifierConfig struct {
	// Host is the LDAP server hostname (required).
	Host string
	// Port is the LDAP server port; 389 when zero.
	Port int
	// BindDN maps a username to an LDAP bind DN (required).
	BindDN func(username string) string
	// UsernameField is the credentials key for the username; "username" when empty.
	UsernameField string
	// PasswordField is the credentials key for the password; "password" when empty.
	PasswordField string
	// Options are passed to LdapAdapter.Connect; {"tls": false} merged by default.
	Options map[string]any
	// Adapter is the LDAP client implementation (required).
	Adapter LdapAdapter
}

// LdapIdentifier authenticates credentials against an LDAP server via an
// LdapAdapter, CakePHP's LdapIdentifier.
type LdapIdentifier struct {
	config  LdapIdentifierConfig
	errors  []string
	claimed atomic.Bool
}

func (l *LdapIdentifier) claim() bool {
	return l == nil || l.claimed.CompareAndSwap(false, true)
}

// NewLdapIdentifier validates config and returns an LdapIdentifier.
func NewLdapIdentifier(config LdapIdentifierConfig) (*LdapIdentifier, error) {
	if config.BindDN == nil {
		return nil, ErrMissingBindDN
	}
	if config.Host == "" {
		return nil, ErrMissingHost
	}
	if config.Adapter == nil {
		return nil, ErrInvalidLdapAdapter
	}
	if config.Port == 0 {
		config.Port = 389
	}
	if config.UsernameField == "" {
		config.UsernameField = CredentialUsername
	}
	if config.PasswordField == "" {
		config.PasswordField = CredentialPassword
	}
	opts := map[string]any{"tls": false}
	maps.Copy(opts, config.Options)
	config.Options = opts
	return &LdapIdentifier{config: config}, nil
}

// Adapter returns the configured LDAP adapter.
func (l *LdapIdentifier) Adapter() LdapAdapter { return l.config.Adapter }

// Errors returns LDAP diagnostic and error messages from the last Identify call.
func (l *LdapIdentifier) Errors() []string { return append([]string(nil), l.errors...) }

// Identify connects to the LDAP server and binds with BindDN(username) and
// password. Bind errors are captured in Errors() (preceded by any adapter
// DiagnosticMessage) and return nil, nil, matching CakePHP's LdapIdentifier.
func (l *LdapIdentifier) Identify(_ context.Context, credentials map[string]string) (any, error) {
	l.errors = nil
	if err := l.config.Adapter.Connect(l.config.Host, l.config.Port, maps.Clone(l.config.Options)); err != nil {
		return nil, err
	}
	username, hasUser := credentials[l.config.UsernameField]
	password, hasPass := credentials[l.config.PasswordField]
	if !hasUser || !hasPass {
		return nil, nil
	}
	return l.bindUser(username, password), nil
}

func (l *LdapIdentifier) bindUser(username, password string) any {
	ok, err := l.config.Adapter.Bind(l.config.BindDN(username), password)
	if err != nil {
		if diag := l.config.Adapter.DiagnosticMessage(); diag != "" {
			l.errors = append(l.errors, diag)
		}
		l.errors = append(l.errors, err.Error())
		_ = l.config.Adapter.Unbind()
		return nil
	}
	_ = l.config.Adapter.Unbind()
	if !ok {
		return nil
	}
	return map[string]any{
		l.config.UsernameField: username,
	}
}
