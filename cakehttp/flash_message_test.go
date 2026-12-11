package cakehttp_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// flashEntry is the map a FlashMessage stores for one message.
func flashEntry(message, key, element string, params map[string]any) map[string]any {
	if params == nil {
		params = map[string]any{}
	}
	return map[string]any{"message": message, "key": key, "element": element, "params": params}
}

func wantStack(t *testing.T, s *cakehttp.Session, key string, want ...map[string]any) {
	t.Helper()
	got := s.Read("Flash." + key)
	list := make([]any, len(want))
	for i, w := range want {
		list[i] = w
	}
	if !reflect.DeepEqual(got, list) {
		t.Fatalf("Flash.%s =\n %#v\nwant\n %#v", key, got, list)
	}
}

// Ports: Http/FlashMessageTest::testSet, Http/FlashMessageTest::testSetWithConstructorConfiguration
// Messages stack up under their key with the element that renders them;
// "Plugin.name" names a plugin's element.
func TestFlashMessageSet(t *testing.T) {
	s := newSession(t)
	f := cakehttp.NewFlashMessage(s, cakehttp.FlashOptions{})
	f.Set("This is a test message")
	wantStack(t, s, "flash", flashEntry("This is a test message", "flash", "flash/default", nil))

	f.Set("This is a test message", cakehttp.FlashOptions{Element: "test", Params: map[string]any{"foo": "bar"}})
	f.Set("This is a test message", cakehttp.FlashOptions{Element: "MyPlugin.alert"})
	wantStack(t, s, "flash",
		flashEntry("This is a test message", "flash", "flash/default", nil),
		flashEntry("This is a test message", "flash", "flash/test", map[string]any{"foo": "bar"}),
		flashEntry("This is a test message", "flash", "MyPlugin.flash/alert", nil))

	f.Set("This is a test message", cakehttp.FlashOptions{Element: "alert", Key: "foobar"})
	wantStack(t, s, "foobar", flashEntry("This is a test message", "foobar", "flash/alert", nil))

	s = newSession(t)
	f = cakehttp.NewFlashMessage(s, cakehttp.FlashOptions{Element: "test"})
	f.Set("This is a test message")
	wantStack(t, s, "flash", flashEntry("This is a test message", "flash", "flash/test", nil))
}

// Ports: Http/FlashMessageTest::testDefaultParamsOverriding, Http/FlashMessageTest::testDuplicateIgnored, Http/FlashMessageTest::testSetWithClear, Http/FlashMessageTest::testSuccessWithClear
// Params given to a call replace the configured ones; duplicates can be
// refused; Clear starts the stack over.
func TestFlashMessageOptions(t *testing.T) {
	s := newSession(t)
	f := cakehttp.NewFlashMessage(s, cakehttp.FlashOptions{Params: map[string]any{"foo": "bar"}})
	f.Set("Message", cakehttp.FlashOptions{Params: map[string]any{"username": "ADmad"}})
	wantStack(t, s, "flash", flashEntry("Message", "flash", "flash/default", map[string]any{"username": "ADmad"}))

	s = newSession(t)
	f = cakehttp.NewFlashMessage(s, cakehttp.FlashOptions{NoDuplicate: true})
	f.Set("This test message should appear once only")
	f.Set("This test message should appear once only")
	if n := len(s.Read("Flash.flash").([]any)); n != 1 {
		t.Fatalf("%d messages", n)
	}

	s = newSession(t)
	f = cakehttp.NewFlashMessage(s, cakehttp.FlashOptions{})
	f.Set("This is a test message")
	f.Set("This is another test message", cakehttp.FlashOptions{Clear: true})
	wantStack(t, s, "flash", flashEntry("This is another test message", "flash", "flash/default", nil))
	f.Success("It worked")
	f.Success("It worked too", cakehttp.FlashOptions{Clear: true})
	wantStack(t, s, "flash", flashEntry("It worked too", "flash", "flash/success", nil))
}

// Ports: Http/FlashMessageTest::testSetEscape
// Asking for an unescaped message sets the element's escape param, unless
// the params decide it already.
func TestFlashMessageEscape(t *testing.T) {
	s := newSession(t)
	f := cakehttp.NewFlashMessage(s, cakehttp.FlashOptions{})
	f.Set("This is a <b>test</b> message", cakehttp.FlashOptions{NoEscape: true, Params: map[string]any{"foo": "bar"}})
	f.Set("This is a test message", cakehttp.FlashOptions{NoEscape: true, Params: map[string]any{"escape": true}})
	wantStack(t, s, "flash",
		flashEntry("This is a <b>test</b> message", "flash", "flash/default", map[string]any{"foo": "bar", "escape": false}),
		flashEntry("This is a test message", "flash", "flash/default", map[string]any{"escape": true}))
}

// Ports: Http/FlashMessageTest::testSetWithPlugin
// The Plugin option wins over a plugin named in the element.
func TestFlashMessagePlugin(t *testing.T) {
	s := newSession(t)
	f := cakehttp.NewFlashMessage(s, cakehttp.FlashOptions{})
	f.Set("This is a test message", cakehttp.FlashOptions{Plugin: "FooBar"})
	f.Set("This is a test message", cakehttp.FlashOptions{Element: "Plugin.success", Plugin: "FooBar"})
	wantStack(t, s, "flash",
		flashEntry("This is a test message", "flash", "FooBar.flash/default", nil),
		flashEntry("This is a test message", "flash", "FooBar.flash/success", nil))
}

// Ports: Http/FlashMessageTest::testSetExceptionMessage
// An error becomes an error flash carrying its HTTP status as the code.
func TestFlashMessageSetError(t *testing.T) {
	s := newSession(t)
	f := cakehttp.NewFlashMessage(s, cakehttp.FlashOptions{})
	f.SetError(cakehttp.NewNotFoundError("This is a test message"))
	wantStack(t, s, "flash", flashEntry("This is a test message", "flash", "flash/error", map[string]any{"code": 404}))
	f.SetError(errors.New("This is a test message"), cakehttp.FlashOptions{Element: "default", Clear: true})
	wantStack(t, s, "flash", flashEntry("This is a test message", "flash", "flash/default", map[string]any{"code": nil}))
}

// Ports: Http/FlashMessageTest::testConvenienceMethods, Http/FlashMessageTest::testError
// Success, Error, Warning and Info choose their element; an element in the
// options does not change it.
func TestFlashMessageConvenienceMethods(t *testing.T) {
	for name, set := range map[string]func(*cakehttp.FlashMessage, string, ...cakehttp.FlashOptions){
		"success": (*cakehttp.FlashMessage).Success,
		"error":   (*cakehttp.FlashMessage).Error,
		"warning": (*cakehttp.FlashMessage).Warning,
		"info":    (*cakehttp.FlashMessage).Info,
	} {
		s := newSession(t)
		set(cakehttp.NewFlashMessage(s, cakehttp.FlashOptions{}), "It worked", cakehttp.FlashOptions{Element: "error_thing"})
		wantStack(t, s, "flash", flashEntry("It worked", "flash", "flash/"+name, nil))
	}
}

// Consuming a stack returns its messages once.
func TestFlashMessageConsume(t *testing.T) {
	s := newSession(t)
	f := cakehttp.NewFlashMessage(s, cakehttp.FlashOptions{})
	if f.Consume("flash") != nil {
		t.Fatal("nothing queued")
	}
	f.Error("Invalid email or password")
	got := f.Consume("flash")
	want := []cakehttp.FlashEntry{{Message: "Invalid email or password", Key: "flash", Element: "flash/error", Params: map[string]any{}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
	if f.Consume("flash") != nil {
		t.Fatal("a stack is consumed once")
	}
}
