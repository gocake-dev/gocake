// Package authz is the sample for the authorization documentation page:
// policies, MapResolver, AuthorizationService, IdentityDecorator, and middleware.
package authz

import (
	"context"
	"reflect"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/cakehttp"
)

// Document is a resource owned by one user.
type Document struct {
	ID      int
	OwnerID int
	Title   string
}

// DocumentPolicy checks whether a user may edit a Document.
type DocumentPolicy struct{}

// Can allows a user to edit only their own documents.
func (DocumentPolicy) Can(_ context.Context, user authentication.Identity, action string, resource any, _ ...any) (authorization.Result, error) {
	doc, ok := resource.(*Document)
	if !ok {
		return authorization.NewResult(false, "unexpected resource"), nil
	}
	if action == "edit" && user != nil && user.Identifier() == doc.OwnerID {
		return authorization.NewResult(true), nil
	}
	return authorization.NewResult(false, "only the owner may edit"), nil
}

// NewAuthzMiddleware wires an AuthorizationMiddleware backed by a MapResolver.
func NewAuthzMiddleware() (*authorization.AuthorizationMiddleware, error) {
	resolver := authorization.NewMapResolver()
	if err := resolver.Map(reflect.TypeFor[*Document](), DocumentPolicy{}); err != nil {
		return nil, err
	}
	return authorization.NewAuthorizationMiddleware(authorization.ServiceProviderFunc(func(_ *cakehttp.ServerRequest) (*authorization.AuthorizationService, error) {
		return authorization.NewAuthorizationService(resolver), nil
	})), nil
}

// NewDefaultUnauthorizedMiddleware wires AuthorizationMiddleware with
// DefaultUnauthorizedHandler (401/403 JSON on /api/ or JSON requests,
// 302 login redirect for unauthenticated web requests, 403 for forbidden web).
func NewDefaultUnauthorizedMiddleware(resolver authorization.Resolver) *authorization.AuthorizationMiddleware {
	return authorization.NewAuthorizationMiddleware(
		authorization.ServiceProviderFunc(func(_ *cakehttp.ServerRequest) (*authorization.AuthorizationService, error) {
			return authorization.NewAuthorizationService(resolver), nil
		}),
		authorization.MiddlewareConfig{
			UnauthorizedHandler: authorization.DefaultUnauthorizedHandler("/login"),
		},
	)
}
