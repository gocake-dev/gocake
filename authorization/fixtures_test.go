package authorization_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"reflect"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
)

// Test ORM entities mirroring reference/authorization/tests/test_app/TestApp/Model/Entity/.
type article struct {
	orm.Entity
	ID         int
	UserID     int
	Visibility string
}

type subDirWidget struct {
	orm.Entity
	ID int
}

func (*subDirWidget) PolicyNamespace() string { return "TestApp" }
func (*subDirWidget) PolicyName() string      { return "SubDir/Widget" }

type pluginBookmark struct {
	orm.Entity
	ID int
}

func (*pluginBookmark) PolicyNamespace() string { return "TestPlugin" }
func (*pluginBookmark) PolicyName() string      { return "Bookmark" }

type pluginTag struct {
	orm.Entity
	ID int
}

func (*pluginTag) PolicyNamespace() string { return "TestPlugin" }
func (*pluginTag) PolicyName() string      { return "Tag" }

// fakeEntity does NOT embed orm.Entity (mirrors TestApp\Model\Entity\FakeEntity).
type fakeEntity struct {
	Name string
}

// testService is an unrelated dependency for DI container tests.
type testService struct {
	allow bool
}

// Test tables / repositories mirroring TestApp/Model/Table/.
type articlesTable struct {
	*orm.Table[article]
}

func newArticlesTable() *articlesTable {
	t := orm.NewTable[article](orm.TableConfig{
		Alias:         "Articles",
		RegistryAlias: "Articles",
		Table:         "articles",
	})
	return &articlesTable{Table: t}
}

type subDirWidgetsTable struct {
	*orm.Table[subDirWidget]
}

func newSubDirWidgetsTable() *subDirWidgetsTable {
	t := orm.NewTable[subDirWidget](orm.TableConfig{
		Alias:         "Widgets",
		RegistryAlias: "SubDir/Widgets",
		Table:         "widgets",
	})
	return &subDirWidgetsTable{Table: t}
}

type unknownRepo struct{}

func (*unknownRepo) Alias() string        { return "Unknown" }
func (*unknownRepo) HasField(string) bool { return false }

// fakeQuery implements repositoryQuery and captures Where calls (like PHP's mocked QueryInterface).
type fakeQuery struct {
	repo       datasource.Repository
	whereCalls []map[string]any
}

func (q *fakeQuery) Repository() datasource.Repository { return q.repo }
func (q *fakeQuery) Where(cond map[string]any) *fakeQuery {
	q.whereCalls = append(q.whereCalls, cond)
	return q
}

// articlePolicy mirrors TestApp\Policy\ArticlePolicy.
type articlePolicy struct {
	service *testService
}

func (p *articlePolicy) Can(_ context.Context, user authentication.Identity, action string, resource any, args ...any) (authorization.Result, error) {
	art, _ := resource.(*article)
	switch action {
	case "add":
		return authorization.NewResult(user != nil && user.Get("role") == "admin"), nil
	case "edit":
		if user == nil || art == nil {
			return authorization.NewResult(false), nil
		}
		role, _ := user.Get("role").(string)
		if role == "admin" || role == "author" {
			return authorization.NewResult(true), nil
		}
		uid, _ := user.Get("id").(int)
		return authorization.NewResult(art.UserID == uid), nil
	case "modify":
		if user == nil || art == nil {
			return authorization.NewResult(false), nil
		}
		role, _ := user.Get("role").(string)
		if role == "admin" || role == "author" {
			return authorization.NewResult(true), nil
		}
		uid, _ := user.Get("id").(int)
		return authorization.NewResult(art.UserID == uid), nil
	case "delete":
		if user == nil || art == nil {
			return authorization.NewResult(false), nil
		}
		uid, _ := user.Get("id").(int)
		return authorization.NewResult(user.Get("role") == "admin" || art.UserID == uid), nil
	case "view":
		if art != nil && art.Visibility != "public" && user == nil {
			return authorization.NewResult(false), nil
		}
		return authorization.NewResult(true), nil
	case "publish":
		if art != nil && art.Visibility == "public" {
			return authorization.NewResult(false, "public"), nil
		}
		uid, _ := user.Get("id").(int)
		return authorization.NewResult(art != nil && art.UserID == uid), nil
	case "withService":
		if len(args) > 0 {
			if fn, ok := args[0].(func() bool); ok {
				return authorization.NewResult(fn()), nil
			}
		}
		return authorization.NewResult(false), nil
	case "withInjectedService":
		return authorization.NewResult(p.service != nil && p.service.allow), nil
	default:
		return authorization.Result{}, &authorization.MissingMethodError{Action: action, Policy: p}
	}
}

func (p *articlePolicy) ApplyScope(_ context.Context, user authentication.Identity, action string, resource any, _ ...any) (any, error) {
	switch action {
	case "index":
		if art, ok := resource.(*article); ok && user != nil {
			if uid, ok := user.Get("id").(int); ok {
				art.UserID = uid
			}
			return art, nil
		}
		return resource, nil
	default:
		return nil, &authorization.MissingMethodError{Action: action, Policy: p, Scope: true}
	}
}

// articlesTablePolicy mirrors TestApp\Policy\ArticlesTablePolicy.
type articlesTablePolicy struct{}

func (p *articlesTablePolicy) Can(_ context.Context, user authentication.Identity, action string, _ any, _ ...any) (authorization.Result, error) {
	if user == nil {
		return authorization.NewResult(false), nil
	}
	switch action {
	case "index":
		ok, _ := user.Get("can_index").(bool)
		return authorization.NewResult(ok), nil
	case "edit", "modify":
		ok, _ := user.Get("can_edit").(bool)
		return authorization.NewResult(ok), nil
	default:
		return authorization.Result{}, &authorization.MissingMethodError{Action: action, Policy: p}
	}
}

func (p *articlesTablePolicy) ApplyScope(_ context.Context, user authentication.Identity, action string, resource any, args ...any) (any, error) {
	q, ok := resource.(*fakeQuery)
	if !ok {
		return nil, errors.New("expected *fakeQuery")
	}
	switch action {
	case "edit":
		if user == nil {
			return q.Where(map[string]any{"visibility": "public"}), nil
		}
		return q.Where(map[string]any{"user_id": user.Get("id")}), nil
	case "modify":
		return q.Where(map[string]any{"identity_id": user.Get("id")}), nil
	case "additionalArguments":
		cond := map[string]any{"identity_id": user.Get("id")}
		if len(args) > 0 {
			cond["firstArg"] = args[0]
		}
		if len(args) > 1 {
			cond["secondArg"] = args[1]
		}
		return q.Where(cond), nil
	default:
		return nil, &authorization.MissingMethodError{Action: action, Policy: p, Scope: true}
	}
}

type subDirWidgetPolicy struct{}

func (*subDirWidgetPolicy) Can(context.Context, authentication.Identity, string, any, ...any) (authorization.Result, error) {
	return authorization.NewResult(true), nil
}

type subDirWidgetsTablePolicy struct{}

func (*subDirWidgetsTablePolicy) Can(context.Context, authentication.Identity, string, any, ...any) (authorization.Result, error) {
	return authorization.NewResult(true), nil
}

type pluginTagPolicy struct{}

func (*pluginTagPolicy) Can(context.Context, authentication.Identity, string, any, ...any) (authorization.Result, error) {
	return authorization.NewResult(true), nil
}

type overridePluginTagPolicy struct{}

func (*overridePluginTagPolicy) Can(context.Context, authentication.Identity, string, any, ...any) (authorization.Result, error) {
	return authorization.NewResult(true), nil
}

type pluginBookmarkPolicy struct{}

func (*pluginBookmarkPolicy) Can(context.Context, authentication.Identity, string, any, ...any) (authorization.Result, error) {
	return authorization.NewResult(true), nil
}

type appBookmarkOverridePolicy struct{}

func (*appBookmarkOverridePolicy) Can(context.Context, authentication.Identity, string, any, ...any) (authorization.Result, error) {
	return authorization.NewResult(true), nil
}

type fakeEntityPolicy struct{}

func (*fakeEntityPolicy) Can(context.Context, authentication.Identity, string, any, ...any) (authorization.Result, error) {
	return authorization.NewResult(true), nil
}

// requestTestPolicy mirrors TestApp\Policy\RequestPolicy (implements RequestPolicy and Policy).
type requestTestPolicy struct{}

func (*requestTestPolicy) CanAccess(_ context.Context, _ authentication.Identity, req *cakehttp.ServerRequest) (authorization.Result, error) {
	p, ok := routing.RequestParams(req)
	allowed := ok && p.Controller == "Articles" && p.Action == "index"
	return authorization.NewResult(allowed), nil
}

func (p *requestTestPolicy) Can(ctx context.Context, user authentication.Identity, action string, resource any, _ ...any) (authorization.Result, error) {
	req, ok := resource.(*cakehttp.ServerRequest)
	if !ok {
		return authorization.Result{}, errors.New("expected *cakehttp.ServerRequest")
	}
	switch action {
	case "access":
		return p.CanAccess(ctx, user, req)
	case "enter":
		params, ok := routing.RequestParams(req)
		if ok && params.Controller == "Articles" && params.Action == "index" {
			return authorization.NewResult(true), nil
		}
		return authorization.NewResult(false, "wrong action"), nil
	default:
		return authorization.Result{}, &authorization.MissingMethodError{Action: action, Policy: p}
	}
}

// suppressHandler mirrors TestApp\Middleware\UnauthorizedHandler\SuppressHandler.
type suppressHandler struct{}

func (suppressHandler) Handle(error, *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return cakehttp.NewResponse(), nil
}

// testController embeds controller.BaseController and implements authorization.TableFetcher.
type testController struct {
	controller.BaseController
	table any
}

func (c *testController) FetchTable() (any, error) { return c.table, nil }

func newTestRequest(method, target string) *cakehttp.ServerRequest {
	r := httptest.NewRequest(method, "http://localhost"+target, nil)
	return cakehttp.NewServerRequest(r)
}

func newTestIdentity(data any) *authentication.DataIdentity {
	return authentication.NewIdentity(data, authentication.IdentityConfig{})
}

func newDefaultOrmResolver() *authorization.OrmResolver {
	r := authorization.NewOrmResolver(authorization.OrmResolverConfig{AppNamespace: "TestApp"})
	_ = r.RegisterPolicyClass("TestApp", "Article", reflect.TypeFor[articlePolicy]())
	_ = r.RegisterEntityName(reflect.TypeFor[article](), "TestApp", "Article")
	_ = r.RegisterPolicyClass("TestApp", "SubDir/Widget", reflect.TypeFor[subDirWidgetPolicy]())
	_ = r.RegisterPolicyClass("TestApp", "ArticlesTable", reflect.TypeFor[articlesTablePolicy]())
	_ = r.RegisterTableName(reflect.TypeFor[articlesTable](), "TestApp", "ArticlesTable")
	_ = r.RegisterPolicyClass("TestApp", "SubDir/WidgetsTable", reflect.TypeFor[subDirWidgetsTablePolicy]())
	_ = r.RegisterTableName(reflect.TypeFor[subDirWidgetsTable](), "TestApp", "SubDir/WidgetsTable")
	_ = r.RegisterPolicyClass("TestPlugin", "Tag", reflect.TypeFor[pluginTagPolicy]())
	_ = r.RegisterPolicyClass("OverridePlugin", "Tag", reflect.TypeFor[overridePluginTagPolicy]())
	_ = r.RegisterPolicyClass("TestPlugin", "Bookmark", reflect.TypeFor[pluginBookmarkPolicy]())
	_ = r.RegisterPolicyClass("TestApp", "TestPlugin/Bookmark", reflect.TypeFor[appBookmarkOverridePolicy]())
	_ = r.RegisterPolicyClass("TestApp", "FakeEntity", reflect.TypeFor[fakeEntityPolicy]())
	return r
}
