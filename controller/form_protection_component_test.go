package controller_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
)

func newCLISession(t *testing.T) *cakehttp.Session {
	t.Helper()
	h := cakehttp.NewMemorySessionHandler()
	if err := h.Write(context.Background(), "cli", []byte("{}"), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatal(err)
	}
	return cakehttp.NewSession(context.Background(), cakehttp.SessionConfig{Handler: h}, "cli")
}

func setupFormProtectionEnv(t *testing.T) (*PostsController, *controller.FormProtectionComponent) {
	t.Helper()
	prevSalt, _ := utility.Salt()
	utility.SetSalt("foo!")
	prevDebug := core.AppConfig().Read("debug")
	if err := core.AppConfig().Write("debug", true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if prevSalt != "" {
			utility.SetSalt(prevSalt)
		}
		_ = core.AppConfig().Write("debug", prevDebug)
	})

	sess := newCLISession(t)
	hr := httptest.NewRequest(http.MethodPost, "/articles/index", nil)
	req := cakehttp.NewServerRequest(hr).
		WithSession(sess).
		WithAttribute(routing.ParamsAttribute, &routing.Params{
			Controller: "Articles",
			Action:     "index",
		})
	c := &PostsController{}
	if err := controller.InitController(c, req, "Articles"); err != nil {
		t.Fatal(err)
	}
	comp, err := c.LoadComponent("FormProtection", nil)
	if err != nil {
		t.Fatal(err)
	}
	return c, comp.(*controller.FormProtectionComponent)
}

func hmacSHA1Hex(msg, salt string) string {
	mac := hmac.New(sha1.New, []byte(salt))
	_, _ = mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}

func encodeDebugJSON(t *testing.T, action string, fields any, unlocked []string) string {
	t.Helper()
	raw, err := json.Marshal([]any{action, fields, unlocked})
	if err != nil {
		t.Fatal(err)
	}
	return utility.URLEncode(string(raw))
}

// Ports: Controller/Component/FormProtectionComponentTest::testConstructorSettingProperties
// Passing configuration settings to NewFormProtectionComponent stores them in the component config.
func TestFormProtectionConstructorConfig(t *testing.T) {
	c, _ := setupFormProtectionEnv(t)
	settings := map[string]any{
		"requireSecure": []string{"update_account"},
		"validate":      false,
	}
	fp, err := controller.NewFormProtectionComponent(c.Components(), settings)
	if err != nil {
		t.Fatal(err)
	}
	if got := fp.GetConfig("validate"); got != false {
		t.Errorf("validate = %v, want false", got)
	}
	if got, ok := fp.GetConfig("requireSecure").([]string); !ok || !slices.Equal(got, []string{"update_account"}) {
		t.Errorf("requireSecure = %#v, want [update_account]", fp.GetConfig("requireSecure"))
	}
}

// Ports: Controller/Component/FormProtectionComponentTest::testValidation, Controller/Component/FormProtectionComponentTest::testValidationWithBaseUrl
// Valid form tokens pass startup validation for both root and base-path mounted URLs.
func TestFormProtectionValidation(t *testing.T) {
	c, fp := setupFormProtectionEnv(t)

	fields := "4697b45f7f430ff3ab73018c20f315eecb0ba5a6%3AModel.valid"
	c.SetRequest(c.Request().WithParsedBody(map[string]any{
		"Model": map[string]any{"username": "nate", "password": "foo", "valid": "0"},
		"_Token": map[string]any{
			"fields":   fields,
			"unlocked": "",
			"debug":    "",
		},
	}))
	e := event.New("Controller.startup", c, nil)
	if err := fp.Startup(context.Background(), e); err != nil {
		t.Fatalf("valid token failed: %v", err)
	}
	if e.Result() != nil {
		t.Errorf("result = %v, want nil", e.Result())
	}

	// With base URL /subfolder
	sess := newCLISession(t)
	hr := httptest.NewRequest(http.MethodPost, "/articles/index", nil)
	req := cakehttp.NewServerRequest(hr).
		WithSession(sess).
		WithAttribute(routing.BaseAttribute, "/subfolder").
		WithAttribute(routing.ParamsAttribute, &routing.Params{
			Controller: "Articles",
			Action:     "index",
		})
	c.SetRequest(req)

	debugStr := encodeDebugJSON(t, "/subfolder/articles/index", map[string]any{"id": "1"}, []string{})
	digest := hmacSHA1Hex(`/subfolder/articles/indexa:1:{s:2:"id";s:1:"1";}cli`, "foo!") + utility.URLEncode(":id")
	c.SetRequest(c.Request().WithParsedBody(map[string]any{
		"id": "1",
		"_Token": map[string]any{
			"fields":   digest,
			"unlocked": "",
			"debug":    debugStr,
		},
	}))
	e = event.New("Controller.startup", c, nil)
	if err := fp.Startup(context.Background(), e); err != nil {
		t.Fatalf("valid token with base URL failed: %v", err)
	}
}

// Ports: Controller/Component/FormProtectionComponentTest::testValidationOnGetWithData, Controller/Component/FormProtectionComponentTest::testValidationNoSession, Controller/Component/FormProtectionComponentTest::testValidationEmptyForm, Controller/Component/FormProtectionComponentTest::testValidationFailTampering
// Missing tokens, GET requests carrying parsed body data, wrong session hashes, and tampered locked values all fail with a 400 FormProtectionError.
func TestFormProtectionValidationFailures(t *testing.T) {
	// GET with parsed body data
	t.Run("get with data", func(t *testing.T) {
		c, fp := setupFormProtectionEnv(t)
		debugStr := encodeDebugJSON(t, "some-action", []any{}, []string{})
		c.SetRequest(c.Request().
			WithMethod(http.MethodGet).
			WithData("Model", map[string]any{"username": "nate", "password": "foo", "valid": "0"}).
			WithData("_Token", map[string]any{
				"fields":   "an-invalid-token",
				"unlocked": "",
				"debug":    debugStr,
			}))
		err := fp.Startup(context.Background(), event.New("Controller.startup", c, nil))
		var fpErr *controller.FormProtectionError
		if !errors.As(err, &fpErr) || cakehttp.ErrorStatus(err) != http.StatusBadRequest {
			t.Fatalf("err = %v, want 400 FormProtectionError", err)
		}
	})

	// Mismatched session / unexpected fields
	t.Run("no session", func(t *testing.T) {
		c, fp := setupFormProtectionEnv(t)
		debugStr := encodeDebugJSON(t, "/articles/index", []any{}, []string{})
		c.SetRequest(c.Request().WithParsedBody(map[string]any{
			"Model": map[string]any{"username": "nate", "password": "foo", "valid": "0"},
			"_Token": map[string]any{
				"fields":   "a5475372b40f6e3ccbf9f8af191f20e1642fd877%3AModel.valid",
				"unlocked": "",
				"debug":    debugStr,
			},
		}))
		err := fp.Startup(context.Background(), event.New("Controller.startup", c, nil))
		var fpErr *controller.FormProtectionError
		if !errors.As(err, &fpErr) {
			t.Fatalf("err = %v, want FormProtectionError", err)
		}
		want := "Unexpected field `Model.password` in POST data, Unexpected field `Model.username` in POST data"
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want substring %q", err.Error(), want)
		}
	})

	// Empty POST form
	t.Run("empty form", func(t *testing.T) {
		c, fp := setupFormProtectionEnv(t)
		c.SetRequest(c.Request().WithMethod(http.MethodPost).WithParsedBody(map[string]any{}))
		err := fp.Startup(context.Background(), event.New("Controller.startup", c, nil))
		var fpErr *controller.FormProtectionError
		if !errors.As(err, &fpErr) || err.Error() != "`_Token` was not found in request data." {
			t.Fatalf("err = %v, want missing _Token error", err)
		}
	})

	// Tampered locked field
	t.Run("tampering", func(t *testing.T) {
		c, fp := setupFormProtectionEnv(t)
		locked := map[string]any{"Model.hidden": "value", "Model.id": "1"}
		debugStr := encodeDebugJSON(t, "/articles/index", locked, []string{})
		digest := hmacSHA1Hex(`/articles/indexa:2:{s:12:"Model.hidden";s:5:"value";s:8:"Model.id";s:1:"1";}cli`, "foo!") +
			utility.URLEncode(":Model.hidden|Model.id")

		c.SetRequest(c.Request().WithParsedBody(map[string]any{
			"Model": map[string]any{"hidden": "tampered", "id": "1"},
			"_Token": map[string]any{
				"fields":   digest,
				"unlocked": "",
				"debug":    debugStr,
			},
		}))
		err := fp.Startup(context.Background(), event.New("Controller.startup", c, nil))
		var fpErr *controller.FormProtectionError
		if !errors.As(err, &fpErr) {
			t.Fatalf("err = %v, want FormProtectionError", err)
		}
		want := "Tampered field `Model.hidden` in POST data (expected value `value` but found `tampered`)"
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want substring %q", err.Error(), want)
		}
	})
}

// Ports: Controller/Component/FormProtectionComponentTest::testValidationUnlockedFieldsMismatch, Controller/Component/FormProtectionComponentTest::testValidationUnlockedFieldsSuccess
// Configured unlockedFields must match the unlocked list baked into the token; matching lists pass and mismatched ones fail.
func TestFormProtectionUnlockedFields(t *testing.T) {
	t.Run("mismatch", func(t *testing.T) {
		c, fp := setupFormProtectionEnv(t)
		debugStr := encodeDebugJSON(t, "/articles/index", []string{"open", "title"}, []string{""})
		digest := hmacSHA1Hex(`/articles/indexa:2:{i:0;s:4:"open";i:1;s:5:"title";}cli`, "foo!")
		c.SetRequest(c.Request().WithParsedBody(map[string]any{
			"open":  "yes",
			"title": "yay",
			"_Token": map[string]any{
				"fields":   digest,
				"unlocked": "",
				"debug":    debugStr,
			},
		}))
		_ = fp.ReplaceConfig(map[string]any{"unlockedFields": []string{"open"}})
		err := fp.Startup(context.Background(), event.New("Controller.startup", c, nil))
		var fpErr *controller.FormProtectionError
		if !errors.As(err, &fpErr) || !strings.Contains(err.Error(), "Missing unlocked field") {
			t.Fatalf("err = %v, want Missing unlocked field FormProtectionError", err)
		}
	})

	t.Run("success", func(t *testing.T) {
		c, fp := setupFormProtectionEnv(t)
		debugStr := encodeDebugJSON(t, "/articles/index", []string{"title"}, []string{"open"})
		digest := hmacSHA1Hex(`/articles/indexa:1:{i:0;s:5:"title";}opencli`, "foo!")
		c.SetRequest(c.Request().WithParsedBody(map[string]any{
			"title": "yay",
			"open":  "yes",
			"_Token": map[string]any{
				"fields":   digest,
				"unlocked": "open",
				"debug":    debugStr,
			},
		}))
		_ = fp.ReplaceConfig(map[string]any{"unlockedFields": []string{"open"}})
		e := event.New("Controller.startup", c, nil)
		if err := fp.Startup(context.Background(), e); err != nil {
			t.Fatalf("unlocked fields success failed: %v", err)
		}
		if e.Result() != nil {
			t.Errorf("result = %v, want nil", e.Result())
		}
	})
}

// Ports: Controller/Component/FormProtectionComponentTest::testCallbackReturnResponse, Controller/Component/FormProtectionComponentTest::testCallbackThrowsException
// validationFailureCallback can intercept a failed check to return a custom response on the event or propagate a different error.
func TestFormProtectionFailureCallbacks(t *testing.T) {
	t.Run("return response", func(t *testing.T) {
		c, fp := setupFormProtectionEnv(t)
		_ = fp.ReplaceConfig(map[string]any{
			"validationFailureCallback": controller.FormProtectionFailureCallback(func(_ *controller.FormProtectionError) (*cakehttp.Response, error) {
				return cakehttp.NewResponse().SetBody("from callback"), nil
			}),
		})
		c.SetRequest(c.Request().WithMethod(http.MethodPost).WithParsedBody(map[string]any{}))
		e := event.New("Controller.startup", c, nil)
		if err := fp.Startup(context.Background(), e); err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		resp, ok := e.Result().(*cakehttp.Response)
		if !ok || string(resp.Body()) != "from callback" {
			t.Errorf("event result = %#v, want response with body 'from callback'", e.Result())
		}
	})

	t.Run("return error", func(t *testing.T) {
		c, fp := setupFormProtectionEnv(t)
		_ = fp.ReplaceConfig(map[string]any{
			"validationFailureCallback": controller.FormProtectionFailureCallback(func(_ *controller.FormProtectionError) (*cakehttp.Response, error) {
				return nil, cakehttp.NewNotFoundError("error description")
			}),
		})
		c.SetRequest(c.Request().WithParsedBody(map[string]any{"0": "data"}))
		err := fp.Startup(context.Background(), event.New("Controller.startup", c, nil))
		var httpErr *cakehttp.HTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode() != http.StatusNotFound || err.Error() != "error description" {
			t.Fatalf("err = %v, want 404 'error description'", err)
		}
	})
}

// Ports: Controller/Component/FormProtectionComponentTest::testUnlockedActions
// Actions listed in unlockedActions skip form token validation completely.
func TestFormProtectionUnlockedActions(t *testing.T) {
	c, fp := setupFormProtectionEnv(t)
	c.SetRequest(c.Request().WithParsedBody(map[string]any{"0": "data"}))
	_ = fp.ReplaceConfig(map[string]any{"unlockedActions": []string{"index"}})

	e := event.New("Controller.startup", c, nil)
	if err := fp.Startup(context.Background(), e); err != nil {
		t.Fatalf("unlocked action failed: %v", err)
	}
	if e.Result() != nil {
		t.Errorf("result = %v, want nil", e.Result())
	}
}

// Ports: Controller/Component/FormProtectionComponentTest::testSettingTokenDataAsRequestAttribute, Controller/Component/FormProtectionComponentTest::testClearingOfTokenFromRequestData
// Startup attaches formTokenData to the request for helpers and strips _Token from parsed body data.
func TestFormProtectionTokenAttributeAndCleanup(t *testing.T) {
	c, fp := setupFormProtectionEnv(t)
	c.SetRequest(c.Request().WithMethod(http.MethodGet))
	if err := fp.Startup(context.Background(), event.New("Controller.startup", c, nil)); err != nil {
		t.Fatal(err)
	}
	raw, ok := c.Request().Attribute("formTokenData")
	if !ok {
		t.Fatal("formTokenData attribute missing")
	}
	tokenData, ok := raw.(map[string]any)
	if !ok || !reflect.DeepEqual(tokenData["unlockedFields"], []string{}) {
		t.Errorf("formTokenData = %#v, want unlockedFields=[]string{}", raw)
	}

	c.SetRequest(c.Request().WithParsedBody(map[string]any{"_Token": "data"}))
	_ = fp.ReplaceConfig(map[string]any{"validate": false})
	if err := fp.Startup(context.Background(), event.New("Controller.startup", c, nil)); err != nil {
		t.Fatal(err)
	}
	if body := c.Request().ParsedBody(); len(body) != 0 {
		t.Errorf("ParsedBody after startup = %#v, want empty", body)
	}
}

// Ports: Controller/Component/FormProtectionComponentTest::testUnlockActions, Controller/Component/FormProtectionComponentTest::testUnlockFields
// UnlockActions and UnlockFields merge into existing lists by default and replace them when merge is false.
func TestFormProtectionUnlockHelpers(t *testing.T) {
	_, fp := setupFormProtectionEnv(t)

	fp.UnlockActions([]string{"index"})
	if got := fp.GetConfig("unlockedActions"); !reflect.DeepEqual(got, []string{"index"}) {
		t.Errorf("after first unlockActions = %#v", got)
	}
	fp.UnlockActions([]string{"view", "add"})
	if got := fp.GetConfig("unlockedActions"); !reflect.DeepEqual(got, []string{"index", "view", "add"}) {
		t.Errorf("after merge unlockActions = %#v", got)
	}
	fp.UnlockActions([]string{"edit"}, false)
	if got := fp.GetConfig("unlockedActions"); !reflect.DeepEqual(got, []string{"edit"}) {
		t.Errorf("after replace unlockActions = %#v", got)
	}

	fp.UnlockFields([]string{"csrf_token"})
	if got := fp.GetConfig("unlockedFields"); !reflect.DeepEqual(got, []string{"csrf_token"}) {
		t.Errorf("after first unlockFields = %#v", got)
	}
	fp.UnlockFields([]string{"debug", "dynamic_field"})
	if got := fp.GetConfig("unlockedFields"); !reflect.DeepEqual(got, []string{"csrf_token", "debug", "dynamic_field"}) {
		t.Errorf("after merge unlockFields = %#v", got)
	}
	fp.UnlockFields([]string{"new_field"}, false)
	if got := fp.GetConfig("unlockedFields"); !reflect.DeepEqual(got, []string{"new_field"}) {
		t.Errorf("after replace unlockFields = %#v", got)
	}
}
