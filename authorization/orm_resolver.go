package authorization

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

// OrmPolicyFactory constructs or returns a Policy for OrmResolver.
type OrmPolicyFactory func(ctx context.Context, resource any) (Policy, error)

// PolicyNamed lets an entity or table declare its policy namespace (application
// or plugin name) and relative policy name (such as "SubDir/Widget" or "Tag")
// when they differ from the Go type's bare name.
type PolicyNamed interface {
	PolicyNamespace() string
	PolicyName() string
}

type registryAliaser interface {
	RegistryAlias() string
}

// OrmResolverConfig configures an OrmResolver.
type OrmResolverConfig struct {
	// AppNamespace is the application policy namespace (default "App").
	AppNamespace string
	// Overrides maps a plugin namespace to a replacement namespace
	// (CakePHP's $overrides argument to OrmResolver).
	Overrides map[string]string
	// Container optionally resolves policy classes via dependency injection.
	Container core.ServiceSource
}

type policyKey struct {
	namespace string
	name      string
}

// OrmResolver resolves policies for ORM entities, repositories/tables, and
// queries (CakePHP's Authorization\Policy\OrmResolver).
type OrmResolver struct {
	appNamespace string
	overrides    map[string]string
	container    core.ServiceSource

	mu              sync.RWMutex
	namedFactories  map[policyKey]OrmPolicyFactory
	entityFactories map[reflect.Type]OrmPolicyFactory
	entityNames     map[reflect.Type]policyKey
	tableFactories  map[reflect.Type]OrmPolicyFactory
	tableNames      map[reflect.Type]policyKey
}

// NewOrmResolver constructs an OrmResolver with the supplied configuration.
func NewOrmResolver(cfg OrmResolverConfig) *OrmResolver {
	appNS := cfg.AppNamespace
	if appNS == "" {
		appNS = "App"
	}
	var overrides map[string]string
	if len(cfg.Overrides) > 0 {
		overrides = maps.Clone(cfg.Overrides)
	}
	return &OrmResolver{
		appNamespace: appNS,
		overrides:    overrides,
		container:    cfg.Container,
	}
}

// RegisterPolicy binds a policy instance to a namespace and relative policy name
// (for example, ("App", "Article"), ("App", "SubDir/Widget"), or ("TestPlugin", "Tag")).
func (r *OrmResolver) RegisterPolicy(namespace, name string, policy Policy) error {
	if nilReference(policy) {
		return errors.New("authorization: missing policy")
	}
	return r.RegisterPolicyFactory(namespace, name, func(context.Context, any) (Policy, error) {
		return policy, nil
	})
}

// RegisterPolicyFactory binds a factory to a namespace and relative policy name.
func (r *OrmResolver) RegisterPolicyFactory(namespace, name string, factory OrmPolicyFactory) error {
	if namespace == "" {
		namespace = r.appNamespace
	}
	if name == "" || factory == nil {
		return errors.New("authorization: policy registration needs a name and factory")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.namedFactories == nil {
		r.namedFactories = make(map[policyKey]OrmPolicyFactory)
	}
	r.namedFactories[policyKey{namespace: namespace, name: name}] = factory
	return nil
}

// RegisterPolicyClass binds a policy struct type to a namespace and relative
// policy name. When OrmResolverConfig.Container has the policy's service ID
// ("<pkgPath>.<TypeName>"), it resolves through the container; otherwise it
// allocates a new instance of policyType.
func (r *OrmResolver) RegisterPolicyClass(namespace, name string, policyType reflect.Type) error {
	factory, err := r.classFactory(policyType)
	if err != nil {
		return err
	}
	return r.RegisterPolicyFactory(namespace, name, factory)
}

// RegisterEntity maps a Go entity struct type directly to a policy instance.
func (r *OrmResolver) RegisterEntity(entityType reflect.Type, policy Policy) error {
	if nilReference(policy) {
		return errors.New("authorization: missing policy")
	}
	return r.RegisterEntityFactory(entityType, func(context.Context, any) (Policy, error) {
		return policy, nil
	})
}

// RegisterEntityFactory maps a Go entity struct type directly to a policy factory.
func (r *OrmResolver) RegisterEntityFactory(entityType reflect.Type, factory OrmPolicyFactory) error {
	t := structType(entityType)
	if t == nil || factory == nil {
		return errors.New("authorization: entity registration needs a struct type and policy factory")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.entityFactories == nil {
		r.entityFactories = make(map[reflect.Type]OrmPolicyFactory)
	}
	r.entityFactories[t] = factory
	return nil
}

// RegisterEntityClass maps a Go entity struct type to a policy struct type.
func (r *OrmResolver) RegisterEntityClass(entityType, policyType reflect.Type) error {
	factory, err := r.classFactory(policyType)
	if err != nil {
		return err
	}
	return r.RegisterEntityFactory(entityType, factory)
}

// RegisterEntityName associates a Go entity struct type with a namespace and
// relative policy name (such as a plugin entity or subdirectory entity).
func (r *OrmResolver) RegisterEntityName(entityType reflect.Type, namespace, name string) error {
	t := structType(entityType)
	if t == nil || name == "" {
		return errors.New("authorization: entity name registration needs a struct type and name")
	}
	if namespace == "" {
		namespace = r.appNamespace
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.entityNames == nil {
		r.entityNames = make(map[reflect.Type]policyKey)
	}
	r.entityNames[t] = policyKey{namespace: namespace, name: name}
	return nil
}

// RegisterTable maps a Go repository/table struct type directly to a policy instance.
func (r *OrmResolver) RegisterTable(tableType reflect.Type, policy Policy) error {
	if nilReference(policy) {
		return errors.New("authorization: missing policy")
	}
	return r.RegisterTableFactory(tableType, func(context.Context, any) (Policy, error) {
		return policy, nil
	})
}

// RegisterTableFactory maps a Go repository/table struct type directly to a policy factory.
func (r *OrmResolver) RegisterTableFactory(tableType reflect.Type, factory OrmPolicyFactory) error {
	t := structType(tableType)
	if t == nil || factory == nil {
		return errors.New("authorization: table registration needs a struct type and policy factory")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tableFactories == nil {
		r.tableFactories = make(map[reflect.Type]OrmPolicyFactory)
	}
	r.tableFactories[t] = factory
	return nil
}

// RegisterTableClass maps a Go repository/table struct type to a policy struct type.
func (r *OrmResolver) RegisterTableClass(tableType, policyType reflect.Type) error {
	factory, err := r.classFactory(policyType)
	if err != nil {
		return err
	}
	return r.RegisterTableFactory(tableType, factory)
}

// RegisterTableName associates a Go repository/table struct type with a
// namespace and relative policy name.
func (r *OrmResolver) RegisterTableName(tableType reflect.Type, namespace, name string) error {
	t := structType(tableType)
	if t == nil || name == "" {
		return errors.New("authorization: table name registration needs a struct type and name")
	}
	if namespace == "" {
		namespace = r.appNamespace
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tableNames == nil {
		r.tableNames = make(map[reflect.Type]policyKey)
	}
	r.tableNames[t] = policyKey{namespace: namespace, name: name}
	return nil
}

// RegisterRepository binds a policy instance to a repository registry alias
// (such as "Articles", "SubDir/Widgets", or "TestPlugin.Comments").
func (r *OrmResolver) RegisterRepository(alias string, policy Policy) error {
	plugin, name := core.PluginSplit(alias, false, "")
	if plugin == "" {
		plugin = r.appNamespace
	}
	return r.RegisterPolicy(plugin, name, policy)
}

// RegisterRepositoryClass binds a policy struct type to a repository registry alias.
func (r *OrmResolver) RegisterRepositoryClass(alias string, policyType reflect.Type) error {
	plugin, name := core.PluginSplit(alias, false, "")
	if plugin == "" {
		plugin = r.appNamespace
	}
	return r.RegisterPolicyClass(plugin, name, policyType)
}

func (r *OrmResolver) classFactory(policyType reflect.Type) (OrmPolicyFactory, error) {
	t := structType(policyType)
	if t == nil || !reflect.PointerTo(t).Implements(reflect.TypeFor[Policy]()) {
		return nil, errors.New("authorization: policy type does not implement Policy")
	}
	serviceID := typeServiceID(t)
	return func(ctx context.Context, _ any) (Policy, error) {
		if r.container != nil && r.container.Has(serviceID) {
			return containerPolicy(ctx, r.container, serviceID)
		}
		return reflect.New(t).Interface().(Policy), nil
	}, nil
}

// GetPolicy resolves the policy for an ORM entity, repository/table, query, or
// an entity/table reflect.Type token.
func (r *OrmResolver) GetPolicy(ctx context.Context, resource any) (Policy, error) {
	if nilReference(resource) {
		return nil, &MissingPolicyError{Resource: resource}
	}

	// 1. Queries delegate to their attached repository.
	if q, ok := resource.(repositoryQuery); ok {
		repo := q.Repository()
		if nilReference(repo) {
			return nil, ErrMissingQueryRepository
		}
		return r.resolveRepositoryInstance(ctx, repo, resource)
	}

	// 2. Repository / Table instances.
	if repo, ok := resource.(datasource.Repository); ok {
		return r.resolveRepositoryInstance(ctx, repo, resource)
	}

	// 3. Entity instances embedding orm.Entity (implementing orm.DirtyTracker).
	if _, ok := resource.(orm.DirtyTracker); ok {
		return r.resolveEntity(ctx, structType(resource), resource)
	}

	// 4. reflect.Type tokens for entity or table types (CakePHP class-string lookup).
	if rt, ok := resource.(reflect.Type); ok {
		t := structType(rt)
		if t == nil {
			return nil, &MissingPolicyError{Resource: resource}
		}
		if isEntityType(t) {
			return r.resolveEntity(ctx, t, resource)
		}
		if isRepositoryType(t) {
			return r.resolveTableType(ctx, t, resource)
		}
		if p, found, err := r.directEntityPolicy(ctx, t, resource); err != nil || found {
			return p, err
		}
		return nil, &MissingPolicyError{Resource: resource}
	}

	// 5. Plain-struct entities registered explicitly by type.
	if t := structType(resource); t != nil {
		if p, found, err := r.directEntityPolicy(ctx, t, resource); err != nil || found {
			return p, err
		}
	}

	return nil, &MissingPolicyError{Resource: resource}
}

func isEntityType(t reflect.Type) bool {
	if t == nil {
		return false
	}
	target := reflect.TypeFor[orm.DirtyTracker]()
	return t.Implements(target) || reflect.PointerTo(t).Implements(target)
}

func isRepositoryType(t reflect.Type) bool {
	if t == nil {
		return false
	}
	target := reflect.TypeFor[datasource.Repository]()
	return t.Implements(target) || reflect.PointerTo(t).Implements(target)
}

func (r *OrmResolver) directEntityPolicy(ctx context.Context, t reflect.Type, resource any) (Policy, bool, error) {
	r.mu.RLock()
	factory := r.entityFactories[t]
	r.mu.RUnlock()
	if factory == nil {
		return nil, false, nil
	}
	p, err := r.invokeFactory(ctx, factory, resource)
	return p, true, err
}

func (r *OrmResolver) resolveEntity(ctx context.Context, t reflect.Type, resource any) (Policy, error) {
	if t == nil {
		return nil, &MissingPolicyError{Resource: resource}
	}
	if p, found, err := r.directEntityPolicy(ctx, t, resource); err != nil || found {
		return p, err
	}

	if named, ok := resource.(PolicyNamed); ok {
		if p, found, err := r.findPolicy(ctx, named.PolicyNamespace(), named.PolicyName(), resource); err != nil || found {
			return p, err
		}
	}

	r.mu.RLock()
	key, hasKey := r.entityNames[t]
	r.mu.RUnlock()
	if hasKey {
		if p, found, err := r.findPolicy(ctx, key.namespace, key.name, resource); err != nil || found {
			return p, err
		}
	}

	if zeroNamed, ok := reflect.New(t).Interface().(PolicyNamed); ok {
		if p, found, err := r.findPolicy(ctx, zeroNamed.PolicyNamespace(), zeroNamed.PolicyName(), resource); err != nil || found {
			return p, err
		}
	}

	if name := t.Name(); name != "" {
		if p, found, err := r.findPolicy(ctx, r.appNamespace, name, resource); err != nil || found {
			return p, err
		}
	}

	return nil, &MissingPolicyError{Resource: resource}
}

func (r *OrmResolver) resolveTableType(ctx context.Context, t reflect.Type, resource any) (Policy, error) {
	if t == nil {
		return nil, &MissingPolicyError{Resource: resource}
	}
	r.mu.RLock()
	factory := r.tableFactories[t]
	key, hasKey := r.tableNames[t]
	r.mu.RUnlock()

	if factory != nil {
		return r.invokeFactory(ctx, factory, resource)
	}
	if hasKey {
		if p, found, err := r.findPolicy(ctx, key.namespace, key.name, resource); err != nil || found {
			return p, err
		}
	}
	if zeroNamed, ok := reflect.New(t).Interface().(PolicyNamed); ok {
		if p, found, err := r.findPolicy(ctx, zeroNamed.PolicyNamespace(), zeroNamed.PolicyName(), resource); err != nil || found {
			return p, err
		}
	}
	if name := t.Name(); name != "" {
		if p, found, err := r.findPolicy(ctx, r.appNamespace, name, resource); err != nil || found {
			return p, err
		}
	}
	return nil, &MissingPolicyError{Resource: resource}
}

func (r *OrmResolver) resolveRepositoryInstance(ctx context.Context, repo datasource.Repository, resource any) (Policy, error) {
	t := structType(repo)
	if t != nil {
		r.mu.RLock()
		factory := r.tableFactories[t]
		key, hasKey := r.tableNames[t]
		r.mu.RUnlock()
		if factory != nil {
			return r.invokeFactory(ctx, factory, resource)
		}
		if hasKey {
			if p, found, err := r.findPolicy(ctx, key.namespace, key.name, resource); err != nil || found {
				return p, err
			}
		}
	}

	if named, ok := repo.(PolicyNamed); ok {
		if p, found, err := r.findPolicy(ctx, named.PolicyNamespace(), named.PolicyName(), resource); err != nil || found {
			return p, err
		}
	}

	alias := ""
	if ra, ok := repo.(registryAliaser); ok {
		alias = ra.RegistryAlias()
	}
	if alias == "" {
		alias = repo.Alias()
	}
	if alias != "" {
		plugin, name := core.PluginSplit(alias, false, "")
		ns := r.appNamespace
		if plugin != "" {
			ns = plugin
		}
		if name != "" {
			if !strings.HasSuffix(name, "Table") {
				if p, found, err := r.findPolicy(ctx, ns, name+"Table", resource); err != nil || found {
					return p, err
				}
			}
			if p, found, err := r.findPolicy(ctx, ns, name, resource); err != nil || found {
				return p, err
			}
		}
	}

	if t != nil && t.Name() != "" && !strings.HasPrefix(t.Name(), "Table[") {
		if p, found, err := r.findPolicy(ctx, r.appNamespace, t.Name(), resource); err != nil || found {
			return p, err
		}
	}

	return nil, &MissingPolicyError{Resource: resource}
}

func (r *OrmResolver) findPolicy(ctx context.Context, namespace, name string, resource any) (Policy, bool, error) {
	if name == "" {
		return nil, false, nil
	}
	if namespace == "" {
		namespace = r.appNamespace
	}
	if ov, ok := r.overrides[namespace]; ok && ov != "" {
		namespace = ov
	}

	r.mu.RLock()
	var factory OrmPolicyFactory
	// For plugin resources, check an application override first (App\Policy\<Plugin>\<Name>Policy).
	if namespace != r.appNamespace {
		factory = r.namedFactories[policyKey{namespace: r.appNamespace, name: namespace + "/" + name}]
	}
	if factory == nil {
		factory = r.namedFactories[policyKey{namespace: namespace, name: name}]
	}
	r.mu.RUnlock()

	if factory == nil {
		return nil, false, nil
	}
	p, err := r.invokeFactory(ctx, factory, resource)
	return p, true, err
}

func (r *OrmResolver) invokeFactory(ctx context.Context, factory OrmPolicyFactory, resource any) (Policy, error) {
	p, err := factory(ctx, resource)
	if err != nil {
		return nil, err
	}
	if nilReference(p) {
		return nil, &MissingPolicyError{Resource: resource}
	}
	return p, nil
}
