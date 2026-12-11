package authorization

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sync"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/datasource"
)

// Resolver selects the policy responsible for a resource.
type Resolver interface {
	GetPolicy(ctx context.Context, resource any) (Policy, error)
}

type repositoryQuery interface {
	Repository() datasource.Repository
}

// MissingPolicyError identifies a resource that none of the policies cover
// (CakePHP's MissingPolicyException).
type MissingPolicyError struct {
	Resource any
}

// Error implements error.
func (e *MissingPolicyError) Error() string {
	message := fmt.Sprintf("policy for `%s` has not been defined", resourceName(e.Resource))
	if q, ok := e.Resource.(repositoryQuery); ok && !nilReference(q) {
		if repo := q.Repository(); !nilReference(repo) {
			message += fmt.Sprintf(". This resource looks like a `Query`; define a policy for repository `%s`", repo.Alias())
		}
	}
	return message
}

// StatusCode returns 500 Internal Server Error (cakehttp.StatusCoder).
func (*MissingPolicyError) StatusCode() int { return http.StatusInternalServerError }

func (*MissingPolicyError) authorizationError() {}

// nilReference also recognizes typed nils in policies, resolvers and repositories.
func nilReference(v any) bool {
	if v == nil {
		return true
	}
	value := reflect.ValueOf(v)
	switch value.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Func, reflect.Slice, reflect.Chan, reflect.Interface:
		return value.IsNil()
	}
	return false
}

// structType accepts an instance or a type token, normalizing a pointer and its value.
func structType(resource any) reflect.Type {
	t, ok := resource.(reflect.Type)
	if !ok {
		t = reflect.TypeOf(resource)
	}
	if t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return nil
	}
	return t
}

// MapPolicyFactory receives the original resource and the resolver that selected it.
type MapPolicyFactory func(ctx context.Context, resource any, resolver *MapResolver) (Policy, error)

// MapResolver maps exact resource types to policies. Its zero value is usable.
type MapResolver struct {
	mu        sync.RWMutex
	factories map[reflect.Type]MapPolicyFactory
}

// NewMapResolver constructs an empty resolver.
func NewMapResolver() *MapResolver { return &MapResolver{} }

// Map registers a policy instance to be returned on every lookup.
func (m *MapResolver) Map(resource reflect.Type, policy Policy) error {
	if nilReference(policy) {
		return errors.New("authorization: missing policy")
	}
	return m.MapFactory(resource, func(context.Context, any, *MapResolver) (Policy, error) {
		return policy, nil
	})
}

// MapFactory replaces the policy factory registered for resource.
func (m *MapResolver) MapFactory(resource reflect.Type, factory MapPolicyFactory) error {
	t := structType(resource)
	if t == nil || factory == nil {
		return errors.New("authorization: mapping needs a resource struct type and a policy factory")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.factories == nil {
		m.factories = make(map[reflect.Type]MapPolicyFactory)
	}
	m.factories[t] = factory
	return nil
}

// MapClass constructs a fresh policy of the supplied type or resolves it through
// the optional container under its full Go import path followed by "." and its name.
func (m *MapResolver) MapClass(resource, policy reflect.Type, container core.ServiceSource) error {
	t := structType(policy)
	if t == nil || !reflect.PointerTo(t).Implements(reflect.TypeFor[Policy]()) {
		return errors.New("authorization: policy type does not implement Policy")
	}
	name := typeServiceID(t)
	return m.MapFactory(resource, func(ctx context.Context, _ any, _ *MapResolver) (Policy, error) {
		if container != nil && container.Has(name) {
			return containerPolicy(ctx, container, name)
		}
		return reflect.New(t).Interface().(Policy), nil
	})
}

// typeServiceID returns the canonical DI container key for a struct type.
func typeServiceID(t reflect.Type) string {
	if t.PkgPath() == "" {
		return t.Name()
	}
	return t.PkgPath() + "." + t.Name()
}

func containerPolicy(ctx context.Context, source core.ServiceSource, name string) (Policy, error) {
	value, err := source.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	policy, ok := value.(Policy)
	if !ok || nilReference(policy) {
		return nil, fmt.Errorf("authorization: service %q does not implement Policy", name)
	}
	return policy, nil
}

// GetPolicy looks up an instance or its reflect.Type.
func (m *MapResolver) GetPolicy(ctx context.Context, resource any) (Policy, error) {
	t := structType(resource)
	if t == nil {
		return nil, fmt.Errorf("authorization: expected a resource struct or its type, got %T", resource)
	}
	m.mu.RLock()
	factory := m.factories[t]
	m.mu.RUnlock()
	if factory == nil {
		return nil, &MissingPolicyError{Resource: resource}
	}
	policy, err := factory(ctx, resource, m)
	if err == nil && nilReference(policy) {
		return nil, fmt.Errorf("authorization: policy factory for %s returned nil", t)
	}
	return policy, err
}

// ResolverCollection tries resolvers in order, continuing only on MissingPolicyError.
// Configure its members before serving requests.
type ResolverCollection struct {
	resolvers []Resolver
}

// NewResolverCollection builds a collection trying resolvers in order.
func NewResolverCollection(resolvers ...Resolver) *ResolverCollection {
	return &ResolverCollection{resolvers: append([]Resolver(nil), resolvers...)}
}

// Add appends resolver to the collection.
func (c *ResolverCollection) Add(resolver Resolver) { c.resolvers = append(c.resolvers, resolver) }

// GetPolicy tries each resolver in order, advancing only on MissingPolicyError.
func (c *ResolverCollection) GetPolicy(ctx context.Context, resource any) (Policy, error) {
	for _, resolver := range c.resolvers {
		if nilReference(resolver) {
			return nil, errors.New("authorization: nil resolver in collection")
		}
		policy, err := resolver.GetPolicy(ctx, resource)
		var missing *MissingPolicyError
		if !errors.As(err, &missing) {
			return policy, err
		}
	}
	return nil, &MissingPolicyError{Resource: resource}
}
