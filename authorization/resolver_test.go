package authorization_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: Authorization/Policy/Exception/MissingPolicyExceptionTest::testConstructQueryInstance, Authorization/Policy/Exception/MissingPolicyExceptionTest::testConstructAnotherInstance
// Ensures MissingPolicyError reports the missing resource and adds a repository hint when given a Query.
func TestMissingPolicyErrorMessages(t *testing.T) {
	queryErr := &authorization.MissingPolicyError{Resource: &fakeQuery{repo: newArticlesTable()}}
	msg := queryErr.Error()
	if !strings.Contains(msg, "This resource looks like a `Query`") || !strings.Contains(msg, "`Articles`") {
		t.Fatalf("query MissingPolicyError = %q, want query hint mentioning Articles", msg)
	}

	type otherResource struct{}
	plainErr := &authorization.MissingPolicyError{Resource: &otherResource{}}
	plainMsg := plainErr.Error()
	if !strings.Contains(plainMsg, "policy for `*authorization_test.otherResource` has not been defined") {
		t.Fatalf("plain MissingPolicyError = %q", plainMsg)
	}
	if strings.Contains(plainMsg, "Query") {
		t.Fatalf("plain MissingPolicyError unexpectedly mentions Query: %q", plainMsg)
	}
}

// Ports: Authorization/Policy/MapResolverTest::testGetPolicyClassName, Authorization/Policy/MapResolverTest::testGetPolicyObject, Authorization/Policy/MapResolverTest::testGetPolicyCallable, Authorization/Policy/MapResolverTest::testGetPolicyClassNameAsResource
// Verifies MapResolver resolves policies mapped by class type, instance, and factory callback for both instances and type tokens.
func TestMapResolverLookupVariants(t *testing.T) {
	ctx := context.Background()

	t.Run("className", func(t *testing.T) {
		r := authorization.NewMapResolver()
		if err := r.MapClass(reflect.TypeFor[article](), reflect.TypeFor[articlePolicy](), nil); err != nil {
			t.Fatal(err)
		}
		p, err := r.GetPolicy(ctx, &article{})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := p.(*articlePolicy); !ok {
			t.Fatalf("got %T, want *articlePolicy", p)
		}
		// Class token as resource.
		p2, err := r.GetPolicy(ctx, reflect.TypeFor[article]())
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := p2.(*articlePolicy); !ok {
			t.Fatalf("got %T, want *articlePolicy", p2)
		}
	})

	t.Run("object", func(t *testing.T) {
		r := authorization.NewMapResolver()
		want := &articlePolicy{}
		if err := r.Map(reflect.TypeFor[article](), want); err != nil {
			t.Fatal(err)
		}
		got, err := r.GetPolicy(ctx, &article{})
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("got %p, want exact instance %p", got, want)
		}
	})

	t.Run("callable", func(t *testing.T) {
		r := authorization.NewMapResolver()
		want := &articlePolicy{}
		res := &article{ID: 42}
		if err := r.MapFactory(reflect.TypeFor[article](), func(_ context.Context, arg any, resv *authorization.MapResolver) (authorization.Policy, error) {
			if arg != res {
				t.Errorf("factory resource = %v, want %v", arg, res)
			}
			if resv != r {
				t.Errorf("factory resolver = %p, want %p", resv, r)
			}
			return want, nil
		}); err != nil {
			t.Fatal(err)
		}
		got, err := r.GetPolicy(ctx, res)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("got %p, want %p", got, want)
		}
	})
}

// Ports: Authorization/Policy/MapResolverTest::testMapMissingResource, Authorization/Policy/MapResolverTest::testMapMissingPolicy, Authorization/Policy/MapResolverTest::testGetPolicyPrimitive, Authorization/Policy/MapResolverTest::testGetPolicyUnregisteredClassString, Authorization/Policy/MapResolverTest::testGetPolicyMissing
// Verifies MapResolver rejects invalid mappings or primitive lookups and returns MissingPolicyError for unregistered types or instances.
func TestMapResolverErrors(t *testing.T) {
	ctx := context.Background()
	r := authorization.NewMapResolver()

	if err := r.Map(nil, &articlePolicy{}); err == nil {
		t.Fatal("expected error when mapping nil resource type")
	}
	if err := r.Map(reflect.TypeFor[string](), &articlePolicy{}); err == nil {
		t.Fatal("expected error when mapping primitive resource type")
	}
	if err := r.Map(reflect.TypeFor[article](), nil); err == nil {
		t.Fatal("expected error when mapping nil policy")
	}
	if err := r.MapClass(reflect.TypeFor[article](), reflect.TypeFor[testService](), nil); err == nil {
		t.Fatal("expected error when mapping non-Policy class")
	}

	if _, err := r.GetPolicy(ctx, "Foo"); err == nil {
		t.Fatal("expected error for primitive resource")
	} else {
		var missing *authorization.MissingPolicyError
		if errors.As(err, &missing) {
			t.Fatalf("primitive lookup returned MissingPolicyError, want invalid-resource error: %v", err)
		}
	}

	for _, res := range []any{reflect.TypeFor[article](), &article{}} {
		_, err := r.GetPolicy(ctx, res)
		var missing *authorization.MissingPolicyError
		if !errors.As(err, &missing) {
			t.Fatalf("GetPolicy(%T) err = %v, want *MissingPolicyError", res, err)
		}
	}
}

// Ports: Authorization/Policy/MapResolverTest::testGetPolicyViaDIC
// Ensures MapResolver.MapClass resolves a registered policy through a core.Container with injected dependencies.
func TestMapResolverViaDIC(t *testing.T) {
	ctx := context.Background()
	c := core.NewContainer(core.NewConfigure())
	c.Add("testService", &testService{allow: true})

	polType := reflect.TypeFor[articlePolicy]()
	policyID := polType.PkgPath() + "." + polType.Name()
	c.Add(policyID, func(ctx context.Context, c *core.Container) (any, error) {
		svc, err := core.Service[*testService](ctx, c, "testService")
		if err != nil {
			return nil, err
		}
		return &articlePolicy{service: svc}, nil
	})

	r := authorization.NewMapResolver()
	if err := r.MapClass(reflect.TypeFor[article](), polType, c); err != nil {
		t.Fatal(err)
	}
	pol, err := r.GetPolicy(ctx, &article{})
	if err != nil {
		t.Fatalf("GetPolicy err = %v", err)
	}
	ap, ok := pol.(*articlePolicy)
	if !ok || ap.service == nil || !ap.service.allow {
		t.Fatalf("got %#v, want *articlePolicy with injected testService", pol)
	}
	res, err := ap.Can(ctx, nil, "withInjectedService", &article{})
	if err != nil || !res.Status() {
		t.Fatalf("Can(withInjectedService) = (%v, %v), want (true, nil)", res.Status(), err)
	}
}

// Ports: Authorization/Policy/OrmResolverTest::testGetPolicyUnknownObject, Authorization/Policy/OrmResolverTest::testGetPolicyUnknownEntity, Authorization/Policy/OrmResolverTest::testGetPolicyUnknownTable, Authorization/Policy/OrmResolverTest::testGetPolicyFromUnrelatedClassString, Authorization/Policy/OrmResolverTest::testGetPolicyFromEntityNamespacedNonEntityClassString, Authorization/Policy/OrmResolverTest::testGetPolicyFromNonClassString
// Ensures OrmResolver returns MissingPolicyError for unknown objects, entities, tables, non-entity types, and plain strings.
func TestOrmResolverMissingAndUnrelated(t *testing.T) {
	ctx := context.Background()
	r := newDefaultOrmResolver()

	cases := []struct {
		name     string
		resource any
	}{
		{name: "unknownObject", resource: struct{}{}},
		{name: "unknownEntity", resource: &orm.Entity{}},
		{name: "unknownTable", resource: &unknownRepo{}},
		{name: "unrelatedClass", resource: reflect.TypeFor[testService]()},
		{name: "nonEntityWithMatchingPolicyName", resource: reflect.TypeFor[fakeEntity]()},
		{name: "nonClassString", resource: "NotAClassName"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := r.GetPolicy(ctx, tc.resource)
			var missing *authorization.MissingPolicyError
			if !errors.As(err, &missing) {
				t.Fatalf("GetPolicy(%s) err = %v, want *MissingPolicyError", tc.name, err)
			}
		})
	}
}

// Ports: Authorization/Policy/OrmResolverTest::testGetPolicyDefinedEntity, Authorization/Policy/OrmResolverTest::testGetPolicyDefinedSubDirEntity, Authorization/Policy/OrmResolverTest::testGetPolicyDefinedTable, Authorization/Policy/OrmResolverTest::testGetPolicyDefinedSubDirTable, Authorization/Policy/OrmResolverTest::testGetPolicyQueryForDefinedTable
// Verifies OrmResolver resolves policies for app entities, subdirectory entities, tables, subdirectory tables, and queries.
func TestOrmResolverAppEntitiesTablesAndQueries(t *testing.T) {
	ctx := context.Background()
	r := newDefaultOrmResolver()

	p, err := r.GetPolicy(ctx, &article{})
	if err != nil {
		t.Fatalf("entity err = %v", err)
	}
	if _, ok := p.(*articlePolicy); !ok {
		t.Fatalf("entity policy = %T, want *articlePolicy", p)
	}

	p, err = r.GetPolicy(ctx, &subDirWidget{})
	if err != nil {
		t.Fatalf("subDir entity err = %v", err)
	}
	if _, ok := p.(*subDirWidgetPolicy); !ok {
		t.Fatalf("subDir entity policy = %T, want *subDirWidgetPolicy", p)
	}

	articles := newArticlesTable()
	p, err = r.GetPolicy(ctx, articles)
	if err != nil {
		t.Fatalf("table err = %v", err)
	}
	if _, ok := p.(*articlesTablePolicy); !ok {
		t.Fatalf("table policy = %T, want *articlesTablePolicy", p)
	}

	widgets := newSubDirWidgetsTable()
	p, err = r.GetPolicy(ctx, widgets)
	if err != nil {
		t.Fatalf("subDir table err = %v", err)
	}
	if _, ok := p.(*subDirWidgetsTablePolicy); !ok {
		t.Fatalf("subDir table policy = %T, want *subDirWidgetsTablePolicy", p)
	}

	// Real orm.Table.Find() query delegates through Repository().
	p, err = r.GetPolicy(ctx, articles.Find())
	if err != nil {
		t.Fatalf("query err = %v", err)
	}
	if _, ok := p.(*articlesTablePolicy); !ok {
		t.Fatalf("query policy = %T, want *articlesTablePolicy", p)
	}

	// Query with no repository returns ErrMissingQueryRepository.
	if _, err := r.GetPolicy(ctx, &fakeQuery{repo: nil}); !errors.Is(err, authorization.ErrMissingQueryRepository) {
		t.Fatalf("nil-repo query err = %v, want ErrMissingQueryRepository", err)
	}
}

// Ports: Authorization/Policy/OrmResolverTest::testGetPolicyDefinedPluginEntity, Authorization/Policy/OrmResolverTest::testGetPolicyDefinedPluginEntityAppOveride, Authorization/Policy/OrmResolverTest::testGetPolicyDefinedPluginEntityPluginOveride
// Verifies OrmResolver resolves plugin entities, prioritizing application overrides and configured plugin namespace overrides.
func TestOrmResolverPluginAndOverrides(t *testing.T) {
	ctx := context.Background()

	// Default plugin policy and app override for plugin entity.
	r := newDefaultOrmResolver()
	p, err := r.GetPolicy(ctx, &pluginTag{})
	if err != nil {
		t.Fatalf("plugin entity err = %v", err)
	}
	if _, ok := p.(*pluginTagPolicy); !ok {
		t.Fatalf("got %T, want *pluginTagPolicy", p)
	}

	p, err = r.GetPolicy(ctx, &pluginBookmark{})
	if err != nil {
		t.Fatalf("plugin app override err = %v", err)
	}
	if _, ok := p.(*appBookmarkOverridePolicy); !ok {
		t.Fatalf("got %T, want *appBookmarkOverridePolicy", p)
	}

	// Plugin namespace override redirects TestPlugin -> OverridePlugin.
	ov := authorization.NewOrmResolver(authorization.OrmResolverConfig{
		AppNamespace: "TestApp",
		Overrides:    map[string]string{"TestPlugin": "OverridePlugin"},
	})
	_ = ov.RegisterPolicyClass("TestPlugin", "Tag", reflect.TypeFor[pluginTagPolicy]())
	_ = ov.RegisterPolicyClass("OverridePlugin", "Tag", reflect.TypeFor[overridePluginTagPolicy]())

	p, err = ov.GetPolicy(ctx, &pluginTag{})
	if err != nil {
		t.Fatalf("plugin override err = %v", err)
	}
	if _, ok := p.(*overridePluginTagPolicy); !ok {
		t.Fatalf("got %T, want *overridePluginTagPolicy", p)
	}
}

// Ports: Authorization/Policy/OrmResolverTest::testGetPolicyFromEntityClassString, Authorization/Policy/OrmResolverTest::testGetPolicyFromTableClassString, Authorization/Policy/OrmResolverTest::testGetPolicyViaDIC
// Verifies OrmResolver resolves policies from entity and table type tokens and resolves dependencies through core.Container.
func TestOrmResolverTypeTokensAndDIC(t *testing.T) {
	ctx := context.Background()
	r := newDefaultOrmResolver()

	p, err := r.GetPolicy(ctx, reflect.TypeFor[article]())
	if err != nil {
		t.Fatalf("entity type token err = %v", err)
	}
	if _, ok := p.(*articlePolicy); !ok {
		t.Fatalf("got %T, want *articlePolicy", p)
	}

	p, err = r.GetPolicy(ctx, reflect.TypeFor[articlesTable]())
	if err != nil {
		t.Fatalf("table type token err = %v", err)
	}
	if _, ok := p.(*articlesTablePolicy); !ok {
		t.Fatalf("got %T, want *articlesTablePolicy", p)
	}

	// DI container resolution.
	c := core.NewContainer(core.NewConfigure())
	c.Add("testService", &testService{allow: true})
	polType := reflect.TypeFor[articlePolicy]()
	policyID := polType.PkgPath() + "." + polType.Name()
	c.Add(policyID, func(ctx context.Context, c *core.Container) (any, error) {
		svc, err := core.Service[*testService](ctx, c, "testService")
		if err != nil {
			return nil, err
		}
		return &articlePolicy{service: svc}, nil
	})

	dicResolver := authorization.NewOrmResolver(authorization.OrmResolverConfig{
		AppNamespace: "TestApp",
		Container:    c,
	})
	_ = dicResolver.RegisterPolicyClass("TestApp", "Article", polType)
	_ = dicResolver.RegisterEntityName(reflect.TypeFor[article](), "TestApp", "Article")

	p, err = dicResolver.GetPolicy(ctx, &article{})
	if err != nil {
		t.Fatalf("DIC GetPolicy err = %v", err)
	}
	ap, ok := p.(*articlePolicy)
	if !ok || ap.service == nil || !ap.service.allow {
		t.Fatalf("got %#v, want *articlePolicy with injected testService", p)
	}
}

// Ports: Authorization/Policy/ResolverCollectionTest::testEmptyCollection, Authorization/Policy/ResolverCollectionTest::testMissingPolicy, Authorization/Policy/ResolverCollectionTest::testGetPolicy
// Ensures ResolverCollection returns MissingPolicyError when empty or unmatched and falls through to the first matching resolver.
func TestResolverCollection(t *testing.T) {
	ctx := context.Background()

	empty := authorization.NewResolverCollection()
	if _, err := empty.GetPolicy(ctx, &article{}); err == nil {
		t.Fatal("expected MissingPolicyError from empty collection")
	} else {
		var missing *authorization.MissingPolicyError
		if !errors.As(err, &missing) {
			t.Fatalf("empty err = %v, want *MissingPolicyError", err)
		}
	}

	called := 0
	missResolver := authorization.ResolverFunc(func(_ context.Context, res any) (authorization.Policy, error) {
		called++
		return nil, &authorization.MissingPolicyError{Resource: res}
	})
	colMissing := authorization.NewResolverCollection(missResolver)
	if _, err := colMissing.GetPolicy(ctx, &article{}); err == nil {
		t.Fatal("expected MissingPolicyError when member resolver misses")
	} else {
		var missing *authorization.MissingPolicyError
		if !errors.As(err, &missing) || called != 1 {
			t.Fatalf("err = %v (called=%d), want *MissingPolicyError (1)", err, called)
		}
	}

	want := &articlePolicy{}
	r2 := authorization.NewMapResolver()
	_ = r2.Map(reflect.TypeFor[article](), want)
	col := authorization.NewResolverCollection(authorization.NewMapResolver(), r2)
	got, err := col.GetPolicy(ctx, &article{})
	if err != nil || got != want {
		t.Fatalf("GetPolicy = (%v, %v), want (%p, nil)", got, err, want)
	}
}
