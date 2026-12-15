package authorization_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

type ticketsPermPlugin struct {
	*core.BasePlugin
}

func (p *ticketsPermPlugin) Permissions(reg *authorization.PermissionRegistry) {
	reg.Register(
		authorization.PermissionDef{Key: "tickets.index", Group: "Tickets", Label: "List Tickets", Scopes: []string{authorization.PermissionScopeAll, authorization.PermissionScopeOwn}},
		authorization.PermissionDef{Key: "tickets.view", Group: "Tickets", Label: "View Ticket", Scopes: []string{authorization.PermissionScopeAll, authorization.PermissionScopeOwn}},
		authorization.PermissionDef{Key: "tickets.edit", Group: "Tickets", Label: "Edit Ticket", Scopes: []string{authorization.PermissionScopeAll, authorization.PermissionScopeOwn}},
	)
}

func TestPermissionRegistryAndPluginPermissions(t *testing.T) {
	plugins := core.NewPluginCollection(core.NewConfigure())
	enabled := &ticketsPermPlugin{BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "Helpdesk"})}
	disabled := &ticketsPermPlugin{BasePlugin: core.NewBasePlugin(core.PluginOptions{
		Name:  "Disabled",
		Hooks: map[core.Hook]bool{core.HookPermissions: false},
	})}
	if err := plugins.Add(enabled); err != nil {
		t.Fatal(err)
	}
	if err := plugins.Add(disabled); err != nil {
		t.Fatal(err)
	}

	reg := authorization.PluginPermissions(plugins, nil)
	if !reg.Has("tickets.view") {
		t.Fatal("expected tickets.view to be registered")
	}
	if len(reg.All()) != 3 {
		t.Fatalf("len(All) = %d, want 3", len(reg.All()))
	}
	if byGroup := reg.ByGroup(); len(byGroup["Tickets"]) != 3 {
		t.Fatalf("ByGroup[Tickets] = %d, want 3", len(byGroup["Tickets"]))
	}
}

type rbacTicket struct {
	orm.Entity
	ID          int    `orm:"id"`
	RequesterID int    `orm:"requester_id"`
	Subject     string `orm:"subject"`
}

type dummyCtrl struct {
	req *cakehttp.ServerRequest
}

func (d dummyCtrl) Request() *cakehttp.ServerRequest { return d.req }

func TestRolePermissionPolicyRequireAndScope(t *testing.T) {
	ctx := context.Background()
	name := "authz_rbac_test"
	cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "rbac.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(name)
	if err := datasource.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	raw, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*database.Connection)
	for _, stmt := range []string{
		`CREATE TABLE rbac_tickets (id INTEGER PRIMARY KEY AUTOINCREMENT, requester_id INTEGER NOT NULL, subject VARCHAR(100) NOT NULL)`,
		`INSERT INTO rbac_tickets (requester_id, subject) VALUES (1, 'Mine'), (2, 'Theirs')`,
	} {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	tickets := orm.NewTable[rbacTicket](orm.TableConfig{Alias: "RbacTickets", Table: "rbac_tickets", Connection: name})

	policy := authorization.NewRolePermissionPolicy(map[string]map[string]string{
		"admin": {"*": authorization.PermissionScopeAll},
		"user": {
			"tickets.index": authorization.PermissionScopeOwn,
			"tickets.view":  authorization.PermissionScopeOwn,
			"tickets.edit":  authorization.PermissionScopeOwn,
		},
	})

	authorize := authorization.RequirePermission[dummyCtrl, rbacTicket](policy, "tickets", "requester_id")
	scope := authorization.ScopePermission[dummyCtrl, rbacTicket](policy, "tickets", "requester_id")
	// Verify type compatibility with controller.Controller as used by scaffold.Scaffold.
	type scaffoldAuthorizeFn func(context.Context, controller.Controller, string, *rbacTicket) error
	type scaffoldScopeFn func(context.Context, controller.Controller, *orm.Query[rbacTicket]) (*orm.Query[rbacTicket], error)
	var _ scaffoldAuthorizeFn = authorization.RequirePermission[controller.Controller, rbacTicket](policy, "tickets", "requester_id")
	var _ scaffoldScopeFn = authorization.ScopePermission[controller.Controller, rbacTicket](policy, "tickets", "requester_id")

	reqWithUser := func(id int, role string) dummyCtrl {
		hr := httptest.NewRequest(http.MethodGet, "/tickets", nil)
		ident := authentication.NewIdentity(map[string]any{"id": id, "role": role}, authentication.IdentityConfig{})
		req := cakehttp.NewServerRequest(hr).WithAttribute(authorization.DefaultIdentityAttribute, ident)
		return dummyCtrl{req: req}
	}

	user1 := reqWithUser(1, "user")
	admin := reqWithUser(99, "admin")
	guest := dummyCtrl{req: cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/tickets", nil))}

	// Guest rejected with MissingIdentityError.
	var missing *authorization.MissingIdentityError
	if err := authorize(ctx, guest, "index", nil); !errors.As(err, &missing) {
		t.Fatalf("guest authorize err = %v, want MissingIdentityError", err)
	}

	// User1 can view own ticket, denied others' ticket, denied delete.
	ownTicket := &rbacTicket{ID: 1, RequesterID: 1, Subject: "Mine"}
	otherTicket := &rbacTicket{ID: 2, RequesterID: 2, Subject: "Theirs"}
	if err := authorize(ctx, user1, "view", ownTicket); err != nil {
		t.Fatalf("user1 view own: %v", err)
	}
	var forbidden *authorization.ForbiddenError
	if err := authorize(ctx, user1, "view", otherTicket); !errors.As(err, &forbidden) {
		t.Fatalf("user1 view other err = %v, want ForbiddenError", err)
	}
	if err := authorize(ctx, user1, "delete", ownTicket); !errors.As(err, &forbidden) {
		t.Fatalf("user1 delete err = %v, want ForbiddenError", err)
	}

	// Admin wildcard "*" allows everything.
	if err := authorize(ctx, admin, "delete", otherTicket); err != nil {
		t.Fatalf("admin delete: %v", err)
	}

	// ScopePermission filters "own" to requester_id=1 and leaves "all" unfiltered.
	qUser, err := scope(ctx, user1, tickets.Find())
	if err != nil {
		t.Fatal(err)
	}
	userRows, err := qUser.All(ctx)
	if err != nil || len(userRows) != 1 || userRows[0].RequesterID != 1 {
		t.Fatalf("user1 scoped rows = %+v, err=%v", userRows, err)
	}

	qAdmin, err := scope(ctx, admin, tickets.Find())
	if err != nil {
		t.Fatal(err)
	}
	adminRows, err := qAdmin.All(ctx)
	if err != nil || len(adminRows) != 2 {
		t.Fatalf("admin scoped rows = %+v, err=%v", adminRows, err)
	}
}

func TestRolePermissionPolicyDynamicScopeResolver(t *testing.T) {
	ctx := context.Background()
	dbGrants := map[string]map[string]string{
		"sales_lead": {"tickets.view": authorization.PermissionScopeOwn},
	}
	resolverErr := errors.New("role store unavailable")
	failLookup := false

	policy := authorization.NewRolePermissionPolicy(
		map[string]map[string]string{
			"superadmin": {"*": authorization.PermissionScopeAll},
		},
		authorization.WithScopeResolver(func(_ context.Context, identity authentication.Identity, permKey string) (string, bool, error) {
			if failLookup {
				return "", false, resolverErr
			}
			role := ""
			if v := identity.Get("role"); v != nil {
				role = v.(string)
			}
			if sc, ok := dbGrants[role][permKey]; ok {
				return sc, true, nil
			}
			return "", false, nil
		}),
	)

	authorize := authorization.RequirePermission[dummyCtrl, rbacTicket](policy, "tickets", "requester_id")
	mkCtrl := func(id int, role string) dummyCtrl {
		hr := httptest.NewRequest(http.MethodGet, "/tickets", nil)
		ident := authentication.NewIdentity(map[string]any{"id": id, "role": role}, authentication.IdentityConfig{})
		return dummyCtrl{req: cakehttp.NewServerRequest(hr).WithAttribute(authorization.DefaultIdentityAttribute, ident)}
	}

	lead := mkCtrl(1, "sales_lead")
	super := mkCtrl(99, "superadmin")
	own := &rbacTicket{ID: 1, RequesterID: 1}
	other := &rbacTicket{ID: 2, RequesterID: 2}

	// Dynamic role starts with "own" scope.
	if err := authorize(ctx, lead, "view", own); err != nil {
		t.Fatalf("lead view own: %v", err)
	}
	var forbidden *authorization.ForbiddenError
	if err := authorize(ctx, lead, "view", other); !errors.As(err, &forbidden) {
		t.Fatalf("lead view other = %v, want ForbiddenError", err)
	}

	// Runtime role promotion in backing store takes effect immediately without rebuilding policy.
	dbGrants["sales_lead"]["tickets.view"] = authorization.PermissionScopeAll
	if err := authorize(ctx, lead, "view", other); err != nil {
		t.Fatalf("promoted lead view other: %v", err)
	}

	// Static built-in fallback still works when dynamic resolver returns ("", false, nil).
	if err := authorize(ctx, super, "delete", other); err != nil {
		t.Fatalf("superadmin fallback: %v", err)
	}

	// Resolver errors propagate instead of turning into ForbiddenError.
	failLookup = true
	if err := authorize(ctx, lead, "view", own); !errors.Is(err, resolverErr) {
		t.Fatalf("resolver error = %v, want %v", err, resolverErr)
	}
}
