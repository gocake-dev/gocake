package controller_test

import (
	"errors"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
)

func newFlash(t *testing.T) (*controller.FlashComponent, *cakehttp.Session) {
	t.Helper()
	req := cakehttp.NewServerRequest(httptest.NewRequest("GET", "/", nil))
	return controller.NewFlashComponent(req), req.Session()
}

func entry(message, element string, params map[string]any) map[string]any {
	if params == nil {
		params = map[string]any{}
	}
	return map[string]any{"message": message, "key": "flash", "element": element, "params": params}
}

func wantFlash(t *testing.T, s *cakehttp.Session, want ...map[string]any) {
	t.Helper()
	list := make([]any, len(want))
	for i, w := range want {
		list[i] = w
	}
	if got := s.Read("Flash.flash"); !reflect.DeepEqual(got, list) {
		t.Fatalf("Flash.flash =\n %#v\nwant\n %#v", got, list)
	}
}

// Ports: Controller/Component/FlashComponentTest::testSet, Controller/Component/FlashComponentTest::testSetWithComponentConfiguration
// A controller queues a message for the next page; the component's
// configuration is the default of every message.
func TestFlashComponentSet(t *testing.T) {
	f, s := newFlash(t)
	f.Set("This is a test message")
	f.Set("This is a test message", cakehttp.FlashOptions{Element: "test", Params: map[string]any{"foo": "bar"}})
	f.Set("This is a test message", cakehttp.FlashOptions{Element: "MyPlugin.alert"})
	wantFlash(t, s,
		entry("This is a test message", "flash/default", nil),
		entry("This is a test message", "flash/test", map[string]any{"foo": "bar"}),
		entry("This is a test message", "MyPlugin.flash/alert", nil))

	f, s = newFlash(t)
	f.SetConfig(cakehttp.FlashOptions{Element: "test"})
	f.Set("This is a test message")
	wantFlash(t, s, entry("This is a test message", "flash/test", nil))
	if f.Config().Element != "test" {
		t.Fatal("Config does not return the configuration")
	}
}

// Ports: Controller/Component/FlashComponentTest::testDuplicateIgnored, Controller/Component/FlashComponentTest::testSetEscape, Controller/Component/FlashComponentTest::testSetWithClear, Controller/Component/FlashComponentTest::testCallWithClear
// The component's options are FlashMessage's: duplicates, escaping and
// clearing behave the same from a controller.
func TestFlashComponentOptions(t *testing.T) {
	f, s := newFlash(t)
	f.SetConfig(cakehttp.FlashOptions{NoDuplicate: true})
	f.Set("This test message should appear once only")
	f.Set("This test message should appear once only")
	wantFlash(t, s, entry("This test message should appear once only", "flash/default", nil))

	f, s = newFlash(t)
	f.Set("This is a <b>test</b> message", cakehttp.FlashOptions{NoEscape: true, Params: map[string]any{"foo": "bar"}})
	wantFlash(t, s, entry("This is a <b>test</b> message", "flash/default", map[string]any{"foo": "bar", "escape": false}))

	f, s = newFlash(t)
	f.Set("This is a test message")
	f.Set("This is another test message", cakehttp.FlashOptions{Clear: true})
	wantFlash(t, s, entry("This is another test message", "flash/default", nil))
	f.Success("It worked")
	f.Success("It worked too", cakehttp.FlashOptions{Clear: true})
	wantFlash(t, s, entry("It worked too", "flash/success", nil))
}

// Ports: Controller/Component/FlashComponentTest::testSetWithException
// An error shown to the user keeps its status as the code param.
func TestFlashComponentSetError(t *testing.T) {
	f, s := newFlash(t)
	f.SetError(cakehttp.NewNotFoundError("This is a test message"))
	wantFlash(t, s, entry("This is a test message", "flash/error", map[string]any{"code": 404}))
	f, s = newFlash(t)
	f.SetError(errors.New("plain"))
	wantFlash(t, s, entry("plain", "flash/error", map[string]any{"code": nil}))
}

// Ports: Controller/Component/FlashComponentTest::testCall
// A method name picks the element; the Plugin option names its plugin.
func TestFlashComponentCall(t *testing.T) {
	f, s := newFlash(t)
	f.Success("It worked")
	f.Error("It did not work", cakehttp.FlashOptions{Element: "error_thing"})
	f.Success("It worked", cakehttp.FlashOptions{Plugin: "MyPlugin"})
	f.Call("myCustom", "Custom")
	f.Warning("Careful")
	f.Info("Note")
	wantFlash(t, s,
		entry("It worked", "flash/success", nil),
		entry("It did not work", "flash/error", nil),
		entry("It worked", "MyPlugin.flash/success", nil),
		entry("Custom", "flash/my_custom", nil),
		entry("Careful", "flash/warning", nil),
		entry("Note", "flash/info", nil))
}
