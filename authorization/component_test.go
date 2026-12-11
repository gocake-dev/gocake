package authorization_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/routing"
)

func newComponentFixture(action string, identityData map[string]any, resolver authorization.Resolver, cfg ...authorization.ComponentConfig) (*testController, *authorization.AuthorizationService, *authorization.AuthorizationComponent) {
	if resolver == nil {
		resolver = newDefaultOrmResolver()
	}
	svc := authorization.NewAuthorizationService(resolver)
	req := newTestRequest(http.MethodGet, "/articles/"+action).
		WithAttribute(routing.ParamsAttribute, &routing.Params{Controller: "Articles", Action: action}).
		WithAttribute(authorization.ServiceAttribute, svc)
	if identityData != nil {
		id := authorization.NewIdentityDecorator(svc, newTestIdentity(identityData))
		req = req.WithAttribute(authorization.DefaultIdentityAttribute, id)
	}
	ctrl := &testController{table: newArticlesTable()}
	ctrl.SetRequest(req)
	comp := authorization.NewComponent(ctrl, cfg...)
	return ctrl, svc, comp
}

// Ports: Authorization/Controller/Component/AuthorizationComponentTest::testNullIdentityForbiddenException, Authorization/Controller/Component/AuthorizationComponentTest::testNullIdentityAllowed, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeUnresolvedPolicy, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeBadIdentity
// Verifies AuthorizationComponent allows or denies nil identities per policy and reports missing policies or invalid identity attributes.
func TestComponentIdentityAndUnresolvedPolicy(t *testing.T) {
	ctx := context.Background()

	t.Run("nullIdentityForbidden", func(t *testing.T) {
		_, _, comp := newComponentFixture("view", nil, nil)
		err := comp.Authorize(ctx, &article{Visibility: "private"})
		var forbidden *authorization.ForbiddenError
		if !errors.As(err, &forbidden) {
			t.Fatalf("err = %v, want *ForbiddenError", err)
		}
		if !strings.Contains(err.Error(), "identity is not authorized to perform `view` on `*authorization_test.article`") {
			t.Fatalf("unexpected message: %q", err.Error())
		}
	})

	t.Run("nullIdentityAllowed", func(t *testing.T) {
		_, _, comp := newComponentFixture("view", nil, nil)
		if err := comp.Authorize(ctx, &article{Visibility: "public"}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("unresolvedPolicy", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", map[string]any{"id": 1, "role": "user"}, nil)
		err := comp.Authorize(ctx, struct{}{})
		var missing *authorization.MissingPolicyError
		if !errors.As(err, &missing) {
			t.Fatalf("err = %v, want *MissingPolicyError", err)
		}
	})

	t.Run("badIdentity", func(t *testing.T) {
		ctrl, _, comp := newComponentFixture("edit", map[string]any{"id": 1}, nil)
		ctrl.SetRequest(ctrl.Request().WithAttribute("identity", "derp"))
		err := comp.Authorize(ctx, &article{UserID: 1})
		if !errors.Is(err, authorization.ErrInvalidIdentity) || !strings.Contains(err.Error(), "expected `identity`") {
			t.Fatalf("err = %v, want ErrInvalidIdentity mentioning identity", err)
		}
	})
}

// Ports: Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeFailedCheck, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeFailedCheckWithResult, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeSuccessfulCheckWithResult, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeSuccessCheckImplicitAction, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeSuccessCheckExplicitAction, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeSuccessCheckMappedAction
// Verifies AuthorizationComponent.Authorize handles implicit, explicit, and mapped actions and retains denial Result reasons in ForbiddenError.
func TestComponentAuthorizeChecks(t *testing.T) {
	ctx := context.Background()
	user := map[string]any{"id": 1, "role": "user"}

	t.Run("failedCheck", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", user, nil)
		err := comp.Authorize(ctx, &article{UserID: 99})
		var forbidden *authorization.ForbiddenError
		if !errors.As(err, &forbidden) {
			t.Fatalf("err = %v, want *ForbiddenError", err)
		}
	})

	t.Run("failedCheckWithResult", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", user, nil)
		err := comp.Authorize(ctx, &article{UserID: 1, Visibility: "public"}, "publish")
		var forbidden *authorization.ForbiddenError
		if !errors.As(err, &forbidden) {
			t.Fatalf("err = %v, want *ForbiddenError", err)
		}
		if forbidden.Result.Status() || forbidden.Result.Reason() != "public" {
			t.Fatalf("Result = (%v, %q), want (false, public)", forbidden.Result.Status(), forbidden.Result.Reason())
		}
	})

	t.Run("successfulCheckWithResult", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", user, nil)
		if err := comp.Authorize(ctx, &article{UserID: 1}, "publish"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("successImplicitAction", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", user, nil)
		if err := comp.Authorize(ctx, &article{UserID: 1}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("successExplicitAction", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", user, nil)
		if err := comp.Authorize(ctx, &article{UserID: 1}, "edit"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("successMappedAction", func(t *testing.T) {
		var actions []string
		pol := authorization.PolicyFunc(func(_ context.Context, _ authentication.Identity, action string, _ any, _ ...any) (authorization.Result, error) {
			actions = append(actions, action)
			return authorization.NewResult(action == "modify"), nil
		})
		r := authorization.NewMapResolver()
		_ = r.Map(reflect.TypeFor[article](), pol)
		_, _, comp := newComponentFixture("edit", user, r, authorization.ComponentConfig{
			ActionMap: map[string]string{"edit": "modify"},
		})
		if err := comp.Authorize(ctx, &article{UserID: 1}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !reflect.DeepEqual(actions, []string{"modify"}) {
			t.Fatalf("actions = %v, want [modify]", actions)
		}
	})
}

// Ports: Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeFailedCheckStringResolver, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeSuccessCheckStringResolver
// Verifies AuthorizationComponent works with custom resolvers that resolve string resource names.
func TestComponentStringResolver(t *testing.T) {
	ctx := context.Background()
	stringResolver := authorization.ResolverFunc(func(_ context.Context, res any) (authorization.Policy, error) {
		if name, ok := res.(string); ok && name == "ArticlesTable" {
			return &articlesTablePolicy{}, nil
		}
		return nil, &authorization.MissingPolicyError{Resource: res}
	})

	_, _, denyComp := newComponentFixture("index", map[string]any{"can_index": false}, stringResolver)
	var forbidden *authorization.ForbiddenError
	if err := denyComp.Authorize(ctx, "ArticlesTable"); !errors.As(err, &forbidden) {
		t.Fatalf("err = %v, want *ForbiddenError", err)
	}

	_, _, allowComp := newComponentFixture("index", map[string]any{"can_index": true}, stringResolver)
	if err := allowComp.Authorize(ctx, "ArticlesTable"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// Ports: Authorization/Controller/Component/AuthorizationComponentTest::testApplyScopeImplicitAction, Authorization/Controller/Component/AuthorizationComponentTest::testApplyScopeNoUser, Authorization/Controller/Component/AuthorizationComponentTest::testApplyScopeMappedAction, Authorization/Controller/Component/AuthorizationComponentTest::testApplyScopExplicitAction, Authorization/Controller/Component/AuthorizationComponentTest::testApplyScopeAdditionalArguments
// Verifies AuthorizationComponent.ApplyScope handles implicit, guest, mapped, explicit, and extra-argument scope calls.
func TestComponentApplyScope(t *testing.T) {
	ctx := context.Background()
	user := map[string]any{"id": 1, "role": "user"}

	t.Run("implicitAction", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", user, nil)
		q := &fakeQuery{repo: newArticlesTable()}
		got, err := comp.ApplyScope(ctx, q, "")
		if err != nil || got != q {
			t.Fatalf("got (%v, %v), want same query", got, err)
		}
		want := map[string]any{"user_id": 1}
		if len(q.whereCalls) != 1 || !reflect.DeepEqual(q.whereCalls[0], want) {
			t.Fatalf("whereCalls = %#v, want [%#v]", q.whereCalls, want)
		}
	})

	t.Run("noUser", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", nil, nil)
		q := &fakeQuery{repo: newArticlesTable()}
		got, err := comp.ApplyScope(ctx, q, "")
		if err != nil || got != q {
			t.Fatalf("got (%v, %v), want same query", got, err)
		}
		want := map[string]any{"visibility": "public"}
		if len(q.whereCalls) != 1 || !reflect.DeepEqual(q.whereCalls[0], want) {
			t.Fatalf("whereCalls = %#v, want [%#v]", q.whereCalls, want)
		}
	})

	t.Run("mappedAction", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", user, nil, authorization.ComponentConfig{
			ActionMap: map[string]string{"edit": "modify"},
		})
		q := &fakeQuery{repo: newArticlesTable()}
		got, err := comp.ApplyScope(ctx, q, "")
		if err != nil || got != q {
			t.Fatalf("got (%v, %v), want same query", got, err)
		}
		want := map[string]any{"identity_id": 1}
		if len(q.whereCalls) != 1 || !reflect.DeepEqual(q.whereCalls[0], want) {
			t.Fatalf("whereCalls = %#v, want [%#v]", q.whereCalls, want)
		}
	})

	t.Run("explicitAction", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", user, nil)
		q := &fakeQuery{repo: newArticlesTable()}
		got, err := comp.ApplyScope(ctx, q, "modify")
		if err != nil || got != q {
			t.Fatalf("got (%v, %v), want same query", got, err)
		}
		want := map[string]any{"identity_id": 1}
		if len(q.whereCalls) != 1 || !reflect.DeepEqual(q.whereCalls[0], want) {
			t.Fatalf("whereCalls = %#v, want [%#v]", q.whereCalls, want)
		}
	})

	t.Run("additionalArguments", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", user, nil)
		q := &fakeQuery{repo: newArticlesTable()}
		got, err := comp.ApplyScope(ctx, q, "additionalArguments", "first argument", false)
		if err != nil || got != q {
			t.Fatalf("got (%v, %v), want same query", got, err)
		}
		want := map[string]any{"identity_id": 1, "firstArg": "first argument", "secondArg": false}
		if len(q.whereCalls) != 1 || !reflect.DeepEqual(q.whereCalls[0], want) {
			t.Fatalf("whereCalls = %#v, want [%#v]", q.whereCalls, want)
		}
	})
}

// Ports: Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeModelSuccess, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeModelFailure, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeModelAllDisabled, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeModelActionEnabled, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeModelMapped
// Verifies AuthorizeAction checks the controller's model only for configured actions and respects ActionMap.
func TestComponentAuthorizeModelAction(t *testing.T) {
	ctx := context.Background()

	t.Run("defaultDisabledSucceeds", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", map[string]any{"can_edit": true}, nil)
		if err := comp.AuthorizeAction(ctx); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("failure", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", map[string]any{"can_edit": false}, nil, authorization.ComponentConfig{
			AuthorizeModel: []string{"edit"},
		})
		err := comp.AuthorizeAction(ctx)
		var forbidden *authorization.ForbiddenError
		if !errors.As(err, &forbidden) || forbidden.StatusCode() != http.StatusForbidden {
			t.Fatalf("err = %v, want 403 *ForbiddenError", err)
		}
		if !strings.Contains(err.Error(), "identity is not authorized to perform `edit` on `*authorization_test.articlesTable`") {
			t.Fatalf("unexpected message: %q", err.Error())
		}
	})

	t.Run("allDisabledDoesNotInvokePolicy", func(t *testing.T) {
		called := false
		pol := authorization.PolicyFunc(func(context.Context, authentication.Identity, string, any, ...any) (authorization.Result, error) {
			called = true
			return authorization.NewResult(true), nil
		})
		r := authorization.NewMapResolver()
		_ = r.Map(reflect.TypeFor[articlesTable](), pol)
		_, _, comp := newComponentFixture("edit", map[string]any{"can_edit": true}, r)
		if err := comp.AuthorizeAction(ctx); err != nil || called {
			t.Fatalf("err=%v, called=%v, want (nil, false)", err, called)
		}
	})

	t.Run("actionEnabled", func(t *testing.T) {
		_, _, comp := newComponentFixture("edit", map[string]any{"can_edit": true}, nil, authorization.ComponentConfig{
			AuthorizeModel: []string{"edit"},
		})
		if err := comp.AuthorizeAction(ctx); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("mapped", func(t *testing.T) {
		var actions []string
		pol := authorization.PolicyFunc(func(_ context.Context, _ authentication.Identity, action string, _ any, _ ...any) (authorization.Result, error) {
			actions = append(actions, action)
			return authorization.NewResult(action == "modify"), nil
		})
		r := authorization.NewMapResolver()
		_ = r.Map(reflect.TypeFor[articlesTable](), pol)
		_, _, comp := newComponentFixture("edit", map[string]any{"can_edit": true}, r, authorization.ComponentConfig{
			AuthorizeModel: []string{"edit"},
			ActionMap:      map[string]string{"edit": "modify"},
		})
		if err := comp.AuthorizeAction(ctx); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !reflect.DeepEqual(actions, []string{"modify"}) {
			t.Fatalf("actions = %v, want [modify]", actions)
		}
	})
}

// Ports: Authorization/Controller/Component/AuthorizationComponentTest::testImplementedEvents, Authorization/Controller/Component/AuthorizationComponentTest::testImplementedCustom
// Ensures AuthorizationComponent subscribes AuthorizeAction to Controller.startup by default or a custom configured event.
func TestComponentImplementedEvents(t *testing.T) {
	ctx := context.Background()

	_, svc1, comp1 := newComponentFixture("edit", map[string]any{"id": 1}, nil, authorization.ComponentConfig{
		SkipAuthorization: []string{"edit"},
	})
	bindings := comp1.ImplementedEvents()
	if len(bindings) != 1 || bindings[0].Name() != "Controller.startup" {
		t.Fatalf("bindings = %#v, want [Controller.startup]", bindings)
	}
	em := event.NewManager()
	em.Subscribe(comp1)
	if _, err := em.DispatchName(ctx, "Controller.startup"); err != nil {
		t.Fatalf("dispatch err = %v", err)
	}
	if !svc1.AuthorizationChecked() {
		t.Fatal("expected Controller.startup dispatch to execute AuthorizeAction")
	}

	_, _, comp2 := newComponentFixture("edit", map[string]any{"id": 1}, nil, authorization.ComponentConfig{
		AuthorizationEvent: "Controller.initialize",
	})
	custom := comp2.ImplementedEvents()
	if len(custom) != 1 || custom[0].Name() != "Controller.initialize" {
		t.Fatalf("custom bindings = %#v, want [Controller.initialize]", custom)
	}
}

// Ports: Authorization/Controller/Component/AuthorizationComponentTest::testSkipAuthorization, Authorization/Controller/Component/AuthorizationComponentTest::testSkipAuthorizationBadService, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeNotSkipped, Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeActionSkipped
// Verifies SkipAuthorization, automatic skip rules in AuthorizeAction, and error reporting when the service attribute is invalid.
func TestComponentSkipAndVerifyAuthorization(t *testing.T) {
	ctx := context.Background()

	t.Run("skipAuthorization", func(t *testing.T) {
		_, svc, comp := newComponentFixture("edit", map[string]any{"id": 1}, nil)
		if svc.AuthorizationChecked() {
			t.Fatal("expected AuthorizationChecked false initially")
		}
		if err := comp.VerifyAuthorization(); err == nil {
			t.Fatal("expected VerifyAuthorization to fail before skip/check")
		} else {
			var reqErr *authorization.AuthorizationRequiredError
			if !errors.As(err, &reqErr) {
				t.Fatalf("VerifyAuthorization err = %v, want *AuthorizationRequiredError", err)
			}
		}
		if err := comp.SkipAuthorization(); err != nil {
			t.Fatalf("SkipAuthorization err = %v", err)
		}
		if !svc.AuthorizationChecked() {
			t.Fatal("expected AuthorizationChecked true after SkipAuthorization")
		}
		if err := comp.VerifyAuthorization(); err != nil {
			t.Fatalf("VerifyAuthorization after skip err = %v", err)
		}
	})

	t.Run("badService", func(t *testing.T) {
		ctrl, _, comp := newComponentFixture("edit", map[string]any{"id": 1}, nil)
		ctrl.SetRequest(ctrl.Request().WithAttribute("authorization", "derp"))
		err := comp.SkipAuthorization()
		if !errors.Is(err, authorization.ErrMissingService) || !strings.Contains(err.Error(), "expected `authorization`") {
			t.Fatalf("err = %v, want ErrMissingService mentioning authorization", err)
		}
	})

	t.Run("notSkipped", func(t *testing.T) {
		_, svc, comp := newComponentFixture("edit", map[string]any{"id": 1}, nil)
		if err := comp.AuthorizeAction(ctx); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if svc.AuthorizationChecked() {
			t.Fatal("expected AuthorizationChecked false when action is not in SkipAuthorization")
		}
	})

	t.Run("actionSkipped", func(t *testing.T) {
		_, svc, comp := newComponentFixture("edit", map[string]any{"id": 1}, nil, authorization.ComponentConfig{
			SkipAuthorization: []string{"edit"},
		})
		if err := comp.AuthorizeAction(ctx); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !svc.AuthorizationChecked() {
			t.Fatal("expected AuthorizationChecked true when action is in SkipAuthorization")
		}
	})
}

// Ports: Authorization/Controller/Component/AuthorizationComponentTest::testCan, Authorization/Controller/Component/AuthorizationComponentTest::testCanWithoutUser, Authorization/Controller/Component/AuthorizationComponentTest::testCanWithResult
// Verifies AuthorizationComponent.Can and CanResult for authenticated users and guests.
func TestComponentCanAndCanResult(t *testing.T) {
	ctx := context.Background()

	_, _, comp := newComponentFixture("edit", map[string]any{"id": 1, "role": "user"}, nil)
	if ok, err := comp.Can(ctx, &article{UserID: 1}); err != nil || !ok {
		t.Fatalf("Can(implicit edit, owner) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := comp.Can(ctx, &article{UserID: 1}, "delete"); err != nil || !ok {
		t.Fatalf("Can(delete, owner) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := comp.Can(ctx, &article{UserID: 2}); err != nil || ok {
		t.Fatalf("Can(implicit edit, other) = (%v, %v), want (false, nil)", ok, err)
	}
	if ok, err := comp.Can(ctx, &article{UserID: 2}, "delete"); err != nil || ok {
		t.Fatalf("Can(delete, other) = (%v, %v), want (false, nil)", ok, err)
	}

	res, err := comp.CanResult(ctx, &article{UserID: 1}, "publish")
	if err != nil || !res.Status() {
		t.Fatalf("CanResult(publish) = (%v, %v), want (true, nil)", res.Status(), err)
	}

	_, _, guestComp := newComponentFixture("edit", nil, nil)
	if ok, err := guestComp.Can(ctx, &article{UserID: 1, Visibility: "public"}, "edit"); err != nil || ok {
		t.Fatalf("guest Can(edit) = (%v, %v), want (false, nil)", ok, err)
	}
	if ok, err := guestComp.Can(ctx, &article{UserID: 1, Visibility: "public"}, "view"); err != nil || !ok {
		t.Fatalf("guest Can(view) = (%v, %v), want (true, nil)", ok, err)
	}
}

// Ports: Authorization/Controller/Component/AuthorizationComponentTest::testAuthorizeModel, Authorization/Controller/Component/AuthorizationComponentTest::testMapAction, Authorization/Controller/Component/AuthorizationComponentTest::testMapActions
// Verifies AuthorizationComponent fluent helpers append AuthorizeModel actions and merge or overwrite ActionMap entries.
func TestComponentConfigHelpers(t *testing.T) {
	_, _, comp := newComponentFixture("edit", map[string]any{"id": 1}, nil)

	comp.AuthorizeModel("foo", "bar")
	if !reflect.DeepEqual(comp.AuthorizedModels(), []string{"foo", "bar"}) {
		t.Fatalf("AuthorizedModels = %v, want [foo bar]", comp.AuthorizedModels())
	}
	comp.AuthorizeModel("baz")
	if !reflect.DeepEqual(comp.AuthorizedModels(), []string{"foo", "bar", "baz"}) {
		t.Fatalf("AuthorizedModels = %v, want [foo bar baz]", comp.AuthorizedModels())
	}

	comp.MapAction("foo", "bar")
	if !reflect.DeepEqual(comp.ActionMap(), map[string]string{"foo": "bar"}) {
		t.Fatalf("ActionMap = %v, want {foo:bar}", comp.ActionMap())
	}
	comp.MapAction("bar", "baz")
	if !reflect.DeepEqual(comp.ActionMap(), map[string]string{"foo": "bar", "bar": "baz"}) {
		t.Fatalf("ActionMap = %v, want {foo:bar, bar:baz}", comp.ActionMap())
	}

	_, _, comp2 := newComponentFixture("edit", map[string]any{"id": 1}, nil)
	comp2.MapActions(map[string]string{"foo": "bar"})
	if !reflect.DeepEqual(comp2.ActionMap(), map[string]string{"foo": "bar"}) {
		t.Fatalf("ActionMap = %v", comp2.ActionMap())
	}
	comp2.MapActions(map[string]string{"bar": "baz"})
	if !reflect.DeepEqual(comp2.ActionMap(), map[string]string{"foo": "bar", "bar": "baz"}) {
		t.Fatalf("ActionMap = %v", comp2.ActionMap())
	}
	comp2.MapActions(map[string]string{"foo": "baz"}, true)
	if !reflect.DeepEqual(comp2.ActionMap(), map[string]string{"foo": "baz"}) {
		t.Fatalf("ActionMap overwrite = %v, want {foo:baz}", comp2.ActionMap())
	}
}
