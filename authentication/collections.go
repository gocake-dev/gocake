package authentication

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strings"
	"sync"
	"sync/atomic"
)

// Errors returned by IdentifierCollection.Load and AuthenticatorCollection.Load.
var (
	ErrIdentifierNotFound    = errors.New("identifier class was not found")
	ErrAuthenticatorNotFound = errors.New("authenticator class was not found")
)

// IdentifierConstructor builds an Identifier from a config map.
type IdentifierConstructor func(config map[string]any) (Identifier, error)

// AuthenticatorConstructor builds an Authenticator from an Identifier and config map.
type AuthenticatorConstructor func(identifier Identifier, config map[string]any) (Authenticator, error)

var (
	identifierRegistryMu sync.RWMutex
	identifierRegistry   = map[string]IdentifierConstructor{}

	authenticatorRegistryMu sync.RWMutex
	authenticatorRegistry   = map[string]AuthenticatorConstructor{}
)

// RegisterIdentifier registers a named Identifier constructor for
// IdentifierCollection.Load.
func RegisterIdentifier(name string, ctor IdentifierConstructor) {
	if name == "" || ctor == nil {
		panic("authentication: RegisterIdentifier requires a name and constructor")
	}
	identifierRegistryMu.Lock()
	defer identifierRegistryMu.Unlock()
	identifierRegistry[name] = ctor
}

// UnregisterIdentifier removes a registered Identifier constructor.
func UnregisterIdentifier(name string) {
	identifierRegistryMu.Lock()
	defer identifierRegistryMu.Unlock()
	delete(identifierRegistry, name)
}

// RegisterAuthenticator registers a named Authenticator constructor for
// AuthenticatorCollection.Load.
func RegisterAuthenticator(name string, ctor AuthenticatorConstructor) {
	if name == "" || ctor == nil {
		panic("authentication: RegisterAuthenticator requires a name and constructor")
	}
	authenticatorRegistryMu.Lock()
	defer authenticatorRegistryMu.Unlock()
	authenticatorRegistry[name] = ctor
}

// UnregisterAuthenticator removes a registered Authenticator constructor.
func UnregisterAuthenticator(name string) {
	authenticatorRegistryMu.Lock()
	defer authenticatorRegistryMu.Unlock()
	delete(authenticatorRegistry, name)
}

// NamedIdentifier pairs an alias with an Identifier for NewIdentifierCollection.
type NamedIdentifier struct {
	Name       string
	Identifier Identifier
}

// IdentifierCollection holds named identifiers tried in insertion order,
// CakePHP's IdentifierCollection. It implements Identifier itself, recording
// which identifier succeeded (IdentificationProvider) and collecting errors.
type IdentifierCollection struct {
	order      []string
	items      map[string]Identifier
	errors     map[string][]string
	successful Identifier
	claimed    atomic.Bool
}

func (c *IdentifierCollection) claim() bool {
	if c == nil {
		return true
	}
	if !c.claimed.CompareAndSwap(false, true) {
		return false
	}
	for _, name := range c.order {
		if p, ok := c.items[name].(perRequest); ok {
			if !p.claim() {
				return false
			}
		}
	}
	return true
}

// NewIdentifierCollection returns an IdentifierCollection populated with items.
func NewIdentifierCollection(items ...NamedIdentifier) *IdentifierCollection {
	c := &IdentifierCollection{
		items: map[string]Identifier{},
	}
	for _, item := range items {
		c.Set(item.Name, item.Identifier)
	}
	return c
}

// Set stores identifier under name, preserving insertion order.
func (c *IdentifierCollection) Set(name string, identifier Identifier) *IdentifierCollection {
	if c.items == nil {
		c.items = map[string]Identifier{}
	}
	if _, exists := c.items[name]; !exists {
		c.order = append(c.order, name)
	}
	c.items[name] = identifier
	return c
}

// Get returns the identifier stored under name, or nil.
func (c *IdentifierCollection) Get(name string) Identifier {
	return c.items[name]
}

// Has reports whether an identifier is stored under name.
func (c *IdentifierCollection) Has(name string) bool {
	_, ok := c.items[name]
	return ok
}

// IsEmpty reports whether the collection has no identifiers.
func (c *IdentifierCollection) IsEmpty() bool {
	return len(c.order) == 0
}

// All returns an iterator over (name, identifier) pairs in insertion order.
func (c *IdentifierCollection) All() iter.Seq2[string, Identifier] {
	return func(yield func(string, Identifier) bool) {
		for _, name := range c.order {
			if !yield(name, c.items[name]) {
				return
			}
		}
	}
}

// Load builds and stores a registered identifier by name (e.g.
// "Authentication.Token" or "Token"). Unknown names return
// ErrIdentifierNotFound.
func (c *IdentifierCollection) Load(name string, config map[string]any) (Identifier, error) {
	alias := strings.TrimPrefix(name, "Authentication.")
	if dot := strings.LastIndex(alias, "."); dot >= 0 {
		alias = alias[dot+1:]
	}
	identifierRegistryMu.RLock()
	ctor, ok := identifierRegistry[name]
	if !ok {
		ctor, ok = identifierRegistry[alias]
	}
	identifierRegistryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: `%s`", ErrIdentifierNotFound, name)
	}
	id, err := ctor(config)
	if err != nil {
		return nil, err
	}
	c.Set(alias, id)
	return id, nil
}

// Identify tries each identifier in order and returns the first non-empty
// identity found, remembering the successful identifier.
func (c *IdentifierCollection) Identify(ctx context.Context, credentials map[string]string) (any, error) {
	c.errors = nil
	c.successful = nil
	for _, name := range c.order {
		id := c.items[name]
		res, err := id.Identify(ctx, credentials)
		if err != nil {
			return nil, err
		}
		if !isEmpty(res) {
			c.successful = id
			return res, nil
		}
		if errs := id.Errors(); len(errs) > 0 {
			if c.errors == nil {
				c.errors = map[string][]string{}
			}
			c.errors[name] = errs
		}
	}
	return nil, nil
}

// IdentificationProvider returns the identifier that succeeded in the last
// Identify call, or nil.
func (c *IdentifierCollection) IdentificationProvider() Identifier {
	return c.successful
}

// Errors returns all errors collected across identifiers in the last Identify
// call in insertion order.
func (c *IdentifierCollection) Errors() []string {
	var out []string
	for _, name := range c.order {
		out = append(out, c.errors[name]...)
	}
	return out
}

// ErrorsByName returns errors keyed by identifier alias from the last Identify call.
func (c *IdentifierCollection) ErrorsByName() map[string][]string {
	if len(c.errors) == 0 {
		return map[string][]string{}
	}
	out := make(map[string][]string, len(c.errors))
	for k, v := range c.errors {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// NamedAuthenticator pairs an alias with an Authenticator.
type NamedAuthenticator struct {
	Name          string
	Authenticator Authenticator
}

// AuthenticatorCollection holds named authenticators in insertion order,
// CakePHP's AuthenticatorCollection.
type AuthenticatorCollection struct {
	identifiers *IdentifierCollection
	order       []string
	items       map[string]Authenticator
}

// NewAuthenticatorCollection returns an AuthenticatorCollection sharing
// identifiers as the default identifier collection for Load.
func NewAuthenticatorCollection(identifiers *IdentifierCollection, items ...NamedAuthenticator) *AuthenticatorCollection {
	c := &AuthenticatorCollection{
		identifiers: identifiers,
		items:       map[string]Authenticator{},
	}
	for _, item := range items {
		c.Set(item.Name, item.Authenticator)
	}
	return c
}

// Set stores authenticator under name, preserving insertion order.
func (c *AuthenticatorCollection) Set(name string, authenticator Authenticator) *AuthenticatorCollection {
	if c.items == nil {
		c.items = map[string]Authenticator{}
	}
	if _, exists := c.items[name]; !exists {
		c.order = append(c.order, name)
	}
	c.items[name] = authenticator
	return c
}

// Get returns the authenticator stored under name, or nil.
func (c *AuthenticatorCollection) Get(name string) Authenticator {
	return c.items[name]
}

// Has reports whether an authenticator is stored under name.
func (c *AuthenticatorCollection) Has(name string) bool {
	_, ok := c.items[name]
	return ok
}

// IsEmpty reports whether the collection has no authenticators.
func (c *AuthenticatorCollection) IsEmpty() bool {
	return len(c.order) == 0
}

// List returns the authenticators in insertion order.
func (c *AuthenticatorCollection) List() []Authenticator {
	out := make([]Authenticator, 0, len(c.order))
	for _, name := range c.order {
		out = append(out, c.items[name])
	}
	return out
}

// All returns an iterator over (name, authenticator) pairs in insertion order.
func (c *AuthenticatorCollection) All() iter.Seq2[string, Authenticator] {
	return func(yield func(string, Authenticator) bool) {
		for _, name := range c.order {
			if !yield(name, c.items[name]) {
				return
			}
		}
	}
}

// Load builds and stores a registered authenticator by name (e.g.
// "Authentication.Form" or "Form"). Unknown names return
// ErrAuthenticatorNotFound.
func (c *AuthenticatorCollection) Load(name string, config map[string]any) (Authenticator, error) {
	alias := strings.TrimPrefix(name, "Authentication.")
	if dot := strings.LastIndex(alias, "."); dot >= 0 {
		alias = alias[dot+1:]
	}
	authenticatorRegistryMu.RLock()
	ctor, ok := authenticatorRegistry[name]
	if !ok {
		ctor, ok = authenticatorRegistry[alias]
	}
	authenticatorRegistryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: `%s`", ErrAuthenticatorNotFound, name)
	}
	var id Identifier = c.identifiers
	if config != nil {
		if explicit, ok := config["identifier"].(Identifier); ok && explicit != nil {
			id = explicit
		}
	}
	auth, err := ctor(id, config)
	if err != nil {
		return nil, err
	}
	c.Set(alias, auth)
	return auth, nil
}
