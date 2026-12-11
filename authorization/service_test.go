package authorization_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/authorization"
)

type beforeTestPolicy struct {
	beforeResult *authorization.Result
	canResult    authorization.Result
	canCalled    bool
}

func (p *beforeTestPolicy) Before(context.Context, authentication.Identity, any, string) (*authorization.Result, error) {
	return p.beforeResult, nil
}

func (p *beforeTestPolicy) Can(context.Context, authentication.Identity, string, any, ...any) (authorization.Result, error) {
	p.canCalled = true
	return p.canResult, nil
}

type beforeScopeTestPolicy struct {
	beforeResult any
	scopeResult  any
	scopeCalled  bool
}

func (*beforeScopeTestPolicy) Can(context.Context, authentication.Identity, string, any, ...any) (authorization.Result, error) {
	return authorization.NewResult(true), nil
}

func (p *beforeScopeTestPolicy) BeforeScope(context.Context, authentication.Identity, any, string) (any, error) {
	return p.beforeResult, nil
}

func (p *beforeScopeTestPolicy) ApplyScope(context.Context, authentication.Identity, string, any, ...any) (any, error) {
	p.scopeCalled = true
	return p.scopeResult, nil
}

// Ports: Authorization/AuthorizationServiceTest::testNullUserCan
// Ensures policies can authorize or deny unauthenticated (nil) users, such as viewing public vs private resources.
func TestServiceNullUserCan(t *testing.T) {
	resolver := authorization.NewMapResolver()
	if err := resolver.Map(reflect.TypeFor[article](), &articlePolicy{}); err != nil {
		t.Fatal(err)
	}
	service := authorization.NewAuthorizationService(resolver)

	ok, err := service.Can(context.Background(), nil, "view", &article{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Fatal("expected nil user to be denied on private article")
	}

	ok, err = service.Can(context.Background(), nil, "view", &article{Visibility: "public"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Fatal("expected nil user to be allowed on public article")
	}
}

// Ports: Authorization/AuthorizationServiceTest::testCan, Authorization/AuthorizationServiceTest::testCanWithAdditionalParams
// Verifies AuthorizationService.Can dispatches to the resolved policy and forwards optional arguments.
func TestServiceCanAndAdditionalParams(t *testing.T) {
	resolver := authorization.NewMapResolver()
	if err := resolver.Map(reflect.TypeFor[article](), &articlePolicy{}); err != nil {
		t.Fatal(err)
	}
	service := authorization.NewAuthorizationService(resolver)
	user := authorization.NewIdentityDecorator(service, newTestIdentity(map[string]any{"role": "admin"}))

	ok, err := service.Can(context.Background(), user, "add", &article{})
	if err != nil || !ok {
		t.Fatalf("Can(add) = (%v, %v), want (true, nil)", ok, err)
	}

	ok, err = service.Can(context.Background(), user, "withService", &article{}, func() bool { return true })
	if err != nil || !ok {
		t.Fatalf("Can(withService) = (%v, %v), want (true, nil)", ok, err)
	}
}

// Ports: Authorization/AuthorizationServiceTest::testCanWithResult, Authorization/AuthorizationServiceTest::testCanWithResultAndAdditionalParams
// Verifies AuthorizationService.CanResult preserves the Result status and reason and forwards optional arguments.
func TestServiceCanResultAndAdditionalParams(t *testing.T) {
	resolver := authorization.NewMapResolver()
	if err := resolver.Map(reflect.TypeFor[article](), &articlePolicy{}); err != nil {
		t.Fatal(err)
	}
	service := authorization.NewAuthorizationService(resolver)
	user := authorization.NewIdentityDecorator(service, newTestIdentity(map[string]any{"id": 1, "role": "admin"}))

	res, err := service.CanResult(context.Background(), user, "publish", &article{Visibility: "public"})
	if err != nil {
		t.Fatalf("CanResult(publish) err = %v", err)
	}
	if res.Status() || res.Reason() != "public" {
		t.Fatalf("CanResult(publish) = (%v, %q), want (false, %q)", res.Status(), res.Reason(), "public")
	}

	res, err = service.CanResult(context.Background(), user, "withService", &article{}, func() bool { return true })
	if err != nil {
		t.Fatalf("CanResult(withService) err = %v", err)
	}
	if !res.Status() {
		t.Fatalf("CanResult(withService).Status() = false, want true")
	}
}

// Ports: Authorization/AuthorizationServiceTest::testAuthorizationCheckedWithCan, Authorization/AuthorizationServiceTest::testAuthorizationCheckedWithApplyScope, Authorization/AuthorizationServiceTest::testSkipAuthorization
// Confirms authorizationChecked starts false and becomes true after Can, ApplyScope, or SkipAuthorization.
func TestServiceAuthorizationCheckedTracking(t *testing.T) {
	resolver := authorization.NewMapResolver()
	if err := resolver.Map(reflect.TypeFor[article](), &articlePolicy{}); err != nil {
		t.Fatal(err)
	}

	t.Run("Can", func(t *testing.T) {
		svc := authorization.NewAuthorizationService(resolver)
		if svc.AuthorizationChecked() {
			t.Fatal("expected AuthorizationChecked() to start false")
		}
		user := authorization.NewIdentityDecorator(svc, newTestIdentity(map[string]any{"role": "admin"}))
		if _, err := svc.Can(context.Background(), user, "add", &article{}); err != nil {
			t.Fatal(err)
		}
		if !svc.AuthorizationChecked() {
			t.Fatal("expected AuthorizationChecked() true after Can")
		}
	})

	t.Run("ApplyScope", func(t *testing.T) {
		svc := authorization.NewAuthorizationService(resolver)
		if svc.AuthorizationChecked() {
			t.Fatal("expected AuthorizationChecked() to start false")
		}
		user := authorization.NewIdentityDecorator(svc, newTestIdentity(map[string]any{"id": 9}))
		if _, err := svc.ApplyScope(context.Background(), user, "index", &article{}); err != nil {
			t.Fatal(err)
		}
		if !svc.AuthorizationChecked() {
			t.Fatal("expected AuthorizationChecked() true after ApplyScope")
		}
	})

	t.Run("SkipAuthorization", func(t *testing.T) {
		svc := authorization.NewAuthorizationService(resolver)
		if svc.AuthorizationChecked() {
			t.Fatal("expected AuthorizationChecked() to start false")
		}
		svc.SkipAuthorization()
		if !svc.AuthorizationChecked() {
			t.Fatal("expected AuthorizationChecked() true after SkipAuthorization")
		}
	})
}

// Ports: Authorization/AuthorizationServiceTest::testApplyScope, Authorization/AuthorizationServiceTest::testApplyScopeMethodMissing, Authorization/AuthorizationServiceTest::testApplyScopeAdditionalArguments
// Verifies ApplyScope mutates/returns the scoped resource, forwards extra arguments, and errors when the scope action is missing.
func TestServiceApplyScope(t *testing.T) {
	mapResolver := authorization.NewMapResolver()
	if err := mapResolver.Map(reflect.TypeFor[article](), &articlePolicy{}); err != nil {
		t.Fatal(err)
	}
	svc := authorization.NewAuthorizationService(mapResolver)
	user := authorization.NewIdentityDecorator(svc, newTestIdentity(map[string]any{"id": 9}))

	art := &article{}
	scoped, err := svc.ApplyScope(context.Background(), user, "index", art)
	if err != nil {
		t.Fatalf("ApplyScope(index) err = %v", err)
	}
	if scoped != art || art.UserID != 9 {
		t.Fatalf("scoped = %#v (UserID=%d), want same article with UserID=9", scoped, art.UserID)
	}

	_, err = svc.ApplyScope(context.Background(), user, "nope", art)
	var missing *authorization.MissingMethodError
	if !errors.As(err, &missing) || !missing.Scope || missing.Action != "nope" {
		t.Fatalf("ApplyScope(nope) err = %v, want *MissingMethodError{Scope: true}", err)
	}

	ormResolver := newDefaultOrmResolver()
	ormSvc := authorization.NewAuthorizationService(ormResolver)
	ormUser := authorization.NewIdentityDecorator(ormSvc, newTestIdentity(map[string]any{"id": 9}))
	query := &fakeQuery{repo: newArticlesTable()}
	got, err := ormSvc.ApplyScope(context.Background(), ormUser, "additionalArguments", query, "first argument", false)
	if err != nil {
		t.Fatalf("ApplyScope(additionalArguments) err = %v", err)
	}
	if got != query {
		t.Fatal("expected same query instance returned")
	}
	wantWhere := map[string]any{"identity_id": 9, "firstArg": "first argument", "secondArg": false}
	if len(query.whereCalls) != 1 || !reflect.DeepEqual(query.whereCalls[0], wantWhere) {
		t.Fatalf("whereCalls = %#v, want [%#v]", query.whereCalls, wantWhere)
	}
}

// Ports: Authorization/AuthorizationServiceTest::testBeforeFalse, Authorization/AuthorizationServiceTest::testBeforeTrue, Authorization/AuthorizationServiceTest::testBeforeNull, Authorization/AuthorizationServiceTest::testBeforeResultTrue, Authorization/AuthorizationServiceTest::testBeforeResultFalse
// Ensures BeforePolicy short-circuits Can when returning a non-nil Result and delegates to Can when returning nil.
func TestServiceBeforePolicy(t *testing.T) {
	cases := []struct {
		name      string
		before    *authorization.Result
		canRes    authorization.Result
		wantAllow bool
		wantCan   bool
	}{
		{name: "beforeFalse", before: ptrResult(authorization.NewResult(false)), wantAllow: false, wantCan: false},
		{name: "beforeTrue", before: ptrResult(authorization.NewResult(true)), wantAllow: true, wantCan: false},
		{name: "beforeNull", before: nil, canRes: authorization.NewResult(true), wantAllow: true, wantCan: true},
		{name: "beforeResultTrue", before: ptrResult(authorization.NewResult(true, "admin")), wantAllow: true, wantCan: false},
		{name: "beforeResultFalse", before: ptrResult(authorization.NewResult(false, "blocked")), wantAllow: false, wantCan: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pol := &beforeTestPolicy{beforeResult: tc.before, canResult: tc.canRes}
			resolver := authorization.NewMapResolver()
			if err := resolver.Map(reflect.TypeFor[article](), pol); err != nil {
				t.Fatal(err)
			}
			svc := authorization.NewAuthorizationService(resolver)
			user := authorization.NewIdentityDecorator(svc, newTestIdentity(map[string]any{"id": 1}))

			got, err := svc.Can(context.Background(), user, "add", &article{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.wantAllow {
				t.Fatalf("Can() = %v, want %v", got, tc.wantAllow)
			}
			if pol.canCalled != tc.wantCan {
				t.Fatalf("canCalled = %v, want %v", pol.canCalled, tc.wantCan)
			}
		})
	}
}

// Ports: Authorization/AuthorizationServiceTest::testBeforeScopeNonNull, Authorization/AuthorizationServiceTest::testBeforeScopeNull
// Ensures BeforeScopePolicy short-circuits ApplyScope on non-nil returns and delegates to ApplyScope on nil.
func TestServiceBeforeScopePolicy(t *testing.T) {
	t.Run("nonNull", func(t *testing.T) {
		pol := &beforeScopeTestPolicy{beforeResult: "foo", scopeResult: "bar"}
		resolver := authorization.NewMapResolver()
		_ = resolver.Map(reflect.TypeFor[article](), pol)
		svc := authorization.NewAuthorizationService(resolver)
		user := authorization.NewIdentityDecorator(svc, newTestIdentity(map[string]any{"id": 1}))

		got, err := svc.ApplyScope(context.Background(), user, "index", &article{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "foo" || pol.scopeCalled {
			t.Fatalf("got = %v (scopeCalled=%v), want foo (false)", got, pol.scopeCalled)
		}
	})

	t.Run("null", func(t *testing.T) {
		pol := &beforeScopeTestPolicy{beforeResult: nil, scopeResult: "bar"}
		resolver := authorization.NewMapResolver()
		_ = resolver.Map(reflect.TypeFor[article](), pol)
		svc := authorization.NewAuthorizationService(resolver)
		user := authorization.NewIdentityDecorator(svc, newTestIdentity(map[string]any{"id": 1}))

		got, err := svc.ApplyScope(context.Background(), user, "index", &article{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "bar" || !pol.scopeCalled {
			t.Fatalf("got = %v (scopeCalled=%v), want bar (true)", got, pol.scopeCalled)
		}
	})
}

// Ports: Authorization/AuthorizationServiceTest::testMissingMethod
// Ensures requesting an undefined policy action returns MissingMethodError naming the expected method and action.
func TestServiceMissingMethod(t *testing.T) {
	resolver := authorization.NewMapResolver()
	_ = resolver.Map(reflect.TypeFor[article](), &articlePolicy{})
	svc := authorization.NewAuthorizationService(resolver)
	user := authorization.NewIdentityDecorator(svc, newTestIdentity(map[string]any{"id": 1}))

	_, err := svc.Can(context.Background(), user, "disable", &article{})
	var missing *authorization.MissingMethodError
	if !errors.As(err, &missing) {
		t.Fatalf("err = %v, want *MissingMethodError", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "`canDisable`") || !strings.Contains(msg, "`disable`") {
		t.Fatalf("error message %q missing expected method/action names", msg)
	}
}

func ptrResult(r authorization.Result) *authorization.Result { return &r }
