package authorization_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/authorization"
)

// Ports: Authorization/IdentityDecoratorTest::testConstructorAccepted
// Ensures IdentityDecorator wraps identities built from both map and struct entity data and exposes fields via Get.
func TestIdentityDecoratorConstructorAccepted(t *testing.T) {
	svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
	cases := []struct {
		name string
		data any
	}{
		{name: "map", data: map[string]any{"id": 1}},
		{name: "entity", data: &article{ID: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := authorization.NewIdentityDecorator(svc, newTestIdentity(tc.data))
			if got := id.Get("id"); got != 1 {
				t.Fatalf("Get(id) = %v, want 1", got)
			}
			if got := id.Identifier(); got != 1 {
				t.Fatalf("Identifier() = %v, want 1", got)
			}
		})
	}
}

// Ports: Authorization/IdentityDecoratorTest::testCanDelegation
// Ensures IdentityDecorator.Can delegates to AuthorizationService.Can passing itself as the identity.
func TestIdentityDecoratorCanDelegation(t *testing.T) {
	var seenUser authentication.Identity
	var seenAction string
	var seenResource any

	pol := authorization.PolicyFunc(func(_ context.Context, user authentication.Identity, action string, resource any, _ ...any) (authorization.Result, error) {
		seenUser = user
		seenAction = action
		seenResource = resource
		return authorization.NewResult(true), nil
	})
	resolver := authorization.NewMapResolver()
	_ = resolver.Map(reflect.TypeFor[article](), pol)
	svc := authorization.NewAuthorizationService(resolver)
	identity := authorization.NewIdentityDecorator(svc, newTestIdentity(map[string]any{"id": 1}))

	res := &article{ID: 5}
	ok, err := identity.Can(context.Background(), "update", res)
	if err != nil || !ok {
		t.Fatalf("Can() = (%v, %v), want (true, nil)", ok, err)
	}
	if seenUser != identity || seenAction != "update" || seenResource != res {
		t.Fatalf("delegated (%v, %q, %v), want (%v, %q, %v)", seenUser, seenAction, seenResource, identity, "update", res)
	}
}

type scopeCapturePolicy struct {
	seenUser     authentication.Identity
	seenAction   string
	seenResource any
	seenArgs     []any
}

func (*scopeCapturePolicy) Can(context.Context, authentication.Identity, string, any, ...any) (authorization.Result, error) {
	return authorization.NewResult(true), nil
}

func (p *scopeCapturePolicy) ApplyScope(_ context.Context, user authentication.Identity, action string, resource any, args ...any) (any, error) {
	p.seenUser = user
	p.seenAction = action
	p.seenResource = resource
	p.seenArgs = args
	return true, nil
}

// Ports: Authorization/IdentityDecoratorTest::testApplyScopeDelegation, Authorization/IdentityDecoratorTest::testApplyScopeAdditionalParams
// Ensures IdentityDecorator.ApplyScope delegates to the service with itself as identity and forwards additional arguments.
func TestIdentityDecoratorApplyScopeDelegation(t *testing.T) {
	pol := &scopeCapturePolicy{}
	resolver := authorization.NewMapResolver()
	_ = resolver.Map(reflect.TypeFor[article](), pol)
	svc := authorization.NewAuthorizationService(resolver)
	identity := authorization.NewIdentityDecorator(svc, newTestIdentity(map[string]any{"id": 1}))

	res := &article{ID: 7}
	got, err := identity.ApplyScope(context.Background(), "update", res)
	if err != nil || got != true {
		t.Fatalf("ApplyScope() = (%v, %v), want (true, nil)", got, err)
	}
	if pol.seenUser != identity || pol.seenAction != "update" || pol.seenResource != res || len(pol.seenArgs) != 0 {
		t.Fatalf("unexpected delegation state: %#v", pol)
	}

	got, err = identity.ApplyScope(context.Background(), "update", res, "first argument", false)
	if err != nil || got != true {
		t.Fatalf("ApplyScope(args) = (%v, %v), want (true, nil)", got, err)
	}
	wantArgs := []any{"first argument", false}
	if !reflect.DeepEqual(pol.seenArgs, wantArgs) {
		t.Fatalf("seenArgs = %#v, want %#v", pol.seenArgs, wantArgs)
	}
}

// Ports: Authorization/IdentityDecoratorTest::testGetOriginalData, Authorization/IdentityDecoratorTest::testGetOriginalDataWrappedObjectHasOriginalData
// Ensures GetOriginalData returns the underlying identity payload and unwraps nested IdentityDecorators.
func TestIdentityDecoratorGetOriginalData(t *testing.T) {
	svc := authorization.NewAuthorizationService(authorization.NewMapResolver())
	raw := map[string]any{"id": 2}
	inner := authorization.NewIdentityDecorator(svc, newTestIdentity(raw))

	if !reflect.DeepEqual(inner.GetOriginalData(), raw) {
		t.Fatalf("GetOriginalData() = %#v, want %#v", inner.GetOriginalData(), raw)
	}

	outer := authorization.NewIdentityDecorator(svc, inner)
	if !reflect.DeepEqual(outer.GetOriginalData(), raw) {
		t.Fatalf("nested GetOriginalData() = %#v, want %#v", outer.GetOriginalData(), raw)
	}

	data, err := json.Marshal(outer)
	if err != nil {
		t.Fatalf("MarshalJSON err = %v", err)
	}
	if string(data) != `{"id":2}` {
		t.Fatalf("MarshalJSON = %s, want {\"id\":2}", data)
	}
}
