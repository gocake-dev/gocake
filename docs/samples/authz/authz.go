// Package authz is the sample for the authorization documentation page:
// policies, MapResolver, AuthorizationService, IdentityDecorator, and middleware.
package authz

import (
	"context"
	"reflect"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/scaffold"
)

// Document is a resource owned by one user.
type Document struct {
	orm.Entity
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

// DocumentsAPIController embeds *scaffold.Scaffold[Document] bound to RBAC
// via authorization.BindScaffold and guards custom actions with RequireAction.
type DocumentsAPIController struct {
	authentication.RequireAuthController
	*scaffold.Scaffold[Document]
}

// NewDocumentsAPIController binds RBAC scoping, entity authorization, and
// owner_id stamping onto a headless scaffold controller in one call. The
// binding authorizes; the scaffold still names the writes it serves and
// the fields a request may set.
func NewDocumentsAPIController(docs *orm.Table[Document], policy *authorization.RolePermissionPolicy) *DocumentsAPIController {
	s := scaffold.NewAPI(docs)
	s.Writes = scaffold.AllowAllWrites
	s.FormFields = []string{"title"}
	authorization.BindScaffold(s, policy, "documents", "owner_id")
	c := &DocumentsAPIController{Scaffold: s}
	c.Middleware(authorization.RequireAction(policy, "documents.view"), controller.MiddlewareOnly("Summary"))
	return c
}

// Summary reuses ScopedFind for a custom RBAC-scoped collection endpoint.
func (c *DocumentsAPIController) Summary(ctx context.Context) error {
	q, err := c.ScopedFind(ctx, c)
	if err != nil {
		return err
	}
	rows, err := q.All(ctx)
	if err != nil {
		return err
	}
	return c.RespondJSON(200, map[string]any{"count": len(rows), "owner": authorization.RequestOwnerInt(c.Request())})
}
