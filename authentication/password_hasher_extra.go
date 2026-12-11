package authentication

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/utility"
)

// ErrPasswordHasherNotFound is returned by BuildPasswordHasher when no hasher
// is registered under the given name.
var ErrPasswordHasherNotFound = errors.New("password hasher class was not found")

// ErrInvalidPasswordHasher is returned by BuildPasswordHasher when a
// constructor returns a nil PasswordHasher.
var ErrInvalidPasswordHasher = errors.New("password hasher must implement PasswordHasher")

// LegacyPasswordHasherConfig configures a LegacyPasswordHasher.
// The zero value uses utility.HashType() (default "sha1") and salts with the
// application's salt (utility.Salt()), matching CakePHP's defaults.
type LegacyPasswordHasherConfig struct {
	// HashType is the digest algorithm name (e.g. "md5", "sha1", "sha256").
	// Empty uses utility.HashType().
	HashType string
	// DisableSalt turns off salting with utility.Salt() (CakePHP's salt => false).
	DisableSalt bool
}

// LegacyPasswordHasher hashes passwords with weak legacy digests (md5, sha1,
// sha256) via utility.Hash, CakePHP's LegacyPasswordHasher. Intended only for
// migrating legacy password databases together with FallbackPasswordHasher.
type LegacyPasswordHasher struct {
	hashType    string
	disableSalt bool
}

// NewLegacyPasswordHasher returns a LegacyPasswordHasher with config.
func NewLegacyPasswordHasher(config LegacyPasswordHasherConfig) *LegacyPasswordHasher {
	return &LegacyPasswordHasher{
		hashType:    config.HashType,
		disableSalt: config.DisableSalt,
	}
}

// SetHashType changes the digest algorithm used by Hash and Check.
func (h *LegacyPasswordHasher) SetHashType(hashType string) *LegacyPasswordHasher {
	h.hashType = hashType
	return h
}

// SetSalt enables or disables salting with utility.Salt().
func (h *LegacyPasswordHasher) SetSalt(salt bool) *LegacyPasswordHasher {
	h.disableSalt = !salt
	return h
}

// Hash computes the legacy digest of password.
func (h *LegacyPasswordHasher) Hash(password string) (string, error) {
	if !h.disableSalt {
		return utility.HashWithAppSalt(password, h.hashType)
	}
	return utility.Hash(password, h.hashType, "")
}

// Check reports whether password hashes to hash, compared in constant time.
func (h *LegacyPasswordHasher) Check(password, hash string) bool {
	computed, err := h.Hash(password)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(computed), []byte(hash)) == 1
}

// NeedsRehash reports whether hash needs to be rehashed according to
// DefaultPasswordHasher (CakePHP's AbstractPasswordHasher::needsRehash uses
// password_needs_rehash with PASSWORD_DEFAULT).
func (h *LegacyPasswordHasher) NeedsRehash(hash string) bool {
	return (DefaultPasswordHasher{}).NeedsRehash(hash)
}

// FallbackPasswordHasher tries multiple hashers in order when checking a
// password, while hashing and checking NeedsRehash with the first hasher,
// CakePHP's FallbackPasswordHasher.
type FallbackPasswordHasher struct {
	hashers []PasswordHasher
}

// NewFallbackPasswordHasher returns a FallbackPasswordHasher over hashers.
// Passing no hashers or a nil hasher panics, as at least one hasher is required.
func NewFallbackPasswordHasher(hashers ...PasswordHasher) *FallbackPasswordHasher {
	if len(hashers) == 0 {
		panic("authentication: FallbackPasswordHasher needs at least one hasher")
	}
	copied := make([]PasswordHasher, len(hashers))
	for i, h := range hashers {
		if h == nil {
			panic("authentication: FallbackPasswordHasher hasher cannot be nil")
		}
		copied[i] = h
	}
	return &FallbackPasswordHasher{hashers: copied}
}

// Hash hashes password with the first configured hasher.
func (f *FallbackPasswordHasher) Hash(password string) (string, error) {
	return f.hashers[0].Hash(password)
}

// Check tries each configured hasher in order until one matches.
func (f *FallbackPasswordHasher) Check(password, hash string) bool {
	for _, h := range f.hashers {
		if h.Check(password, hash) {
			return true
		}
	}
	return false
}

// NeedsRehash reports whether hash needs to be rehashed by the first hasher.
func (f *FallbackPasswordHasher) NeedsRehash(hash string) bool {
	return f.hashers[0].NeedsRehash(hash)
}

// PasswordHasherConstructor builds a PasswordHasher from a config map.
type PasswordHasherConstructor func(config map[string]any) (PasswordHasher, error)

var (
	hasherRegistryMu sync.RWMutex
	hasherRegistry   = map[string]PasswordHasherConstructor{}
)

func init() {
	hasherRegistry["Default"] = buildDefaultPasswordHasher
	hasherRegistry["Legacy"] = buildLegacyPasswordHasher
	hasherRegistry["Fallback"] = buildFallbackPasswordHasher
}

// RegisterPasswordHasher registers a named PasswordHasher constructor for
// BuildPasswordHasher (e.g. "TestPlugin.Legacy").
func RegisterPasswordHasher(name string, ctor PasswordHasherConstructor) {
	if name == "" || ctor == nil {
		panic("authentication: RegisterPasswordHasher requires a name and constructor")
	}
	hasherRegistryMu.Lock()
	defer hasherRegistryMu.Unlock()
	hasherRegistry[name] = ctor
}

// UnregisterPasswordHasher removes a previously registered password hasher name.
func UnregisterPasswordHasher(name string) {
	hasherRegistryMu.Lock()
	defer hasherRegistryMu.Unlock()
	delete(hasherRegistry, name)
}

// BuildPasswordHasher constructs a PasswordHasher by name and optional config,
// CakePHP's PasswordHasherFactory::build. Built-in names are "Default",
// "Legacy", and "Fallback", with or without the "Authentication." prefix.
func BuildPasswordHasher(name string, config map[string]any) (PasswordHasher, error) {
	if name == "" && config != nil {
		if cn, ok := config["className"].(string); ok {
			name = cn
		}
	}
	lookup := strings.TrimPrefix(name, "Authentication.")
	hasherRegistryMu.RLock()
	ctor, ok := hasherRegistry[name]
	if !ok {
		ctor, ok = hasherRegistry[lookup]
	}
	hasherRegistryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: `%s`", ErrPasswordHasherNotFound, name)
	}
	h, err := ctor(config)
	if err != nil {
		return nil, err
	}
	if h == nil {
		return nil, ErrInvalidPasswordHasher
	}
	return h, nil
}

func buildDefaultPasswordHasher(config map[string]any) (PasswordHasher, error) {
	if config == nil {
		return DefaultPasswordHasher{}, nil
	}
	if cost, ok := config["cost"].(int); ok && cost != 0 {
		return NewDefaultPasswordHasher(cost)
	}
	if opts, ok := config["hashOptions"].(map[string]any); ok {
		if cost, ok := opts["cost"].(int); ok && cost != 0 {
			return NewDefaultPasswordHasher(cost)
		}
	}
	return DefaultPasswordHasher{}, nil
}

func buildLegacyPasswordHasher(config map[string]any) (PasswordHasher, error) {
	var cfg LegacyPasswordHasherConfig
	if config != nil {
		if ht, ok := config["hashType"].(string); ok {
			cfg.HashType = ht
		}
		if salt, ok := config["salt"].(bool); ok && !salt {
			cfg.DisableSalt = true
		}
	}
	return NewLegacyPasswordHasher(cfg), nil
}

func buildFallbackPasswordHasher(config map[string]any) (PasswordHasher, error) {
	if config == nil {
		return nil, errors.New("authentication: FallbackPasswordHasher requires `hashers` config")
	}
	raw, ok := config["hashers"]
	if !ok {
		return nil, errors.New("authentication: FallbackPasswordHasher requires `hashers` config")
	}
	var hashers []PasswordHasher
	switch list := raw.(type) {
	case []PasswordHasher:
		hashers = list
	case []string:
		for _, name := range list {
			h, err := BuildPasswordHasher(name, nil)
			if err != nil {
				return nil, err
			}
			hashers = append(hashers, h)
		}
	case []any:
		for _, item := range list {
			switch v := item.(type) {
			case PasswordHasher:
				hashers = append(hashers, v)
			case string:
				h, err := BuildPasswordHasher(v, nil)
				if err != nil {
					return nil, err
				}
				hashers = append(hashers, h)
			case map[string]any:
				h, err := BuildPasswordHasher("", v)
				if err != nil {
					return nil, err
				}
				hashers = append(hashers, h)
			default:
				return nil, ErrInvalidPasswordHasher
			}
		}
	default:
		return nil, ErrInvalidPasswordHasher
	}
	if len(hashers) == 0 {
		return nil, errors.New("authentication: FallbackPasswordHasher requires at least one hasher")
	}
	return NewFallbackPasswordHasher(hashers...), nil
}

// PasswordHasherAware provides lazy DefaultPasswordHasher initialization and
// getter/setter methods, CakePHP's PasswordHasherTrait.
type PasswordHasherAware struct {
	hasher PasswordHasher
}

// PasswordHasher returns the configured password hasher, lazily creating a
// DefaultPasswordHasher when none was set.
func (p *PasswordHasherAware) PasswordHasher() PasswordHasher {
	if p.hasher == nil {
		p.hasher = DefaultPasswordHasher{}
	}
	return p.hasher
}

// SetPasswordHasher sets the password hasher.
func (p *PasswordHasherAware) SetPasswordHasher(hasher PasswordHasher) {
	p.hasher = hasher
}
