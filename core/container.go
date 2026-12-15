package core

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
)

// ErrServiceNotFound is returned by Container.Get for an id that no
// definition, tag, service provider or delegate knows (CakePHP's
// NotFoundException), and by Extend for an id that has no definition.
var ErrServiceNotFound = errors.New("service not found")

// ErrContainer is returned for a container that is used wrongly: a service
// provider with an empty Provides list, or one that did not define a
// service it claimed (CakePHP's ContainerException and LogicException).
var ErrContainer = errors.New("container error")

// ErrCircularService is returned when resolving a service needs that
// service again (PHP recurses until it runs out of memory).
var ErrCircularService = errors.New("circular service dependency")

// Factory builds a service. It gets the container to resolve what the
// service depends on, and ctx to pass on to those Get calls. It stands for
// a CakePHP definition whose concrete is a class name or a callable with
// arguments: in Go the factory wires the arguments itself.
type Factory func(ctx context.Context, c *Container) (any, error)

// ServiceSource is a container a Container delegates to (PSR-11's
// ContainerInterface, the argument of CakePHP's delegate).
type ServiceSource interface {
	Has(id string) bool
	Get(ctx context.Context, id string) (any, error)
}

// ServiceProvider registers a group of services lazily: Services runs the
// first time one of the ids in Provides is asked for. It is CakePHP's
// Core\ServiceProvider; the $provides property is the Provides method.
type ServiceProvider interface {
	Provides() []string
	Services(ctx context.Context, c *Container) error
}

// BootstrapServiceProvider is a ServiceProvider with a Bootstrap hook,
// run as soon as the provider is added to a container (CakePHP's
// ServiceProvider::bootstrap, called from boot()).
type BootstrapServiceProvider interface {
	ServiceProvider
	Bootstrap(ctx context.Context, c *Container) error
}

// Definition is how a container builds one service: a Factory, or a
// value returned as it is, optionally shared (built once) and tagged.
type Definition struct {
	mu       sync.Mutex
	alias    string
	concrete any
	shared   bool
	resolved any
	done     bool
	tags     []string
}

// Alias is the id the definition is registered under.
func (d *Definition) Alias() string { return d.alias }

// Concrete is the Factory or value the definition was given.
func (d *Definition) Concrete() any {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.concrete
}

// SetConcrete replaces what the definition builds (as Container.Add takes
// it) and forgets a shared instance already built.
func (d *Definition) SetConcrete(concrete any) *Definition {
	if f, ok := concrete.(func(context.Context, *Container) (any, error)); ok {
		concrete = Factory(f)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.concrete, d.resolved, d.done = concrete, nil, false
	return d
}

// swapConcrete atomically transforms d's concrete value/factory under d.mu
// and clears any cached shared instance.
func (d *Definition) swapConcrete(fn func(prev any) any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.concrete = fn(d.concrete)
	d.resolved, d.done = nil, false
}

// SetShared makes the definition build its service once (true) or on
// every Get (false).
func (d *Definition) SetShared(shared bool) *Definition {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.shared = shared
	return d
}

// IsShared reports whether the service is built once.
func (d *Definition) IsShared() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.shared
}

// AddTag tags the definition; Get(tag) returns every tagged service.
func (d *Definition) AddTag(tag string) *Definition {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !slices.Contains(d.tags, tag) {
		d.tags = append(d.tags, tag)
	}
	return d
}

// HasTag reports whether the definition carries tag.
func (d *Definition) HasTag(tag string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Contains(d.tags, tag)
}

// Tags lists the definition's tags in the order they were added.
func (d *Definition) Tags() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.tags)
}

// resolve builds the service, or returns the shared one when it was built
// before and fresh is false. The factory runs without the lock held, so a
// factory may resolve other services; if two goroutines build a shared
// service at once, the first one stored wins.
func (d *Definition) resolve(ctx context.Context, c *Container, fresh bool) (any, error) {
	d.mu.Lock()
	if d.shared && d.done && !fresh {
		v := d.resolved
		d.mu.Unlock()
		return v, nil
	}
	concrete, shared := d.concrete, d.shared
	d.mu.Unlock()

	v := concrete
	if f, ok := concrete.(Factory); ok {
		var err error
		if v, err = f(ctx, c); err != nil {
			return nil, fmt.Errorf("resolving service `%s`: %w", d.alias, err)
		}
	}
	if !shared {
		return v, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.done && !fresh {
		return d.resolved, nil
	}
	d.resolved, d.done = v, true
	return v, nil
}

type providerEntry struct {
	provider ServiceProvider
	claimed  bool          // guarded by Container.mu
	done     chan struct{} // closed when Services has returned
	err      error         // Services' error, read after done
}

// Container is the dependency injection container of an application
// (CakePHP's Core\Container). It is safe for concurrent use.
type Container struct {
	mu             sync.RWMutex
	config         *Configure
	definitions    map[string]*Definition
	order          []string
	providers      []*providerEntry
	delegates      []ServiceSource
	defaultsShared bool
}

// NewContainer makes an empty container. config is what ServiceConfig and
// the `configure` field tags of Autowire read; nil means AppConfig().
func NewContainer(config *Configure) *Container {
	if config == nil {
		config = AppConfig()
	}
	return &Container{config: config, definitions: map[string]*Definition{}}
}

// Config is the Configure the container reads settings from.
func (c *Container) Config() *Configure { return c.config }

// DefaultToShared makes later Add calls define shared services.
func (c *Container) DefaultToShared(shared bool) *Container {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.defaultsShared = shared
	return c
}

// Add defines the service id. concrete is a Factory (or a function of the
// same signature), called on every Get, or any other value, which Get
// returns as it is. A second Add of an id replaces the first.
func (c *Container) Add(id string, concrete any) *Definition {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.add(id, concrete, c.defaultsShared)
}

// AddShared defines the service id built once and then reused.
func (c *Container) AddShared(id string, concrete any) *Definition {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.add(id, concrete, true)
}

func (c *Container) add(id string, concrete any, shared bool) *Definition {
	if f, ok := concrete.(func(context.Context, *Container) (any, error)); ok {
		concrete = Factory(f)
	}
	d := &Definition{alias: id, concrete: concrete, shared: shared}
	if _, ok := c.definitions[id]; !ok {
		c.order = append(c.order, id)
	}
	c.definitions[id] = d
	return d
}

// AddServiceProvider adds a provider: its Bootstrap (if it has one) runs
// now, its Services the first time one of its ids is asked for. Adding
// the same provider again does nothing. A provider with an empty Provides
// list is an error wrapping ErrContainer (CakePHP's LogicException, which
// CakePHP raises when the list is first consulted).
func (c *Container) AddServiceProvider(ctx context.Context, p ServiceProvider) error {
	if len(p.Provides()) == 0 {
		return fmt.Errorf("%w: service provider %T has no service ids in Provides", ErrContainer, p)
	}
	c.mu.Lock()
	for _, e := range c.providers {
		if sameProvider(e.provider, p) {
			c.mu.Unlock()
			return nil
		}
	}
	c.mu.Unlock()
	if b, ok := p.(BootstrapServiceProvider); ok {
		if err := b.Bootstrap(ctx, c); err != nil {
			return fmt.Errorf("bootstrapping service provider %T: %w", p, err)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.providers = append(c.providers, &providerEntry{provider: p, done: make(chan struct{})})
	return nil
}

func sameProvider(a, b ServiceProvider) bool {
	ta := reflect.TypeOf(a)
	return ta == reflect.TypeOf(b) && ta.Comparable() && a == b
}

// Delegate adds a container asked, in order, for ids this one does not
// know.
func (c *Container) Delegate(source ServiceSource) *Container {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.delegates = append(c.delegates, source)
	return c
}

// Has reports whether Get can find id: a definition, a tag, an id of a
// service provider, or an id a delegate has.
func (c *Container) Has(id string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.knows(id) {
		return true
	}
	for _, e := range c.providers {
		if slices.Contains(e.provider.Provides(), id) {
			return true
		}
	}
	for _, d := range c.delegates {
		if d.Has(id) {
			return true
		}
	}
	return false
}

// HasDefinition reports whether id has a definition of its own.
func (c *Container) HasDefinition(id string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.definitions[id]
	return ok
}

// DefinitionIDs returns the sorted IDs of definitions registered directly on c.
func (c *Container) DefinitionIDs() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	ids := slices.Clone(c.order)
	slices.Sort(ids)
	return ids
}

// Definition returns the definition registered directly under id, if any.
func (c *Container) Definition(id string) (*Definition, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	d, ok := c.definitions[id]
	return d, ok
}

// knows reports whether id is a definition or a tag; c.mu is held.
func (c *Container) knows(id string) bool {
	if _, ok := c.definitions[id]; ok {
		return true
	}
	for _, d := range c.definitions {
		if d.HasTag(id) {
			return true
		}
	}
	return false
}

// Extend returns the definition of id, so that it can be changed,
// registering a service provider for it first. An id with no definition
// is an error wrapping ErrServiceNotFound.
func (c *Container) Extend(ctx context.Context, id string) (*Definition, error) {
	if err := c.registerProviders(ctx, id); err != nil {
		return nil, err
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if d, ok := c.definitions[id]; ok {
		return d, nil
	}
	return nil, fmt.Errorf("%w: unable to extend `%s` as it is not being managed as a definition", ErrServiceNotFound, id)
}

// Get returns the service id: a shared service once built, otherwise a
// new one. A tag returns a []any of the tagged services in the order
// they were defined.
func (c *Container) Get(ctx context.Context, id string) (any, error) {
	return c.resolve(ctx, id, false)
}

// GetNew returns a newly built service id, even when it is shared.
func (c *Container) GetNew(ctx context.Context, id string) (any, error) {
	return c.resolve(ctx, id, true)
}

type resolvingKey struct{ c *Container }

func (c *Container) resolve(ctx context.Context, id string, fresh bool) (any, error) {
	chain, _ := ctx.Value(resolvingKey{c}).([]string)
	if slices.Contains(chain, id) {
		return nil, fmt.Errorf("%w: %v -> %s", ErrCircularService, chain, id)
	}
	ctx = context.WithValue(ctx, resolvingKey{c}, append(slices.Clip(chain), id))

	c.mu.RLock()
	def, ok := c.definitions[id]
	var tagged []*Definition
	if !ok {
		for _, name := range c.order {
			if d := c.definitions[name]; d.HasTag(id) {
				tagged = append(tagged, d)
			}
		}
	}
	provided := false
	for _, e := range c.providers {
		if slices.Contains(e.provider.Provides(), id) {
			provided = true
			break
		}
	}
	delegates := slices.Clone(c.delegates)
	c.mu.RUnlock()

	switch {
	case ok:
		return def.resolve(ctx, c, fresh)
	case len(tagged) > 0:
		out := make([]any, 0, len(tagged))
		for _, d := range tagged {
			v, err := d.resolve(ctx, c, fresh)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case provided:
		if err := c.registerProviders(ctx, id); err != nil {
			return nil, err
		}
		c.mu.RLock()
		known := c.knows(id)
		c.mu.RUnlock()
		if !known {
			return nil, fmt.Errorf("%w: service provider lied about providing `%s`", ErrContainer, id)
		}
		return c.resolve(context.WithValue(ctx, resolvingKey{c}, chain), id, fresh)
	}
	for _, d := range delegates {
		if d.Has(id) {
			return d.Get(ctx, id)
		}
	}
	return nil, fmt.Errorf("%w: `%s` is not being managed by the container or delegates", ErrServiceNotFound, id)
}

type registeringKey struct{ c *Container }

// registerProviders runs Services of each provider of id, once per
// provider. A goroutine that finds a provider being registered by another
// waits for it; a Services that asks for its own ids (or a provider whose
// registration is already under way in the same call chain) does not wait
// on itself. A provider whose Services failed keeps failing.
func (c *Container) registerProviders(ctx context.Context, id string) error {
	mine, _ := ctx.Value(registeringKey{c}).([]*providerEntry)
	c.mu.Lock()
	var claimed, others []*providerEntry
	for _, e := range c.providers {
		if !slices.Contains(e.provider.Provides(), id) || slices.Contains(mine, e) {
			continue
		}
		if e.claimed {
			others = append(others, e)
		} else {
			e.claimed = true
			claimed = append(claimed, e)
		}
	}
	c.mu.Unlock()
	for _, e := range claimed {
		c.runServices(context.WithValue(ctx, registeringKey{c}, append(slices.Clip(mine), e)), e)
	}
	for _, e := range slices.Concat(claimed, others) {
		select {
		case <-e.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		if e.err != nil {
			return e.err
		}
	}
	return nil
}

// runServices runs a claimed provider's Services and closes its done
// channel even if Services panics, so no other goroutine waits forever.
func (c *Container) runServices(ctx context.Context, e *providerEntry) {
	defer close(e.done)
	if err := e.provider.Services(ctx, c); err != nil {
		e.err = fmt.Errorf("registering services of %T: %w", e.provider, err)
	}
}

// Provide registers a typed service factory under id (respecting c's
// DefaultToShared setting). It eliminates untyped any boilerplate when
// registering factories on Container.
func Provide[T any](c *Container, id string, factory func(context.Context, *Container) (T, error)) *Definition {
	if c == nil {
		panic("core: Provide with nil container")
	}
	if factory == nil {
		panic("core: Provide with nil factory")
	}
	return c.Add(id, Factory(func(ctx context.Context, c *Container) (any, error) {
		return factory(ctx, c)
	}))
}

// ProvideShared registers a shared (singleton) typed service factory under id.
func ProvideShared[T any](c *Container, id string, factory func(context.Context, *Container) (T, error)) *Definition {
	if c == nil {
		panic("core: ProvideShared with nil container")
	}
	if factory == nil {
		panic("core: ProvideShared with nil factory")
	}
	return c.AddShared(id, Factory(func(ctx context.Context, c *Container) (any, error) {
		return factory(ctx, c)
	}))
}

// Decorate wraps the existing service registered under id with wrap, keeping
// compile-time type safety for T. It triggers lazy ServiceProvider registration
// via Container.Extend if needed, returning an error wrapping ErrServiceNotFound
// when id has no definition. Multiple calls to Decorate on the same id compose
// in registration order while preserving the definition's shared setting.
// When the underlying concrete does not produce a T, resolving id returns an
// error wrapping ErrContainer.
func Decorate[T any](ctx context.Context, c *Container, id string, wrap func(ctx context.Context, c *Container, inner T) (T, error)) error {
	if c == nil {
		return fmt.Errorf("%w: cannot decorate `%s` on nil container", ErrContainer, id)
	}
	if wrap == nil {
		return fmt.Errorf("%w: decorator for `%s` must not be nil", ErrContainer, id)
	}
	def, err := c.Extend(ctx, id)
	if err != nil {
		return err
	}
	def.swapConcrete(func(prev any) any {
		return Factory(func(ctx context.Context, c *Container) (any, error) {
			v := prev
			if f, ok := prev.(Factory); ok {
				var innerErr error
				if v, innerErr = f(ctx, c); innerErr != nil {
					return nil, innerErr
				}
			}
			inner, ok := v.(T)
			if !ok {
				return nil, fmt.Errorf("%w: decorating service `%s`: got %T, want %s", ErrContainer, id, v, reflect.TypeFor[T]())
			}
			return wrap(ctx, c, inner)
		})
	})
	return nil
}

// Service returns the service id as a T: Get, then a type assertion that
// fails with an error wrapping ErrContainer.
func Service[T any](ctx context.Context, c *Container, id string) (T, error) {
	var zero T
	v, err := c.Get(ctx, id)
	if err != nil {
		return zero, err
	}
	t, ok := v.(T)
	if !ok {
		return zero, fmt.Errorf("%w: service `%s` is a %T, not a %s", ErrContainer, id, v, reflect.TypeFor[T]())
	}
	return t, nil
}

// Autowire builds a T, a struct type, filling its exported fields from
// their tags: `service:"id"` from c.Get, `configure:"Path.key"` from the
// container's Configure (CakePHP's #[Configure] parameter attribute on a
// constructor resolved by the ReflectionContainer). A value that cannot
// be assigned to its field, or a missing one for a field that cannot be
// nil, is an error wrapping ErrContainer (PHP's TypeError); a missing one
// for a pointer, interface, map, slice or func field leaves it nil.
func Autowire[T any](ctx context.Context, c *Container) (*T, error) {
	out := new(T)
	rv := reflect.ValueOf(out).Elem()
	rt := rv.Type()
	if rt.Kind() != reflect.Struct {
		return nil, fmt.Errorf("%w: cannot autowire %s, it is not a struct", ErrContainer, rt)
	}
	for i := range rt.NumField() {
		f := rt.Field(i)
		var (
			v    any
			from string
		)
		if id, ok := f.Tag.Lookup("service"); ok {
			got, err := c.Get(ctx, id)
			if err != nil {
				return nil, fmt.Errorf("autowiring %s.%s: %w", rt, f.Name, err)
			}
			v, from = got, "service `"+id+"`"
		} else if key, ok := f.Tag.Lookup("configure"); ok {
			v, from = c.config.Read(key), "configuration `"+key+"`"
		} else {
			continue
		}
		if !f.IsExported() {
			return nil, fmt.Errorf("%w: cannot autowire unexported field %s.%s", ErrContainer, rt, f.Name)
		}
		if err := assignField(rv.Field(i), v); err != nil {
			return nil, fmt.Errorf("%w: autowiring %s.%s from %s: %w", ErrContainer, rt, f.Name, from, err)
		}
	}
	return out, nil
}

func assignField(field reflect.Value, v any) error {
	if v == nil {
		switch field.Kind() {
		case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
			return nil
		}
		return fmt.Errorf("nil given for %s", field.Type())
	}
	rv := reflect.ValueOf(v)
	if !rv.Type().AssignableTo(field.Type()) {
		return fmt.Errorf("%s given for %s", rv.Type(), field.Type())
	}
	field.Set(rv)
	return nil
}

// ServiceConfig is a read-only view of a Configure for services to take as
// a dependency (CakePHP's ServiceConfig, which reads the static
// Configure).
type ServiceConfig struct {
	config *Configure
}

// NewServiceConfig views config; nil means AppConfig().
func NewServiceConfig(config *Configure) ServiceConfig {
	if config == nil {
		config = AppConfig()
	}
	return ServiceConfig{config: config}
}

// Get reads path, or def when it is not set.
func (s ServiceConfig) Get(path string, def any) any { return s.config.ReadOr(path, def) }

// Has reports whether path is set (Configure.Check: false for nil, "" and
// "0").
func (s ServiceConfig) Has(path string) bool { return s.config.Check(path) }
