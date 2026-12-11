// Package authorization applies resource policies to authenticated identities and guests.
package authorization

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
)

// Result preserves a policy's decision and optional explanation. Its zero value denies access.
type Result struct {
	status bool
	reason string
}

// NewResult constructs a policy Result with the given decision and optional reason.
func NewResult(status bool, reason ...string) Result {
	r := Result{status: status}
	if len(reason) > 0 {
		r.reason = reason[0]
	}
	return r
}

// Status reports whether access was granted.
func (r Result) Status() bool { return r.status }

// Reason returns the optional explanation attached to the decision.
func (r Result) Reason() string { return r.reason }

// Policy checks an action on a resource. The identity is nil for a guest.
type Policy interface {
	Can(ctx context.Context, user authentication.Identity, action string, resource any, args ...any) (Result, error)
}

// PolicyFunc adapts a function to Policy.
type PolicyFunc func(ctx context.Context, user authentication.Identity, action string, resource any, args ...any) (Result, error)

// Can implements Policy.
func (f PolicyFunc) Can(ctx context.Context, user authentication.Identity, action string, resource any, args ...any) (Result, error) {
	return f(ctx, user, action, resource, args...)
}

// ResolverFunc looks up the policy for a resource with the caller's context.
type ResolverFunc func(ctx context.Context, resource any) (Policy, error)

// GetPolicy implements Resolver.
func (f ResolverFunc) GetPolicy(ctx context.Context, resource any) (Policy, error) {
	return f(ctx, resource)
}

// BeforePolicy can decide a check before action dispatch. A nil decision delegates to Can.
type BeforePolicy interface {
	Before(ctx context.Context, user authentication.Identity, resource any, action string) (*Result, error)
}

// ScopePolicy restricts or replaces a resource, such as a query before it is executed.
type ScopePolicy interface {
	ApplyScope(ctx context.Context, user authentication.Identity, action string, resource any, args ...any) (any, error)
}

// BeforeScopePolicy can return a scoped resource before normal scope dispatch.
type BeforeScopePolicy interface {
	BeforeScope(ctx context.Context, user authentication.Identity, resource any, action string) (any, error)
}

// RequestPolicy checks whether an identity may access an incoming HTTP request
// (CakePHP's RequestPolicyInterface).
type RequestPolicy interface {
	CanAccess(ctx context.Context, user authentication.Identity, req *cakehttp.ServerRequest) (Result, error)
}

// RequestPolicyFunc adapts a function to both RequestPolicy and Policy (for
// the "access" action).
type RequestPolicyFunc func(ctx context.Context, user authentication.Identity, req *cakehttp.ServerRequest) (Result, error)

// CanAccess implements RequestPolicy.
func (f RequestPolicyFunc) CanAccess(ctx context.Context, user authentication.Identity, req *cakehttp.ServerRequest) (Result, error) {
	return f(ctx, user, req)
}

// Can implements Policy, dispatching the "access" action to CanAccess and
// returning MissingMethodError for any other action.
func (f RequestPolicyFunc) Can(ctx context.Context, user authentication.Identity, action string, resource any, _ ...any) (Result, error) {
	if action != "access" {
		return Result{}, &MissingMethodError{Action: action, Policy: f}
	}
	req, ok := resource.(*cakehttp.ServerRequest)
	if !ok || req == nil {
		return Result{}, errors.New("authorization: RequestPolicy expects a *cakehttp.ServerRequest resource")
	}
	return f(ctx, user, req)
}

// AdaptRequestPolicy wraps any RequestPolicy as a Policy handling the "access" action.
func AdaptRequestPolicy(p RequestPolicy) Policy {
	if p == nil {
		return nil
	}
	if full, ok := p.(Policy); ok {
		return full
	}
	return requestPolicyAdapter{policy: p}
}

type requestPolicyAdapter struct {
	policy RequestPolicy
}

func (a requestPolicyAdapter) Can(ctx context.Context, user authentication.Identity, action string, resource any, _ ...any) (Result, error) {
	if action != "access" {
		return Result{}, &MissingMethodError{Action: action, Policy: a}
	}
	req, ok := resource.(*cakehttp.ServerRequest)
	if !ok || req == nil {
		return Result{}, errors.New("authorization: RequestPolicy expects a *cakehttp.ServerRequest resource")
	}
	return a.policy.CanAccess(ctx, user, req)
}

// AuthorizationService tracks authorization checks for one request. The
// underlying Resolver may be shared across requests.
type AuthorizationService struct {
	resolver Resolver
	checked  atomic.Bool
	claimed  atomic.Bool
}

// NewAuthorizationService constructs a per-request service backed by resolver.
func NewAuthorizationService(resolver Resolver) *AuthorizationService {
	return &AuthorizationService{resolver: resolver}
}

// AuthorizationService satisfies ServiceProvider for single-request usage.
// Reusing the same service across requests via AuthorizationMiddleware returns
// ErrServiceReused.
func (s *AuthorizationService) AuthorizationService(*cakehttp.ServerRequest) (*AuthorizationService, error) {
	return s, nil
}

func (s *AuthorizationService) claimForRequest() error {
	if !s.claimed.CompareAndSwap(false, true) {
		return ErrServiceReused
	}
	return nil
}

// AuthorizationChecked reports whether an authorization check has been
// performed or explicitly skipped on this service.
func (s *AuthorizationService) AuthorizationChecked() bool {
	return s != nil && s.checked.Load()
}

// SkipAuthorization marks authorization as checked for this request.
func (s *AuthorizationService) SkipAuthorization() *AuthorizationService {
	if s != nil {
		s.checked.Store(true)
	}
	return s
}

func (s *AuthorizationService) policy(ctx context.Context, resource any) (Policy, error) {
	if s == nil {
		return nil, errors.New("authorization: service is missing")
	}
	s.checked.Store(true)
	if nilReference(s.resolver) {
		return nil, errors.New("authorization: resolver is missing")
	}
	policy, err := s.resolver.GetPolicy(ctx, resource)
	if err == nil && nilReference(policy) {
		return nil, &MissingPolicyError{Resource: resource}
	}
	return policy, err
}

// CanResult evaluates action on resource for user and returns the full Result.
func (s *AuthorizationService) CanResult(ctx context.Context, user authentication.Identity, action string, resource any, args ...any) (Result, error) {
	p, err := s.policy(ctx, resource)
	if err != nil {
		return Result{}, err
	}
	if nilReference(user) {
		user = nil
	}
	if before, ok := p.(BeforePolicy); ok {
		r, err := before.Before(ctx, user, resource, action)
		if err != nil {
			return Result{}, err
		}
		if r != nil {
			return *r, nil
		}
	}
	return p.Can(ctx, user, action, resource, args...)
}

// Can evaluates action on resource for user and returns whether it is allowed.
func (s *AuthorizationService) Can(ctx context.Context, user authentication.Identity, action string, resource any, args ...any) (bool, error) {
	result, err := s.CanResult(ctx, user, action, resource, args...)
	return err == nil && result.Status(), err
}

// ApplyScope applies the policy scope for action to resource for user.
func (s *AuthorizationService) ApplyScope(ctx context.Context, user authentication.Identity, action string, resource any, args ...any) (any, error) {
	p, err := s.policy(ctx, resource)
	if err != nil {
		return nil, err
	}
	if nilReference(user) {
		user = nil
	}
	if before, ok := p.(BeforeScopePolicy); ok {
		r, err := before.BeforeScope(ctx, user, resource, action)
		if err != nil || r != nil {
			return r, err
		}
	}
	scope, ok := p.(ScopePolicy)
	if !ok {
		return nil, &MissingMethodError{Action: action, Policy: p, Scope: true}
	}
	return scope.ApplyScope(ctx, user, action, resource, args...)
}
