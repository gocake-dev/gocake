package authorization

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/orm"
)

// Standard permission scopes for RolePermissionPolicy.
const (
	PermissionScopeAll = "all"
	PermissionScopeOwn = "own"
)

// PermissionDef describes one declarative permission in a PermissionRegistry.
type PermissionDef struct {
	// Key is the unique dotted permission identifier (e.g. "tickets.view", "deals.edit").
	Key string
	// Group organizes permissions in admin UIs (e.g. "Tickets", "CRM").
	Group string
	// Label is the human-readable description (e.g. "View Tickets").
	Label string
	// Scopes lists supported scopes (for example []string{"all", "own"}).
	Scopes []string
}

// PermissionRegistry stores the application and plugin permission catalogue.
// It is safe for concurrent use.
type PermissionRegistry struct {
	mu    sync.RWMutex
	order []string
	defs  map[string]PermissionDef
}

// NewPermissionRegistry returns an empty PermissionRegistry.
func NewPermissionRegistry() *PermissionRegistry {
	return &PermissionRegistry{defs: map[string]PermissionDef{}}
}

// Register adds or updates one or more PermissionDef entries and returns r.
func (r *PermissionRegistry) Register(defs ...PermissionDef) *PermissionRegistry {
	if r == nil || len(defs) == 0 {
		return r
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.defs == nil {
		r.defs = map[string]PermissionDef{}
	}
	for _, d := range defs {
		if d.Key == "" {
			continue
		}
		cp := d
		cp.Scopes = slices.Clone(d.Scopes)
		if _, exists := r.defs[cp.Key]; !exists {
			r.order = append(r.order, cp.Key)
		}
		r.defs[cp.Key] = cp
	}
	return r
}

// Has reports whether key is registered in r.
func (r *PermissionRegistry) Has(key string) bool {
	if r == nil || key == "" {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.defs[key]
	return ok
}

// Get returns the PermissionDef registered under key.
func (r *PermissionRegistry) Get(key string) (PermissionDef, bool) {
	if r == nil || key == "" {
		return PermissionDef{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.defs[key]
	if ok {
		d.Scopes = slices.Clone(d.Scopes)
	}
	return d, ok
}

// All returns all registered permissions in registration order.
func (r *PermissionRegistry) All() []PermissionDef {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]PermissionDef, 0, len(r.order))
	for _, k := range r.order {
		d := r.defs[k]
		d.Scopes = slices.Clone(d.Scopes)
		out = append(out, d)
	}
	return out
}

// ByGroup returns registered permissions grouped by PermissionDef.Group.
func (r *PermissionRegistry) ByGroup() map[string][]PermissionDef {
	all := r.All()
	out := make(map[string][]PermissionDef)
	for _, d := range all {
		out[d.Group] = append(out[d.Group], d)
	}
	return out
}

// PermissionsPlugin is a plugin that registers its permissions into the
// application's PermissionRegistry when core.HookPermissions is enabled.
type PermissionsPlugin interface {
	core.Plugin
	Permissions(reg *PermissionRegistry)
}

// PluginPermissions iterates every plugin in plugins whose
// core.HookPermissions hook is enabled and invokes Permissions(reg) on every
// PermissionsPlugin.
func PluginPermissions(plugins *core.PluginCollection, reg *PermissionRegistry) *PermissionRegistry {
	if reg == nil {
		reg = NewPermissionRegistry()
	}
	if plugins == nil {
		return reg
	}
	for p := range plugins.With(core.HookPermissions) {
		if pp, ok := p.(PermissionsPlugin); ok {
			pp.Permissions(reg)
		}
	}
	return reg
}

// ScopeResolver dynamically resolves the permission scope ("all", "own", etc.)
// for an authenticated identity and permKey (for example, from DB-backed or
// cached custom roles). Return ("", false, nil) when no dynamic grant matches;
// a non-nil error aborts authorization and is returned to the caller.
type ScopeResolver func(ctx context.Context, identity authentication.Identity, permKey string) (scope string, ok bool, err error)

// RolePermissionPolicy evaluates role-based permission grants ("all" vs "own")
// and integrates directly with scaffold.Scaffold.Authorize and
// scaffold.Scaffold.ScopeQuery. It is safe for concurrent use once configured.
type RolePermissionPolicy struct {
	mu            sync.RWMutex
	grants        map[string]map[string]string // role -> permKey -> scope ("all", "own")
	roleField     string
	idField       string
	roleFunc      func(authentication.Identity) string
	idFunc        func(authentication.Identity) any
	scopeResolver ScopeResolver
}

// RolePermissionOption configures NewRolePermissionPolicy.
type RolePermissionOption func(*RolePermissionPolicy)

// WithScopeResolver attaches a dynamic ScopeResolver (e.g. backed by database
// tables or a distributed cache for runtime-editable custom roles). When set,
// ResolveScope consults fn first and falls back to the static grants map only if
// fn returns ("", false, nil).
func WithScopeResolver(fn ScopeResolver) RolePermissionOption {
	return func(p *RolePermissionPolicy) { p.scopeResolver = fn }
}

// WithRoleField overrides the identity field read for the user's role
// (defaults to "role").
func WithRoleField(field string) RolePermissionOption {
	return func(p *RolePermissionPolicy) {
		if field != "" {
			p.roleField = field
		}
	}
}

// WithRoleExtractor supplies a custom function to extract the role name from
// an authenticated identity.
func WithRoleExtractor(fn func(authentication.Identity) string) RolePermissionOption {
	return func(p *RolePermissionPolicy) { p.roleFunc = fn }
}

// WithIdentityIDExtractor supplies a custom function to extract the owner ID
// value from an authenticated identity (defaults to identity.ID()).
func WithIdentityIDExtractor(fn func(authentication.Identity) any) RolePermissionOption {
	return func(p *RolePermissionPolicy) { p.idFunc = fn }
}

// NewRolePermissionPolicy creates a RolePermissionPolicy from an initial
// role -> permission -> scope map (for example:
//
//	map[string]map[string]string{
//	    "admin": {"*": "all"},
//	    "agent": {"tickets.index": "all", "tickets.view": "all", "tickets.edit": "own"},
//	    "user":  {"tickets.index": "own", "tickets.view": "own", "tickets.add": "own"},
//	}
//
// ).
func NewRolePermissionPolicy(grants map[string]map[string]string, opts ...RolePermissionOption) *RolePermissionPolicy {
	p := &RolePermissionPolicy{
		grants:    make(map[string]map[string]string, len(grants)),
		roleField: "role",
		idField:   "id",
	}
	for role, perms := range grants {
		p.grants[role] = maps.Clone(perms)
	}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

// Grant assigns scope ("all" or "own") for permKey to role and returns p.
func (p *RolePermissionPolicy) Grant(role, permKey, scope string) *RolePermissionPolicy {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.grants == nil {
		p.grants = map[string]map[string]string{}
	}
	if p.grants[role] == nil {
		p.grants[role] = map[string]string{}
	}
	p.grants[role][permKey] = scope
	return p
}

// MatchPermissionMap resolves permKey against a permKey -> scope map checking
// exact key, "<prefix>.*", and "*" wildcards in that order. Useful inside
// custom DB-backed WithScopeResolver callbacks.
func MatchPermissionMap(perms map[string]string, permKey string) (string, bool) {
	if len(perms) == 0 || permKey == "" {
		return "", false
	}
	if sc, ok := perms[permKey]; ok && sc != "" {
		return sc, true
	}
	if prefix, _, hasDot := strings.Cut(permKey, "."); hasDot {
		if sc, ok := perms[prefix+".*"]; ok && sc != "" {
			return sc, true
		}
	}
	if sc, ok := perms["*"]; ok && sc != "" {
		return sc, true
	}
	return "", false
}

// Scope returns the granted scope for (role, permKey), checking exact key,
// "<prefix>.*", and "*" wildcards in that order.
func (p *RolePermissionPolicy) Scope(role, permKey string) (string, bool) {
	if p == nil || role == "" || permKey == "" {
		return "", false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return MatchPermissionMap(p.grants[role], permKey)
}

// RoleOf extracts the role name from identity.
func (p *RolePermissionPolicy) RoleOf(identity authentication.Identity) string {
	if identity == nil {
		return ""
	}
	if p.roleFunc != nil {
		return p.roleFunc(identity)
	}
	if v := identity.Get(p.roleField); v != nil {
		return fmt.Sprint(v)
	}
	if orig := identity.OriginalData(); orig != nil {
		if v, ok := orm.ColumnValue(orig, p.roleField); ok && v != nil {
			return fmt.Sprint(v)
		}
	}
	return ""
}

// IDOf extracts the owner identifier from identity.
func (p *RolePermissionPolicy) IDOf(identity authentication.Identity) any {
	if identity == nil {
		return nil
	}
	if p.idFunc != nil {
		return p.idFunc(identity)
	}
	if id := identity.Identifier(); id != nil {
		return id
	}
	return identity.Get(p.idField)
}

// ResolveScope returns the effective scope for identity and permKey. When a
// ScopeResolver is configured via WithScopeResolver, it is consulted first; if
// it returns ("", false, nil), ResolveScope falls back to the in-memory grants
// map via Scope(RoleOf(identity), permKey).
func (p *RolePermissionPolicy) ResolveScope(ctx context.Context, identity authentication.Identity, permKey string) (string, bool, error) {
	if p == nil || identity == nil || permKey == "" {
		return "", false, nil
	}
	if p.scopeResolver != nil {
		sc, ok, err := p.scopeResolver(ctx, identity, permKey)
		if err != nil {
			return "", false, err
		}
		if ok && sc != "" {
			return sc, true, nil
		}
	}
	role := p.RoleOf(identity)
	sc, ok := p.Scope(role, permKey)
	return sc, ok, nil
}

// Check verifies whether identity is permitted to perform permKey on entity
// (nil for collection/index actions). When the role has scope "own" and entity
// is non-nil with a non-empty ownerField, entity's ownerField value must match
// identity's ID.
func (p *RolePermissionPolicy) Check(identity authentication.Identity, permKey string, entity any, ownerField string) error {
	return p.CheckContext(context.Background(), identity, permKey, entity, ownerField)
}

// CheckContext is like Check but passes ctx to any configured ScopeResolver.
func (p *RolePermissionPolicy) CheckContext(ctx context.Context, identity authentication.Identity, permKey string, entity any, ownerField string) error {
	if identity == nil {
		return &MissingIdentityError{}
	}
	role := p.RoleOf(identity)
	scope, ok, err := p.ResolveScope(ctx, identity, permKey)
	if err != nil {
		return err
	}
	if !ok {
		return &ForbiddenError{
			Result: NewResult(false, fmt.Sprintf("role %q lacks permission %q", role, permKey)),
		}
	}
	if scope == PermissionScopeAll {
		return nil
	}
	if scope != PermissionScopeOwn {
		return &ForbiddenError{
			Result: NewResult(false, fmt.Sprintf("unsupported permission scope %q for %q", scope, permKey)),
		}
	}
	if nilReference(entity) || ownerField == "" {
		return nil
	}
	ownerVal, exists := orm.ColumnValue(entity, ownerField)
	if !exists || ownerVal == nil {
		return &ForbiddenError{
			Result: NewResult(false, fmt.Sprintf("missing owner field %q for %q", ownerField, permKey)),
		}
	}
	userID := p.IDOf(identity)
	if userID == nil || fmt.Sprint(ownerVal) != fmt.Sprint(userID) {
		return &ForbiddenError{
			Result: NewResult(false, fmt.Sprintf("permission %q is restricted to own records", permKey)),
		}
	}
	return nil
}

// ScopeFunc evaluates ownership or custom record access when a role holds the
// "own" scope (returning true if identity may access entity).
type ScopeFunc[E any] func(ctx context.Context, identity authentication.Identity, entity *E) (bool, error)

// RequirePermission returns a callback matching scaffold.Scaffold[E].Authorize
// (instantiate with C = controller.Controller). Any controller embedding
// controller.BaseController provides Request() *cakehttp.ServerRequest at runtime.
// When key contains no dot (e.g. "tickets"), the permission checked for each
// scaffold action is "<key>.<action>" (e.g. "tickets.index", "tickets.edit");
// when key contains a dot (e.g. "tickets.manage"), key is checked directly.
//
// Pass a non-empty ownerField (e.g. "requester_id") or a custom scopeFn to
// enforce "own" scope checks on entity actions (view/edit/delete).
func RequirePermission[C any, E any](
	policy *RolePermissionPolicy,
	key string,
	ownerField string,
	scopeFn ...ScopeFunc[E],
) func(ctx context.Context, c C, action string, entity *E) error {
	var customScope ScopeFunc[E]
	if len(scopeFn) > 0 {
		customScope = scopeFn[0]
	}
	return func(ctx context.Context, c C, action string, entity *E) error {
		identity := requestIdentity(controllerRequest(c))
		if identity == nil {
			return &MissingIdentityError{}
		}
		permKey := resolvePermissionKey(key, action)
		role := policy.RoleOf(identity)
		scope, ok, err := policy.ResolveScope(ctx, identity, permKey)
		if err != nil {
			return err
		}
		if !ok {
			return &ForbiddenError{
				Result: NewResult(false, fmt.Sprintf("role %q lacks permission %q", role, permKey)),
			}
		}
		if scope == PermissionScopeAll {
			return nil
		}
		if scope != PermissionScopeOwn {
			return &ForbiddenError{
				Result: NewResult(false, fmt.Sprintf("unsupported permission scope %q for %q", scope, permKey)),
			}
		}
		if customScope == nil && ownerField == "" {
			return &ForbiddenError{
				Result: NewResult(false, fmt.Sprintf("permission %q is restricted to own records, and no owner field or custom scope is configured", permKey)),
			}
		}
		if entity == nil {
			return nil
		}
		if action == "add" && !hasNonZeroOwner(entity, ownerField) && customScope == nil {
			// GET /add renders an empty form before BeforeMarshal sets ownerField.
			return nil
		}
		if customScope != nil {
			allowed, err := customScope(ctx, identity, entity)
			if err != nil {
				return err
			}
			if !allowed {
				return &ForbiddenError{
					Result: NewResult(false, fmt.Sprintf("permission %q is restricted to own records", permKey)),
				}
			}
			return nil
		}
		return policy.CheckContext(ctx, identity, permKey, entity, ownerField)
	}
}

// ScopePermission returns a callback matching scaffold.Scaffold[E].ScopeQuery
// (instantiate with C = controller.Controller). For roles granted scope "all"
// on key (or "<key>.index" when key has no dot), q is returned unmodified; for
// scope "own", q is filtered by WHERE <alias>.<ownerField> = <identityID>;
// otherwise a ForbiddenError is returned.
func ScopePermission[C any, E any](
	policy *RolePermissionPolicy,
	key string,
	ownerField string,
) func(ctx context.Context, c C, q *orm.Query[E]) (*orm.Query[E], error) {
	permKey := resolvePermissionKey(key, "index")
	return func(ctx context.Context, c C, q *orm.Query[E]) (*orm.Query[E], error) {
		identity := requestIdentity(controllerRequest(c))
		if identity == nil {
			return nil, &MissingIdentityError{}
		}
		role := policy.RoleOf(identity)
		scope, ok, err := policy.ResolveScope(ctx, identity, permKey)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, &ForbiddenError{
				Result: NewResult(false, fmt.Sprintf("role %q lacks permission %q", role, permKey)),
			}
		}
		if scope == PermissionScopeAll {
			return q, nil
		}
		if scope != PermissionScopeOwn || ownerField == "" {
			return nil, &ForbiddenError{
				Result: NewResult(false, fmt.Sprintf("permission %q cannot be scoped", permKey)),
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

func resolvePermissionKey(key, action string) string {
	if strings.Contains(key, ".") || action == "" {
		return key
	}
	return key + "." + action
}

func controllerRequest(c any) *cakehttp.ServerRequest {
	if rc, ok := c.(interface {
		Request() *cakehttp.ServerRequest
	}); ok && !nilReference(rc) {
		return rc.Request()
	}
	return nil
}

func requestIdentity(req *cakehttp.ServerRequest) authentication.Identity {
	if req == nil {
		return nil
	}
	raw, ok := req.Attribute(DefaultIdentityAttribute)
	if !ok || nilReference(raw) {
		return nil
	}
	if id, ok := raw.(authentication.Identity); ok {
		return id
	}
	return nil
}

func hasNonZeroOwner(entity any, ownerField string) bool {
	if ownerField == "" || nilReference(entity) {
		return false
	}
	v, ok := orm.ColumnValue(entity, ownerField)
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case int:
		return x != 0
	case int64:
		return x != 0
	case string:
		return x != ""
	default:
		return true
	}
}
