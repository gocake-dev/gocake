package controller_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/routing"
)

// CakesController and its relatives stand in for the controllers of
// CakePHP's test application.
type CakesController struct{ controller.BaseController }

// Index writes its response itself, so it turns automatic rendering off
// (a CakePHP action would return the response).
func (c *CakesController) Index(_ context.Context) error {
	c.DisableAutoRender()
	_, err := c.Response().WriteString("cakes index")
	return err
}

type TestController struct {
	controller.BaseController
	got []string
}

func (c *TestController) Index(_ context.Context, testID, test2ID string) error {
	c.got = []string{testID, test2ID}
	c.DisableAutoRender()
	return nil
}

// Helper is exported but has no action signature, so it is not an action.
func (c *TestController) Helper() string { return "helper" }

type DependenciesController struct{ controller.BaseController }

func (c *DependenciesController) writeJSON(v any) error {
	c.DisableAutoRender()
	return json.NewEncoder(c.Response()).Encode(v)
}

func (c *DependenciesController) RequiredParam(_ context.Context, one string) error {
	return c.writeJSON(map[string]any{"one": one})
}

func (c *DependenciesController) RequiredTyped(_ context.Context, one float64, two int, three bool, four []string) error {
	return c.writeJSON(map[string]any{"one": one, "two": two, "three": three, "four": four})
}

func (c *DependenciesController) Variadic(_ context.Context, args ...string) error {
	return c.writeJSON(map[string]any{"args": args})
}

func (c *DependenciesController) Fails(_ context.Context) error {
	return errors.New("the action failed")
}

func newFactory() *controller.Factory {
	return controller.NewFactory().
		Register("Cakes", func() controller.Controller { return &CakesController{} }).
		Register("Admin/Posts", func() controller.Controller { return &CakesController{} }).
		Register("Admin/Sub/Posts", func() controller.Controller { return &CakesController{} }).
		Register("TestPlugin.TestPlugin", func() controller.Controller { return &CakesController{} }).
		Register("Company/TestPluginThree.Ovens", func() controller.Controller { return &CakesController{} }).
		Register("TestPlugin.Admin/Comments", func() controller.Controller { return &CakesController{} }).
		Register("Test", func() controller.Controller { return &TestController{} }).
		Register("Dependencies", func() controller.Controller { return &DependenciesController{} })
}

func request(p routing.Params) *cakehttp.ServerRequest {
	if p.Pass == nil {
		p.Pass = []string{}
	}
	r := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))
	return r.WithAttribute(routing.ParamsAttribute, &p)
}

// Ports: Controller/ControllerFactoryTest::testApplicationController, Controller/ControllerFactoryTest::testPrefixedAppController, Controller/ControllerFactoryTest::testNestedPrefixedAppController, Controller/ControllerFactoryTest::testPluginController, Controller/ControllerFactoryTest::testVendorPluginController, Controller/ControllerFactoryTest::testPrefixedPluginController
//
// The routing parameters name the controller the way CakePHP names its
// class: plugin, prefix and controller.
func TestFactoryCreate(t *testing.T) {
	f := newFactory()
	for _, p := range []routing.Params{
		{Controller: "Cakes", Action: "index"},
		{Prefix: "Admin", Controller: "Posts", Action: "index"},
		{Prefix: "Admin/Sub", Controller: "Posts", Action: "index"},
		{Plugin: "TestPlugin", Controller: "TestPlugin", Action: "index"},
		{Plugin: "Company/TestPluginThree", Controller: "Ovens", Action: "index"},
		{Plugin: "TestPlugin", Prefix: "Admin", Controller: "Comments", Action: "index"},
	} {
		req := request(p)
		c, err := f.Create(req)
		if err != nil {
			t.Errorf("Create(%+v): %v", p, err)
			continue
		}
		cakes, ok := c.(*CakesController)
		if !ok || cakes.Request() != req || cakes.Name() != p.Controller || cakes.Plugin() != p.Plugin || cakes.Response() == nil {
			t.Errorf("Create(%+v) = %#v", p, c)
		}
	}
}

// Ports: Controller/ControllerFactoryTest::testMissingClassFailure, Controller/ControllerFactoryTest::testSlashedControllerFailure, Controller/ControllerFactoryTest::testAbsoluteReferenceFailure
//
// A controller name from the URL that is not registered, or could not be
// a class name at all, is a 404, never a lookup of something else.
func TestFactoryMissingController(t *testing.T) {
	f := newFactory()
	for _, name := range []string{"Invisible", "Admin/Posts", `TestApp\Controller\CakesController`, "cakes", "", "Cakes.Index"} {
		_, err := f.Create(request(routing.Params{Controller: name, Action: "index"}))
		var missing *controller.MissingControllerError
		if !errors.As(err, &missing) || err.Error() != "Controller class `"+name+"` could not be found." {
			t.Errorf("Create(%q): err = %v", name, err)
			continue
		}
		if missing.Controller != name || cakehttp.ErrorStatus(err) != http.StatusNotFound {
			t.Errorf("Create(%q): %+v, status %d", name, missing, cakehttp.ErrorStatus(err))
		}
	}
}

// Ports: Controller/ControllerTest::testGetActionMissingAction, Controller/ControllerTest::testGetActionBaseMethods, Controller/ControllerTest::testGetActionMethodCasing, Controller/ControllerTest::testIsAction
//
// Only the controller's own action methods can be reached from a URL:
// not the framework's methods (in any case), not a wrongly cased name,
// not an exported helper without the action signature.
func TestGetAction(t *testing.T) {
	f := newFactory()
	c, err := f.Create(request(routing.Params{Controller: "Test", Action: "missing"}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = controller.GetAction(c, "missing")
	var missing *controller.MissingActionError
	if !errors.As(err, &missing) || err.Error() != "Action `TestController::missing()` could not be found, or is not accessible." {
		t.Fatalf("err = %v", err)
	}
	if *missing != (controller.MissingActionError{Controller: "TestController", Action: "missing"}) {
		t.Errorf("attributes = %+v", *missing)
	}
	if cakehttp.ErrorStatus(err) != http.StatusNotFound {
		t.Errorf("status = %d", cakehttp.ErrorStatus(err))
	}
	for _, action := range []string{"redirect", "RETURNER", "Index", "request", "response", "setResponse", "SETRESPONSE", "name", "helper", "baseController", ""} {
		if _, err := controller.GetAction(c, action); err == nil ||
			err.Error() != "Action `TestController::"+action+"()` could not be found, or is not accessible." {
			t.Errorf("GetAction(%q): err = %v", action, err)
		}
		if controller.IsAction(c, action) {
			t.Errorf("IsAction(%q) = true", action)
		}
	}
	if !controller.IsAction(c, "index") {
		t.Error("IsAction(index) = false")
	}
}

// Ports: Controller/ControllerTest::testInvokeActionWithPassedParams, Controller/ControllerFactoryTest::testInvokeInjectParametersRequiredUntyped
//
// Passed arguments reach the action's parameters in order.
func TestInvokeWithPassedParams(t *testing.T) {
	f := newFactory()
	c, err := f.Create(request(routing.Params{Controller: "Test", Action: "index", Pass: []string{"1", "2"}}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := controller.Invoke(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if got := c.(*TestController).got; !reflect.DeepEqual(got, []string{"1", "2"}) {
		t.Errorf("args = %v", got)
	}

	resp, err := f.Handle(request(routing.Params{Controller: "Dependencies", Action: "requiredParam", Pass: []string{"one"}}))
	if err != nil {
		t.Fatal(err)
	}
	if body := strings.TrimSpace(string(resp.Body())); body != `{"one":"one"}` {
		t.Errorf("body = %s", body)
	}
}

// Ports: Controller/ControllerFactoryTest::testInvokeAutoRenderFalse
//
// What the action writes to its response is what the factory returns.
func TestFactoryHandleReturnsResponse(t *testing.T) {
	resp, err := newFactory().Handle(request(routing.Params{Controller: "Cakes", Action: "index"}))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode() != http.StatusOK || string(resp.Body()) != "cakes index" {
		t.Errorf("response = %d %q", resp.StatusCode(), resp.Body())
	}
}

// An error from the action is the factory's error.
func TestFactoryHandleActionError(t *testing.T) {
	_, err := newFactory().Handle(request(routing.Params{Controller: "Dependencies", Action: "fails"}))
	if err == nil || err.Error() != "the action failed" {
		t.Fatalf("err = %v", err)
	}
}

// Ports: Controller/ControllerFactoryTest::testInvokeInjectParametersRequiredMissingUntyped, Controller/ControllerFactoryTest::testInvokeRequiredStringParam
//
// A URL with too few arguments for the action is a 404.
func TestInvokeMissingParameter(t *testing.T) {
	_, err := newFactory().Handle(request(routing.Params{Controller: "Dependencies", Action: "requiredParam"}))
	var invalid *controller.InvalidParameterError
	if !errors.As(err, &invalid) || err.Error() != "Missing passed parameter for argument 1 in action `Dependencies::requiredParam()`." {
		t.Fatalf("err = %v", err)
	}
	if cakehttp.ErrorStatus(err) != http.StatusNotFound {
		t.Errorf("status = %d", cakehttp.ErrorStatus(err))
	}
}

// Ports: Controller/ControllerFactoryTest::testInvokeInjectPassedParametersVariadic, Controller/ControllerFactoryTest::testInvokeInjectPassedParametersSpreadNoParams
//
// A variadic action takes every passed argument, or none.
func TestInvokeVariadic(t *testing.T) {
	for pass, want := range map[string]string{"one,two": `{"args":["one","two"]}`, "": `{"args":[]}`} {
		p := routing.Params{Controller: "Dependencies", Action: "variadic"}
		if pass != "" {
			p.Pass = strings.Split(pass, ",")
		}
		resp, err := newFactory().Handle(request(p))
		if err != nil {
			t.Fatal(err)
		}
		if body := strings.TrimSpace(string(resp.Body())); body != want {
			t.Errorf("pass %q: body = %s, want %s", pass, body, want)
		}
	}
}

// Ports: Controller/ControllerFactoryTest::testInvokePassedParametersCoercion
//
// Passed arguments are converted to the parameter types as CakePHP
// converts them, so an action can take an int id.
func TestInvokeCoercion(t *testing.T) {
	for _, c := range []struct {
		pass []string
		want string
	}{
		{[]string{"1.0", "2", "0", "8,9"}, `{"four":["8","9"],"one":1,"three":false,"two":2}`},
		{[]string{"1.0", "0", "0", ""}, `{"four":[],"one":1,"three":false,"two":0}`},
		{[]string{"1.0", "-1", "0", ""}, `{"four":[],"one":1,"three":false,"two":-1}`},
		{[]string{" 007 ", "007", "1", "a"}, `{"four":["a"],"one":7,"three":true,"two":7}`},
	} {
		resp, err := newFactory().Handle(request(routing.Params{Controller: "Dependencies", Action: "requiredTyped", Pass: c.pass}))
		if err != nil {
			t.Fatalf("pass %v: %v", c.pass, err)
		}
		if body := strings.TrimSpace(string(resp.Body())); body != c.want {
			t.Errorf("pass %v: body = %s, want %s", c.pass, body, c.want)
		}
	}
}

// Ports: Controller/ControllerFactoryTest::testInvokePassedParametersUnsupportedFloatCoercion, Controller/ControllerFactoryTest::testInvokePassedParametersUnsupportedIntCoercion, Controller/ControllerFactoryTest::testInvokePassedParametersUnsupportedBoolCoercion
//
// An argument that does not convert is a 404 naming the argument, not a
// zero value passed on silently.
func TestInvokeCoercionFailure(t *testing.T) {
	for _, c := range []struct {
		pass []string
		want string
	}{
		{[]string{"true", "2", "1", ""}, "Unable to coerce `true` to `float` for argument 1 in action `Dependencies::requiredTyped()`."},
		{[]string{"1", "2.0", "1", ""}, "Unable to coerce `2.0` to `int` for argument 2 in action `Dependencies::requiredTyped()`."},
		{[]string{"1", "1", "true", ""}, "Unable to coerce `true` to `bool` for argument 3 in action `Dependencies::requiredTyped()`."},
		{[]string{"1", "99999999999999999999", "1", ""}, "Unable to coerce `99999999999999999999` to `int` for argument 2 in action `Dependencies::requiredTyped()`."},
		{[]string{"1e999", "1", "1", ""}, "Unable to coerce `1e999` to `float` for argument 1 in action `Dependencies::requiredTyped()`."},
	} {
		_, err := newFactory().Handle(request(routing.Params{Controller: "Dependencies", Action: "requiredTyped", Pass: c.pass}))
		var invalid *controller.InvalidParameterError
		if !errors.As(err, &invalid) || err.Error() != c.want {
			t.Errorf("pass %v: err = %v, want %s", c.pass, err, c.want)
		}
	}
}

// Registering is start-up code: mistakes panic.
func TestRegisterPanics(t *testing.T) {
	for name, fn := range map[string]func(){
		"invalid name": func() {
			controller.NewFactory().Register("cakes", func() controller.Controller { return &CakesController{} })
		},
		"nil":       func() { controller.NewFactory().Register("Cakes", nil) },
		"duplicate": func() { newFactory().Register("Cakes", func() controller.Controller { return &CakesController{} }) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			fn()
		}()
	}
}

func TestFactoryNamesAndInspect(t *testing.T) {
	f := controller.NewFactory().
		Register("Users", func() controller.Controller { return &CakesController{} }).
		Register("Admin/Test", func() controller.Controller { return &TestController{} })

	if names := f.Names(); !slices.Equal(names, []string{"Admin/Test", "Users"}) {
		t.Fatalf("Names = %v", names)
	}
	infos := f.Inspect()
	if len(infos) != 2 || infos[0].Name != "Admin/Test" || infos[0].Prefix != "Admin" || infos[1].Name != "Users" {
		t.Fatalf("Inspect = %+v", infos)
	}
	if !slices.Equal(infos[1].Actions, []string{"index"}) {
		t.Fatalf("Users actions = %v", infos[1].Actions)
	}
}
