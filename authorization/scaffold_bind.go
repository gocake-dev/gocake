package authorization

import (
	"context"
	"fmt"
	"strings"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/scaffold"
)

// BindScaffoldOption configures BindScaffold.
type BindScaffoldOption[E any] func(*bindScaffoldConfig[E])

type bindScaffoldConfig[E any] struct {
	stampOwnerOnAdd bool
	scopeFn         ScopeFunc[E]
}

// WithoutOwnerStamp disables automatic ownerField stamping on scaffold "add".
func WithoutOwnerStamp[E any]() BindScaffoldOption[E] {
	return func(c *bindScaffoldConfig[E]) { c.stampOwnerOnAdd = false }
}

// WithCustomScope supplies a custom ScopeFunc[E] for "own" entity checks.
func WithCustomScope[E any](fn ScopeFunc[E]) BindScaffoldOption[E] {
	return func(c *bindScaffoldConfig[E]) { c.scopeFn = fn }
}

// BindScaffold wires RolePermissionPolicy scoping (ScopeQuery and
// ScopeMember), entity-level authorization (Authorize), and optional
// server-owned ownerField stamping on "add" (preserving any existing
// BeforeMarshal callback) onto s.
//
// A ScopeQuery or ScopeMember already installed on s (a tenant filter, for
// example) is preserved: it runs first and the permission scope narrows its
// query further. The collection scope requires the index permission. The
// member scope (view, edit, delete and custom member actions through
// LoadAuthorized) requires the permission of the action being served
// instead, so a role without index access can still reach the members its
// permissions cover. A member the caller's permissions give no sight of is
// a 404, exactly as a missing one; a member the caller may view but not
// act on reaches Authorize and is a 403.
//
// BindScaffold does not enable writes: set s.Writes and the scaffold's
// field allowlist explicitly.
func BindScaffold[E any](
	s *scaffold.Scaffold[E],
	policy *RolePermissionPolicy,
	key string,
	ownerField string,
	opts ...BindScaffoldOption[E],
) {
	cfg := bindScaffoldConfig[E]{
		stampOwnerOnAdd: ownerField != "",
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	prevScope, prevMember := s.ScopeQuery, s.ScopeMember
	permScope := ScopePermission[controller.Controller, E](policy, key, ownerField)
	s.ScopeQuery = func(ctx context.Context, ctrl controller.Controller, q *orm.Query[E]) (*orm.Query[E], error) {
		if prevScope != nil {
			var err error
			if q, err = prevScope(ctx, ctrl, q); err != nil {
				return nil, err
			}
			if q == nil {
				return nil, scaffold.ErrNilScope
			}
		}
		return permScope(ctx, ctrl, q)
	}
	memberScope := scopeMemberPermission[E](policy, key, ownerField, cfg.scopeFn != nil)
	s.ScopeMember = func(ctx context.Context, ctrl controller.Controller, action string, q *orm.Query[E]) (*orm.Query[E], error) {
		var err error
		switch {
		case prevMember != nil:
			q, err = prevMember(ctx, ctrl, action, q)
		case prevScope != nil:
			q, err = prevScope(ctx, ctrl, q)
		}
		if err != nil {
			return nil, err
		}
		if q == nil {
			return nil, scaffold.ErrNilScope
		}
		return memberScope(ctx, ctrl, action, q)
	}
	if cfg.scopeFn != nil {
		s.Authorize = RequirePermission[controller.Controller, E](policy, key, ownerField, cfg.scopeFn)
	} else {
		s.Authorize = RequirePermission[controller.Controller, E](policy, key, ownerField)
	}

	if cfg.stampOwnerOnAdd && ownerField != "" {
		prev := s.BeforeMarshal
		s.BeforeMarshal = func(ctx context.Context, ctrl controller.Controller, action string, data map[string]any) error {
			if action == "add" {
				if ident := requestIdentity(controllerRequest(ctrl)); ident != nil {
					if uid := policy.IDOf(ident); uid != nil {
						data[ownerField] = uid
					}
				}
			}
			if prev != nil {
				return prev(ctx, ctrl, action, data)
			}
			return nil
		}
	}
}

// scopeMemberPermission returns the permission part of BindScaffold's
// ScopeMember. The caller needs the permission of action itself ("<key>.edit"
// for edit), not the index permission. With scope "all" the query is
// returned as it is. With scope "own" the query is filtered to the caller's
// own records, unless the caller can see the others anyway (the view
// permission has scope "all"), or ownership is decided by a custom scope
// function (customScope): then the record is loaded and Authorize, which
// runs after the lookup, answers 403 for a record that is not the caller's.
//
// Scope "own" without an ownerField and without a custom scope function
// has nothing to tell the caller's records by, and Authorize has no owner
// to compare either, so it fails closed with *ForbiddenError even if a
// tenant-only ScopeQuery or ScopeMember was installed before BindScaffold.
func scopeMemberPermission[E any](
	policy *RolePermissionPolicy,
	key string,
	ownerField string,
	customScope bool,
) func(ctx context.Context, ctrl controller.Controller, action string, q *orm.Query[E]) (*orm.Query[E], error) {
	return func(ctx context.Context, ctrl controller.Controller, action string, q *orm.Query[E]) (*orm.Query[E], error) {
		identity := requestIdentity(controllerRequest(ctrl))
		if identity == nil {
			return nil, &MissingIdentityError{}
		}
		permKey := resolvePermissionKey(key, action)
		scope, ok, err := policy.ResolveScope(ctx, identity, permKey)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, &ForbiddenError{
				Result: NewResult(false, fmt.Sprintf("role %q lacks permission %q", policy.RoleOf(identity), permKey)),
			}
		}
		if scope == PermissionScopeAll {
			return q, nil
		}
		if scope != PermissionScopeOwn {
			return nil, &ForbiddenError{
				Result: NewResult(false, fmt.Sprintf("unsupported permission scope %q for %q", scope, permKey)),
			}
		}
		if customScope {
			return q, nil
		}
		if ownerField == "" {
			return nil, &ForbiddenError{
				Result: NewResult(false, fmt.Sprintf("permission %q is restricted to own records, and the scaffold has no owner field or custom scope to tell them by", permKey)),
			}
		}
		if viewKey := resolvePermissionKey(key, "view"); viewKey != permKey {
			viewScope, canView, err := policy.ResolveScope(ctx, identity, viewKey)
			if err != nil {
				return nil, err
			}
			if canView && viewScope == PermissionScopeAll {
				return q, nil
			}
		}
		userID := policy.IDOf(identity)
		if userID == nil {
			return nil, &ForbiddenError{
				Result: NewResult(false, "authenticated identity has no ID for own scope"),
			}
		}
		col := ownerField
		if repo := q.Repository(); repo != nil && repo.Alias() != "" && !strings.Contains(ownerField, ".") {
			col = repo.Alias() + "." + ownerField
		}
		return q.Where(map[string]any{col: userID}), nil
	}
}

// CheckActionScope verifies that req carries an authenticated identity granted
// permKey in policy, returning the granted scope ("all" or "own") and identity.
// Missing identity returns authentication.ErrUnauthenticated (401); denied
// permission returns *ForbiddenError (403).
func CheckActionScope(
	ctx context.Context,
	req *cakehttp.ServerRequest,
	policy *RolePermissionPolicy,
	permKey string,
) (string, authentication.Identity, error) {
	ident := requestIdentity(req)
	if ident == nil {
		return "", nil, authentication.ErrUnauthenticated
	}
	scope, ok, err := policy.ResolveScope(ctx, ident, permKey)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		return "", nil, &ForbiddenError{
			Action: permKey,
			Result: NewResult(false, fmt.Sprintf("role %q lacks permission %q", policy.RoleOf(ident), permKey)),
		}
	}
	return scope, ident, nil
}

// OwnerScopeInt checks permKey via CheckActionScope and returns nil when the
// caller has "all" scope, or a pointer to the authenticated user's integer ID
// when the caller has "own" scope.
func OwnerScopeInt(
	ctx context.Context,
	req *cakehttp.ServerRequest,
	policy *RolePermissionPolicy,
	permKey string,
) (*int, error) {
	scope, ident, err := CheckActionScope(ctx, req, policy, permKey)
	if err != nil {
		return nil, err
	}
	if scope == PermissionScopeAll {
		return nil, nil
	}
	if scope != PermissionScopeOwn {
		return nil, &ForbiddenError{
			Action: permKey,
			Result: NewResult(false, fmt.Sprintf("unsupported permission scope %q for %q", scope, permKey)),
		}
	}
	rawID := policy.IDOf(ident)
	switch v := rawID.(type) {
	case int:
		return &v, nil
	case int64:
		n := int(v)
		return &n, nil
	default:
		return nil, &ForbiddenError{
			Action: permKey,
			Result: NewResult(false, "authenticated identity has no integer ID for own scope"),
		}
	}
}

const (
	actionScopeAttr    = "authorization.actionScope"
	actionOwnerIntAttr = "authorization.actionOwnerInt"
)

// RequireAction returns a controller middleware (for use with
// controller.BaseController.Middleware + controller.MiddlewareOnly) that
// declaratively enforces permKey before the action executes. It returns 401
// (authentication.ErrUnauthenticated) when unauthenticated and 403
// (*ForbiddenError) when denied, and attaches the resolved scope and optional
// integer owner scope onto the request for RequestScope / RequestOwnerInt.
func RequireAction(policy *RolePermissionPolicy, permKey string) cakehttp.Middleware {
	return cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		ctx := req.Context()
		scope, ident, err := CheckActionScope(ctx, req, policy, permKey)
		if err != nil {
			return nil, err
		}
		req = req.WithAttribute(actionScopeAttr, scope)
		if scope == PermissionScopeOwn {
			rawID := policy.IDOf(ident)
			switch v := rawID.(type) {
			case int:
				id := v
				req = req.WithAttribute(actionOwnerIntAttr, &id)
			case int64:
				id := int(v)
				req = req.WithAttribute(actionOwnerIntAttr, &id)
			default:
				return nil, &ForbiddenError{
					Action: permKey,
					Result: NewResult(false, "authenticated identity has no integer ID for own scope"),
				}
			}
		} else {
			req = req.WithAttribute(actionOwnerIntAttr, (*int)(nil))
		}
		return next.Handle(req)
	})
}

// RequestScope returns the permission scope ("all" or "own") attached by
// RequireAction, or "" if RequireAction did not run on req.
func RequestScope(req *cakehttp.ServerRequest) string {
	if req == nil {
		return ""
	}
	v, _ := req.Attribute(actionScopeAttr)
	s, _ := v.(string)
	return s
}

// RequestOwnerInt returns the *int owner scope attached by RequireAction (nil
// for "all" scope, non-nil pointer to the authenticated user's ID for "own").
func RequestOwnerInt(req *cakehttp.ServerRequest) *int {
	if req == nil {
		return nil
	}
	v, _ := req.Attribute(actionOwnerIntAttr)
	p, _ := v.(*int)
	return p
}
