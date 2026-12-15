package core

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

// person is the stdClass with a name that TestApp's providers define.
type person struct{ Name string }

// personServiceProvider is TestApp\ServiceProvider\PersonServiceProvider:
// "boot" comes from its bootstrap hook, "sally" from its services.
type personServiceProvider struct{ services int }

func (*personServiceProvider) Provides() []string { return []string{"boot", "sally"} }

func (*personServiceProvider) Bootstrap(_ context.Context, c *Container) error {
	c.Add("boot", &person{Name: "boot"})
	return nil
}

func (p *personServiceProvider) Services(_ context.Context, c *Container) error {
	p.services++
	c.Add("sally", &person{Name: "sally"})
	return nil
}

// emptyServiceProvider is TestApp's EmptyServiceProvider.
type emptyServiceProvider struct{}

func (emptyServiceProvider) Provides() []string                         { return nil }
func (emptyServiceProvider) Services(context.Context, *Container) error { return nil }

// Ports: Core/ServiceProviderTest::testBootstrapHook
//
// A provider's bootstrap hook runs when it is added, so what it defines
// is there before any of its services are asked for.
func TestServiceProviderBootstrapHook(t *testing.T) {
	ctx := context.Background()
	c := NewContainer(NewConfigure())
	p := &personServiceProvider{}
	if err := c.AddServiceProvider(ctx, p); err != nil {
		t.Fatal(err)
	}
	if !c.HasDefinition("boot") {
		t.Fatal("bootstrap should have defined boot")
	}
	if p.services != 0 {
		t.Fatal("services should wait until a service is asked for")
	}
	got, err := Service[*person](ctx, c, "boot")
	if err != nil || got.Name != "boot" {
		t.Fatalf("boot = %v, %v", got, err)
	}
}

// Ports: Core/ServiceProviderTest::testServicesHook
//
// Services are registered lazily, once, on the first Get of an id the
// provider names.
func TestServiceProviderServicesHook(t *testing.T) {
	ctx := context.Background()
	c := NewContainer(NewConfigure())
	p := &personServiceProvider{}
	if err := c.AddServiceProvider(ctx, p); err != nil {
		t.Fatal(err)
	}
	if !c.Has("sally") {
		t.Fatal("container should have sally")
	}
	for range 2 {
		got, err := Service[*person](ctx, c, "sally")
		if err != nil || got.Name != "sally" {
			t.Fatalf("sally = %v, %v", got, err)
		}
	}
	if p.services != 1 {
		t.Fatalf("Services ran %d times, want 1", p.services)
	}
	// Adding the same provider again changes nothing.
	if err := c.AddServiceProvider(ctx, p); err != nil {
		t.Fatal(err)
	}
	if len(c.providers) != 1 {
		t.Fatalf("providers = %d, want 1", len(c.providers))
	}
}

// Ports: Core/ServiceProviderTest::testEmptyProvides
//
// A provider that names no services could never be registered; CakePHP
// throws a LogicException, gocake refuses it when it is added.
func TestServiceProviderEmptyProvides(t *testing.T) {
	c := NewContainer(NewConfigure())
	err := c.AddServiceProvider(context.Background(), emptyServiceProvider{})
	if !errors.Is(err, ErrContainer) {
		t.Fatalf("err = %v, want ErrContainer", err)
	}
}

// Ports: Core/ServiceConfigTest::testGet
//
// Services read settings through ServiceConfig, with a default for a
// missing path.
func TestServiceConfigGet(t *testing.T) {
	cfg := NewConfigure()
	mustWrite(t, cfg, "first", "first-val")
	mustWrite(t, cfg, "nested.path", "nested-val")
	s := NewServiceConfig(cfg)
	if got := s.Get("first", nil); got != "first-val" {
		t.Errorf("first = %v", got)
	}
	if got := s.Get("nested.path", nil); got != "nested-val" {
		t.Errorf("nested.path = %v", got)
	}
	if got := s.Get("nope", nil); got != nil {
		t.Errorf("nope = %v", got)
	}
	if got := s.Get("nested.nope", "default"); got != "default" {
		t.Errorf("nested.nope = %v", got)
	}
}

// Ports: Core/ServiceConfigTest::testHas
//
// Has follows Configure.Check: a key set to nil does not count.
func TestServiceConfigHas(t *testing.T) {
	cfg := NewConfigure()
	mustWrite(t, cfg, "first", "first-val")
	mustWrite(t, cfg, "nested.path", "nested-val")
	mustWrite(t, cfg, "nullval", nil)
	s := NewServiceConfig(cfg)
	for path, want := range map[string]bool{"nope": false, "first": true, "nested.path": true, "nullval": false} {
		if got := s.Has(path); got != want {
			t.Errorf("Has(%q) = %v, want %v", path, got, want)
		}
	}
}

// fakeClient is the test's FakeClient, whose constructor takes the API
// key through #[Configure('Star.apiKey')].
type fakeClient struct {
	APIKey string `configure:"Star.apiKey"`
}

// Ports: Core/Attribute/ConfigureTest::testValidConfig
//
// A service gets a setting injected without reading Configure itself.
func TestAutowireConfigure(t *testing.T) {
	cfg := NewConfigure()
	mustWrite(t, cfg, "Star.apiKey", "987654321")
	client, err := Autowire[fakeClient](context.Background(), NewContainer(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if client.APIKey != "987654321" {
		t.Fatalf("APIKey = %q", client.APIKey)
	}
}

// Ports: Core/Attribute/ConfigureTest::testMissingConfig
//
// A missing setting for a field that cannot be nil is an error, as PHP
// raises a TypeError passing null to a string parameter.
func TestAutowireConfigureMissing(t *testing.T) {
	_, err := Autowire[fakeClient](context.Background(), NewContainer(NewConfigure()))
	if !errors.Is(err, ErrContainer) {
		t.Fatalf("err = %v, want ErrContainer", err)
	}
}

// Autowire also injects services and rejects values of the wrong type.
func TestAutowireServices(t *testing.T) {
	ctx := context.Background()
	cfg := NewConfigure()
	mustWrite(t, cfg, "Star.port", 8080)
	c := NewContainer(cfg)
	c.Add("sally", &person{Name: "sally"})
	type consumer struct {
		Person *person `service:"sally"`
		Port   int     `configure:"Star.port"`
		Opt    *person `configure:"Star.none"`
		Plain  string
	}
	got, err := Autowire[consumer](ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if got.Person.Name != "sally" || got.Port != 8080 || got.Opt != nil {
		t.Fatalf("got %+v", got)
	}
	type wrong struct {
		Port string `configure:"Star.port"`
	}
	if _, err := Autowire[wrong](ctx, c); !errors.Is(err, ErrContainer) {
		t.Fatalf("wrong type: err = %v", err)
	}
	type missing struct {
		P *person `service:"nobody"`
	}
	if _, err := Autowire[missing](ctx, c); !errors.Is(err, ErrServiceNotFound) {
		t.Fatalf("missing service: err = %v", err)
	}
	if _, err := Autowire[int](ctx, c); !errors.Is(err, ErrContainer) {
		t.Fatalf("not a struct: err = %v", err)
	}
}

// Factories build a new service on every Get unless shared; GetNew always
// builds; values are returned as they are.
func TestContainerSharedAndNew(t *testing.T) {
	ctx := context.Background()
	c := NewContainer(NewConfigure())
	n := 0
	build := func(context.Context, *Container) (any, error) { n++; return &person{Name: "p"}, nil }
	c.Add("fresh", build)
	c.AddShared("one", build)
	a, _ := c.Get(ctx, "fresh")
	b, _ := c.Get(ctx, "fresh")
	if a == b {
		t.Error("an unshared factory should build each time")
	}
	x, _ := c.Get(ctx, "one")
	y, _ := c.Get(ctx, "one")
	z, _ := c.GetNew(ctx, "one")
	if x != y || x == z {
		t.Error("a shared service is built once; GetNew builds anew")
	}
	if n != 4 {
		t.Errorf("factory ran %d times, want 4", n)
	}
	v := &person{Name: "v"}
	c.Add("value", v)
	if got, _ := c.Get(ctx, "value"); got != v {
		t.Error("a value is returned as it is")
	}
	c.DefaultToShared(true)
	if !c.Add("later", build).IsShared() {
		t.Error("DefaultToShared should make Add share")
	}
}

// Tags group services; Get of a tag returns them in definition order.
func TestContainerTags(t *testing.T) {
	ctx := context.Background()
	c := NewContainer(NewConfigure())
	c.Add("b", "B").AddTag("letters")
	c.Add("a", "A").AddTag("letters").AddTag("letters")
	c.Add("n", 1)
	if !c.Has("letters") {
		t.Fatal("Has should see a tag")
	}
	got, err := c.Get(ctx, "letters")
	if err != nil || !slices.Equal(got.([]any), []any{"B", "A"}) {
		t.Fatalf("letters = %v, %v", got, err)
	}
	d, _ := c.Extend(ctx, "a")
	if !slices.Equal(d.Tags(), []string{"letters"}) {
		t.Fatalf("tags = %v", d.Tags())
	}
}

type mapSource map[string]any

func (m mapSource) Has(id string) bool { _, ok := m[id]; return ok }
func (m mapSource) Get(_ context.Context, id string) (any, error) {
	return m[id], nil
}

// Ids the container does not know are asked of its delegates in order;
// otherwise Get fails with ErrServiceNotFound.
func TestContainerDelegatesAndNotFound(t *testing.T) {
	ctx := context.Background()
	c := NewContainer(NewConfigure())
	c.Delegate(mapSource{"x": 1}).Delegate(mapSource{"x": 2, "y": 3})
	if v, _ := c.Get(ctx, "x"); v != 1 {
		t.Errorf("x = %v", v)
	}
	if v, _ := c.Get(ctx, "y"); v != 3 {
		t.Errorf("y = %v", v)
	}
	if c.Has("z") {
		t.Error("Has(z)")
	}
	if _, err := c.Get(ctx, "z"); !errors.Is(err, ErrServiceNotFound) {
		t.Errorf("err = %v", err)
	}
	if _, err := c.Extend(ctx, "x"); !errors.Is(err, ErrServiceNotFound) {
		t.Errorf("extend of a delegate's id: err = %v", err)
	}
}

// Extend registers the provider of an id and returns its definition to
// change.
func TestContainerExtend(t *testing.T) {
	ctx := context.Background()
	c := NewContainer(NewConfigure())
	if err := c.AddServiceProvider(ctx, &personServiceProvider{}); err != nil {
		t.Fatal(err)
	}
	d, err := c.Extend(ctx, "sally")
	if err != nil {
		t.Fatal(err)
	}
	d.SetConcrete(&person{Name: "sal"})
	got, _ := Service[*person](ctx, c, "sally")
	if got.Name != "sal" {
		t.Fatalf("sally = %v", got)
	}
	if _, err := Service[string](ctx, c, "sally"); !errors.Is(err, ErrContainer) {
		t.Fatalf("wrong type: err = %v", err)
	}
}

type liarProvider struct{ err error }

func (liarProvider) Provides() []string                           { return []string{"promised"} }
func (p liarProvider) Services(context.Context, *Container) error { return p.err }

// A provider that does not define what it promised, or fails, is an error.
func TestContainerProviderErrors(t *testing.T) {
	ctx := context.Background()
	c := NewContainer(NewConfigure())
	if err := c.AddServiceProvider(ctx, liarProvider{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "promised"); !errors.Is(err, ErrContainer) {
		t.Fatalf("liar: err = %v", err)
	}
	boom := errors.New("boom")
	c = NewContainer(NewConfigure())
	if err := c.AddServiceProvider(ctx, liarProvider{err: boom}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := c.Get(ctx, "promised"); !errors.Is(err, boom) {
			t.Fatalf("failing provider: err = %v", err)
		}
	}
}

// A service that needs itself, directly or not, is an error instead of
// endless recursion.
func TestContainerCircular(t *testing.T) {
	ctx := context.Background()
	c := NewContainer(NewConfigure())
	c.Add("a", func(ctx context.Context, c *Container) (any, error) { return c.Get(ctx, "b") })
	c.Add("b", func(ctx context.Context, c *Container) (any, error) { return c.Get(ctx, "a") })
	if _, err := c.Get(ctx, "a"); !errors.Is(err, ErrCircularService) {
		t.Fatalf("err = %v", err)
	}
	// The same service twice in one factory is not a cycle.
	c.Add("leaf", 1)
	c.Add("pair", func(ctx context.Context, c *Container) (any, error) {
		x, err := c.Get(ctx, "leaf")
		if err != nil {
			return nil, err
		}
		y, err := c.Get(ctx, "leaf")
		return []any{x, y}, err
	})
	if _, err := c.Get(ctx, "pair"); err != nil {
		t.Fatal(err)
	}
}

// selfProvider's Services resolves a service it defines itself, and one
// from another provider, while being registered.
type selfProvider struct{}

func (selfProvider) Provides() []string { return []string{"self", "uses"} }
func (selfProvider) Services(ctx context.Context, c *Container) error {
	c.Add("self", "S")
	if _, err := c.Get(ctx, "self"); err != nil {
		return err
	}
	if _, err := c.Get(ctx, "sally"); err != nil {
		return err
	}
	c.Add("uses", "U")
	return nil
}

// Providers registering concurrently, and resolving services while they
// register, neither deadlock nor register twice.
func TestContainerConcurrentProviders(t *testing.T) {
	ctx := context.Background()
	c := NewContainer(NewConfigure())
	p := &personServiceProvider{}
	if err := c.AddServiceProvider(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := c.AddServiceProvider(ctx, selfProvider{}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := range 20 {
		wg.Go(func() {
			id := []string{"uses", "sally"}[i%2]
			if _, err := c.Get(ctx, id); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if p.services != 1 {
		t.Fatalf("Services ran %d times", p.services)
	}
}

func TestContainerDefinitionIDsAndLookup(t *testing.T) {
	c := NewContainer(NewConfigure())
	c.Add("zeta", 1)
	c.Add("alpha", 2)

	ids := c.DefinitionIDs()
	if !slices.Equal(ids, []string{"alpha", "zeta"}) {
		t.Fatalf("DefinitionIDs = %v, want [alpha zeta]", ids)
	}
	def, ok := c.Definition("alpha")
	if !ok || def.Concrete() != 2 {
		t.Fatalf("Definition(alpha) = (%v, %v)", def, ok)
	}
	if _, ok := c.Definition("missing"); ok {
		t.Fatal("expected missing definition to return false")
	}
}

type pricer interface {
	Price(base int) int
}

type basePricer struct {
	id int
}

func (basePricer) Price(base int) int { return base }

type wrapPricer struct {
	inner pricer
	fn    func(int) int
}

func (w wrapPricer) Price(base int) int { return w.fn(w.inner.Price(base)) }

type lazyPricerProvider struct {
	calls int
}

func (*lazyPricerProvider) Provides() []string { return []string{"pricer"} }
func (p *lazyPricerProvider) Services(_ context.Context, c *Container) error {
	p.calls++
	ProvideShared(c, "pricer", func(context.Context, *Container) (pricer, error) {
		return basePricer{id: p.calls}, nil
	})
	return nil
}

func TestContainerProvideAndDecorate(t *testing.T) {
	ctx := context.Background()

	t.Run("single decoration and lazy provider", func(t *testing.T) {
		c := NewContainer(NewConfigure())
		prov := &lazyPricerProvider{}
		if err := c.AddServiceProvider(ctx, prov); err != nil {
			t.Fatal(err)
		}
		if err := Decorate(ctx, c, "pricer", func(_ context.Context, _ *Container, inner pricer) (pricer, error) {
			return wrapPricer{inner: inner, fn: func(v int) int { return v + 10 }}, nil
		}); err != nil {
			t.Fatalf("Decorate: %v", err)
		}
		if prov.calls != 1 {
			t.Fatalf("provider calls = %d, want 1", prov.calls)
		}
		svc, err := Service[pricer](ctx, c, "pricer")
		if err != nil {
			t.Fatalf("Service: %v", err)
		}
		if got := svc.Price(100); got != 110 {
			t.Fatalf("Price(100) = %d, want 110", got)
		}
	})

	t.Run("chained multi-plugin decoration order", func(t *testing.T) {
		c := NewContainer(NewConfigure())
		ProvideShared(c, "pricer", func(context.Context, *Container) (pricer, error) {
			return basePricer{}, nil
		})
		// Plugin A multiplies by 2; Plugin B adds 5.
		// Outer-most (B) runs around A around base: base(10)=10 -> A(10)=20 -> B(20)=25.
		if err := Decorate(ctx, c, "pricer", func(_ context.Context, _ *Container, inner pricer) (pricer, error) {
			return wrapPricer{inner: inner, fn: func(v int) int { return v * 2 }}, nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := Decorate(ctx, c, "pricer", func(_ context.Context, _ *Container, inner pricer) (pricer, error) {
			return wrapPricer{inner: inner, fn: func(v int) int { return v + 5 }}, nil
		}); err != nil {
			t.Fatal(err)
		}
		svc, err := Service[pricer](ctx, c, "pricer")
		if err != nil {
			t.Fatal(err)
		}
		if got := svc.Price(10); got != 25 {
			t.Fatalf("chained Price(10) = %d, want 25", got)
		}
	})

	t.Run("type mismatch returns ErrContainer", func(t *testing.T) {
		c := NewContainer(NewConfigure())
		c.Add("wrong", "not-a-pricer")
		if err := Decorate(ctx, c, "wrong", func(_ context.Context, _ *Container, inner pricer) (pricer, error) {
			return inner, nil
		}); err != nil {
			t.Fatalf("Decorate registration should succeed: %v", err)
		}
		if _, err := Service[pricer](ctx, c, "wrong"); !errors.Is(err, ErrContainer) {
			t.Fatalf("err = %v, want ErrContainer", err)
		}
	})

	t.Run("missing service returns ErrServiceNotFound", func(t *testing.T) {
		c := NewContainer(NewConfigure())
		err := Decorate(ctx, c, "missing", func(_ context.Context, _ *Container, inner pricer) (pricer, error) {
			return inner, nil
		})
		if !errors.Is(err, ErrServiceNotFound) {
			t.Fatalf("err = %v, want ErrServiceNotFound", err)
		}
	})

	t.Run("shared vs transient semantics", func(t *testing.T) {
		c := NewContainer(NewConfigure())
		var sharedBuilds, transientBuilds atomic.Int64

		ProvideShared(c, "shared", func(context.Context, *Container) (*person, error) {
			sharedBuilds.Add(1)
			return &person{Name: "s"}, nil
		})
		if err := Decorate(ctx, c, "shared", func(_ context.Context, _ *Container, inner *person) (*person, error) {
			inner.Name += "-dec"
			return inner, nil
		}); err != nil {
			t.Fatal(err)
		}

		Provide(c, "transient", func(context.Context, *Container) (*person, error) {
			transientBuilds.Add(1)
			return &person{Name: "t"}, nil
		})
		if err := Decorate(ctx, c, "transient", func(_ context.Context, _ *Container, inner *person) (*person, error) {
			inner.Name += "-dec"
			return inner, nil
		}); err != nil {
			t.Fatal(err)
		}

		s1, err := Service[*person](ctx, c, "shared")
		if err != nil {
			t.Fatal(err)
		}
		s2, err := Service[*person](ctx, c, "shared")
		if err != nil {
			t.Fatal(err)
		}
		if s1 != s2 || s1.Name != "s-dec" || sharedBuilds.Load() != 1 {
			t.Fatalf("shared: s1=%p s2=%p name=%q builds=%d", s1, s2, s1.Name, sharedBuilds.Load())
		}

		t1, err := Service[*person](ctx, c, "transient")
		if err != nil {
			t.Fatal(err)
		}
		t2, err := Service[*person](ctx, c, "transient")
		if err != nil {
			t.Fatal(err)
		}
		if t1 == t2 || t1.Name != "t-dec" || t2.Name != "t-dec" || transientBuilds.Load() != 2 {
			t.Fatalf("transient: t1=%p t2=%p builds=%d", t1, t2, transientBuilds.Load())
		}
	})

	t.Run("concurrent resolution safety", func(t *testing.T) {
		c := NewContainer(NewConfigure())
		ProvideShared(c, "pricer", func(context.Context, *Container) (pricer, error) {
			return basePricer{}, nil
		})
		if err := Decorate(ctx, c, "pricer", func(_ context.Context, _ *Container, inner pricer) (pricer, error) {
			return wrapPricer{inner: inner, fn: func(v int) int { return v * 3 }}, nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := Decorate(ctx, c, "pricer", func(_ context.Context, _ *Container, inner pricer) (pricer, error) {
			return wrapPricer{inner: inner, fn: func(v int) int { return v + 7 }}, nil
		}); err != nil {
			t.Fatal(err)
		}

		var wg sync.WaitGroup
		errs := make(chan error, 64)
		for range 64 {
			wg.Go(func() {
				svc, err := Service[pricer](ctx, c, "pricer")
				if err != nil {
					errs <- err
					return
				}
				if got := svc.Price(5); got != 22 {
					errs <- errors.New("unexpected decorated price")
				}
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Error(err)
		}
	})
}
