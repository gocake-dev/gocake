package authorization

import (
	"context"
	"encoding/json"

	"github.com/gocake-dev/gocake/authentication"
)

// Identity exposes authentication data and checks permissions using the request's service.
type Identity interface {
	authentication.Identity
	Can(ctx context.Context, action string, resource any, args ...any) (bool, error)
	CanResult(ctx context.Context, action string, resource any, args ...any) (Result, error)
	ApplyScope(ctx context.Context, action string, resource any, args ...any) (any, error)
}

// IdentityDecorator wraps an authentication.Identity so callers can invoke
// authorization checks directly on the identity (CakePHP's Identity / IdentityDecorator).
type IdentityDecorator struct {
	identity authentication.Identity
	service  *AuthorizationService
}

// NewIdentityDecorator constructs an IdentityDecorator binding identity to service.
func NewIdentityDecorator(service *AuthorizationService, identity authentication.Identity) *IdentityDecorator {
	return &IdentityDecorator{identity: identity, service: service}
}

// Get returns a field from the wrapped identity.
func (d *IdentityDecorator) Get(field string) any {
	if d == nil || nilReference(d.identity) {
		return nil
	}
	return d.identity.Get(field)
}

// Identifier returns the unique identifier from the wrapped identity.
func (d *IdentityDecorator) Identifier() any {
	if d == nil || nilReference(d.identity) {
		return nil
	}
	return d.identity.Identifier()
}

// OriginalData returns the underlying identity data, unwrapping any nested decorator.
func (d *IdentityDecorator) OriginalData() any {
	if d == nil || nilReference(d.identity) {
		return nil
	}
	return d.identity.OriginalData()
}

// GetOriginalData is an alias for OriginalData matching CakePHP's IdentityInterface::getOriginalData.
func (d *IdentityDecorator) GetOriginalData() any { return d.OriginalData() }

// MarshalJSON serializes the underlying original data so session storage keeps
// the identity payload rather than the decorator wrapper.
func (d *IdentityDecorator) MarshalJSON() ([]byte, error) { return json.Marshal(d.OriginalData()) }

// Can delegates to the authorization service passing this decorator as the identity.
func (d *IdentityDecorator) Can(ctx context.Context, action string, resource any, args ...any) (bool, error) {
	return d.service.Can(ctx, d, action, resource, args...)
}

// CanResult delegates to the authorization service passing this decorator as the identity.
func (d *IdentityDecorator) CanResult(ctx context.Context, action string, resource any, args ...any) (Result, error) {
	return d.service.CanResult(ctx, d, action, resource, args...)
}

// ApplyScope delegates to the authorization service passing this decorator as the identity.
func (d *IdentityDecorator) ApplyScope(ctx context.Context, action string, resource any, args ...any) (any, error) {
	return d.service.ApplyScope(ctx, d, action, resource, args...)
}
