package cakehttp_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
)

// newSession returns a session of a client without a session cookie, on a
// store of its own.
func newSession(t *testing.T) *cakehttp.Session {
	t.Helper()
	return cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{}, "")
}

// Ports: Http/SessionTest::testCheck, Http/SessionTest::testCheckEmpty, Http/SessionTest::testCheckKeyWithSpaces
// Check is how code asks whether a user is logged in or a flash is queued:
// nested paths, keys with spaces and an empty session must all answer right.
func TestSessionCheck(t *testing.T) {
	s := newSession(t)
	if s.HasData() {
		t.Fatal("a new session has no data")
	}
	s.Write("SessionTestCase", "value")
	if !s.HasData() || !s.Check("SessionTestCase") {
		t.Fatal("written key not found")
	}
	if s.Check("NotExistingSessionTestCase") || s.Check("Crazy.foo") {
		t.Fatal("missing keys reported present")
	}
	s.Write("Crazy.foo", map[string]any{"bar": "baz"})
	if !s.Check("Crazy.foo") || !s.Check("Crazy.foo.bar") {
		t.Fatal("nested keys not found")
	}
	s.Write("Session Test", "test")
	if !s.Check("Session Test") {
		t.Fatal("key with a space not found")
	}
	s.Write("Session Test.Test Case", "test")
	if !s.Check("Session Test.Test Case") {
		t.Fatal("nested key with spaces not found")
	}
}

// Ports: Http/SessionTest::testReadSimple, Http/SessionTest::testReadEmpty, Http/SessionTest::testReadFallback, Http/SessionTest::testReadDefault
// Reading walks dot paths through maps and returns nil for what is not
// there, so callers can tell "absent" without an error.
func TestSessionRead(t *testing.T) {
	s := newSession(t)
	if s.Read("") != nil || s.Read("foo") != nil {
		t.Fatal("reading an empty session must give nil")
	}
	s.Write("testing", "1,2,3")
	if got := s.Read("testing"); got != "1,2,3" {
		t.Fatalf("got %v", got)
	}
	s.Write("testing", map[string]any{"1": "one", "2": "two", "3": "three"})
	if got := s.Read("testing.1"); got != "one" {
		t.Fatalf("testing.1 = %v", got)
	}
	if _, ok := s.ReadAll()["testing"]; !ok {
		t.Fatal("ReadAll lacks testing")
	}
	s.Write("This.is.a.deep.array.my.friend", "value")
	want := map[string]any{"my": map[string]any{"friend": "value"}}
	if got := s.Read("This.is.a.deep.array"); !reflect.DeepEqual(got, want) {
		t.Fatalf("deep read = %#v", got)
	}
}

// Ports: Http/SessionTest::testReadOrFail, Http/SessionTest::testReadOrFailException
// ReadOrFail turns an absent key into an error the caller must handle.
func TestSessionReadOrFail(t *testing.T) {
	s := newSession(t)
	if _, err := s.ReadOrFail("testing"); !errors.Is(err, cakehttp.ErrSessionKeyNotFound) ||
		err.Error() != "expected session key not found: `testing`" {
		t.Fatalf("err = %v", err)
	}
	s.Write("testing", "1,2,3")
	if v, err := s.ReadOrFail("testing"); err != nil || v != "1,2,3" {
		t.Fatalf("got %v, %v", v, err)
	}
	s.Write("testing", map[string]any{"1": "one"})
	if v, err := s.ReadOrFail("testing.1"); err != nil || v != "one" {
		t.Fatalf("got %v, %v", v, err)
	}
}

// Ports: Http/SessionTest::testWriteSimple, Http/SessionTest::testWriteArray, Http/SessionTest::testWriteOverwriteStringValue
// Writing replaces what is at a path, turning a scalar on the way into a
// map; several keys can be written at once.
func TestSessionWrite(t *testing.T) {
	s := newSession(t)
	s.Write("", "empty")
	if got := s.Read(""); got != "empty" {
		t.Fatalf("empty key = %v", got)
	}
	s.Write("Simple", []any{"values"})
	if got := s.Read("Simple"); !reflect.DeepEqual(got, []any{"values"}) {
		t.Fatalf("Simple = %v", got)
	}
	s.WriteMany(map[string]any{"one": 1, "two": 2, "three": []any{"something"}, "null": nil})
	if s.Read("one") != 1 || s.Read("two") != 2 || s.Read("null") != nil ||
		!reflect.DeepEqual(s.Read("three"), []any{"something"}) {
		t.Fatalf("data = %v", s.ReadAll())
	}
	s.Write("Some.string", "value")
	s.Write("Some.string.array", []any{"values"})
	if got := s.Read("Some.string.array"); !reflect.DeepEqual(got, []any{"values"}) {
		t.Fatalf("Some.string.array = %v", got)
	}
}

// Ports: Http/SessionTest::testConsume
// Consume is how flash messages are shown once: the value is returned and
// gone.
func TestSessionConsume(t *testing.T) {
	s := newSession(t)
	s.Write("Some.string", "value")
	s.Write("Some.array", map[string]any{"key1": "value1", "key2": "value2"})
	if got := s.Consume("Some.string"); got != "value" {
		t.Fatalf("got %v", got)
	}
	if s.Check("Some.string") {
		t.Fatal("consumed value still present")
	}
	if s.Consume("") != nil {
		t.Fatal("consuming the empty name gives nil")
	}
	want := map[string]any{"key1": "value1", "key2": "value2"}
	if got := s.Consume("Some.array"); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	if s.Check("Some.array") {
		t.Fatal("consumed array still present")
	}
}

// Ports: Http/SessionTest::testClear, Http/SessionTest::testDelete, Http/SessionTest::testDeleteEmptyString
// Deleting removes a path but keeps its parents; clearing empties all.
func TestSessionDeleteAndClear(t *testing.T) {
	s := newSession(t)
	s.Write("Delete.me", "Clearing out")
	s.Clear(false)
	if s.Check("Delete.me") || s.Check("Delete") {
		t.Fatal("Clear left data")
	}
	s.Write("Delete.me", "Clearing out")
	s.Delete("Delete.me")
	if s.Check("Delete.me") || !s.Check("Delete") {
		t.Fatal("Delete must remove the key and keep its parent")
	}
	s.Write("Clearing.sale", "everything must go")
	s.Delete("")
	if !s.Check("Clearing.sale") {
		t.Fatal("deleting the empty name removed other data")
	}
	s.Delete("Clearing")
	if s.Check("Clearing.sale") || s.Check("Clearing") {
		t.Fatal("Delete must remove a subtree")
	}
	s.Write("", "empty string")
	s.Delete("")
	if s.Check("") {
		t.Fatal("the empty key was not deleted")
	}
}

// Ports: Http/SessionTest::testCheckingSavedEmpty, Http/SessionTest::testReadingSavedEmpty
// Falsy values are values: a stored 0, "0" or false is present and reads
// back with its type; only nil is absent.
func TestSessionSavedEmptyValues(t *testing.T) {
	s := newSession(t)
	for _, v := range []any{0, "0", false} {
		s.Write("SessionTestCase", v)
		if !s.Check("SessionTestCase") || s.Read("SessionTestCase") != v {
			t.Fatalf("%#v: check %v, read %#v", v, s.Check("SessionTestCase"), s.Read("SessionTestCase"))
		}
	}
	s.Write("SessionTestCase", nil)
	if s.Check("SessionTestCase") || s.Read("SessionTestCase") != nil {
		t.Fatal("nil must read as absent")
	}
}

// Ports: Http/SessionTest::testStarted, Http/SessionTest::testCloseNotStarted, Http/SessionTest::testId
// A session starts once, gets an id when it starts, and stops when it is
// closed; an id set before starting is the one it starts with.
func TestSessionStartCloseAndID(t *testing.T) {
	s := newSession(t)
	if s.Started() || s.ID() != "" {
		t.Fatal("a new session is not started and has no id")
	}
	if err := s.Start(); err != nil || !s.Started() {
		t.Fatalf("start: %v", err)
	}
	if s.ID() == "" {
		t.Fatal("a started session has an id")
	}
	if err := s.Close(); err != nil || s.Started() {
		t.Fatalf("close: %v", err)
	}

	handler := cakehttp.NewMemorySessionHandler()
	if err := handler.Write(t.Context(), "MySessionId", []byte(`{"a":"b"}`), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatal(err)
	}
	s = cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: handler}, "")
	s.SetID("MySessionId")
	if s.ID() != "MySessionId" || s.Read("a") != nil {
		t.Fatal("SetID sets the id without starting")
	}
	if err := s.Start(); err != nil || s.ID() != "MySessionId" || s.Read("a") != "b" {
		t.Fatalf("started as %q with %v: %v", s.ID(), s.ReadAll(), err)
	}
}

// Ports: Http/SessionTest::testDestroy
// Destroying a session throws its data away for good, in the store too.
func TestSessionDestroy(t *testing.T) {
	handler := cakehttp.NewMemorySessionHandler()
	s := cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: handler}, "")
	s.Write("bulletProof", "invincible")
	id := s.ID()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: handler}, id)
	if s.Read("bulletProof") != "invincible" {
		t.Fatal("the stored session was not loaded from its cookie")
	}
	s.Destroy()
	if s.Check("bulletProof") || s.Started() {
		t.Fatal("Destroy kept data")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := handler.Read(t.Context(), id); found {
		t.Fatal("Destroy left the data in the store")
	}
}

// Ports: Http/SessionTest::testSessionLifetimeIsSetToDefaultPHPIni, Http/SessionTest::testSessionConfigTimeoutZero, Http/SessionTest::testSessionConfigTimeout, Http/SessionTest::testCookiePath, Http/SessionTest::testSessionName, Http/SessionTest::testCookieTimeoutFallback
// The configuration's defaults are CakePHP's: 24 minutes idle, cookie
// CAKEPHP on "/", a cookie that ends with the browser session.
func TestSessionConfigDefaults(t *testing.T) {
	c := cakehttp.SessionConfig{}.WithDefaults()
	if c.Timeout != 24*time.Minute || c.Cookie != "CAKEPHP" || c.CookiePath != "/" || c.Handler == nil {
		t.Fatalf("defaults = %+v", c)
	}
	if c := (cakehttp.SessionConfig{Timeout: 30 * time.Minute}).WithDefaults(); c.Timeout != 30*time.Minute {
		t.Fatalf("timeout = %v", c.Timeout)
	}
	if c := (cakehttp.SessionConfig{Timeout: -1}).WithDefaults(); c.Timeout >= 0 {
		t.Fatalf("a negative timeout means none, got %v", c.Timeout)
	}
	s := cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Cookie: "made_up_name", CookiePath: "/base"}, "")
	s.Write("a", 1)
	c2 := s.Cookie(false)
	if c2 == nil || c2.Name != "made_up_name" || c2.Path != "/base" || c2.Value != s.ID() {
		t.Fatalf("cookie = %v", c2)
	}
	if c2.MaxAge != 0 || !c2.Expires.IsZero() || !c2.HttpOnly {
		t.Fatalf("the session cookie lasts the browser session and is HttpOnly: %v", c2)
	}
}

// Ports: Http/SessionTest::testSameSiteDefaultAppliedToAllPresets, Http/SessionTest::testSameSiteDefaultCanBeOverridden
// SameSite=Lax by default keeps the session cookie off cross-site POSTs.
func TestSessionCookieSameSite(t *testing.T) {
	s := newSession(t)
	s.Write("a", 1)
	if c := s.Cookie(false); c.SameSite != http.SameSiteLaxMode || c.Secure {
		t.Fatalf("cookie = %v", c)
	}
	if c := s.Cookie(true); !c.Secure {
		t.Fatal("a cookie over TLS is Secure")
	}
	s = cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{SameSite: http.SameSiteNoneMode, Secure: true}, "")
	s.Write("a", 1)
	if c := s.Cookie(false); c.SameSite != http.SameSiteNoneMode || !c.Secure {
		t.Fatalf("cookie = %v", c)
	}
}

// Ports: Http/SessionTest::testSessionConfigTimeoutUpdate
// The lifetime is fixed once the session has started.
func TestSessionSetLifetime(t *testing.T) {
	s := newSession(t)
	if err := s.SetLifetime(3540 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLifetime(time.Hour); !errors.Is(err, cakehttp.ErrSessionStarted) {
		t.Fatalf("err = %v", err)
	}
}

// Ports: Http/SessionTest::testEngineWithPreMadeInstance
// The handler given in the configuration is the one the session uses.
func TestSessionHandlerInstance(t *testing.T) {
	handler := cakehttp.NewMemorySessionHandler()
	s := cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: handler}, "")
	if s.Config().Handler != handler {
		t.Fatal("the configured handler was replaced")
	}
	s.Write("x", "y")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if handler.Len() != 1 {
		t.Fatal("the session was not stored in the configured handler")
	}
}

// Ports: Http/SessionTest::testCheckStartsSessionWithCookie, Http/SessionTest::testCheckDoesntStartSessionWithoutTransSID
// A client with a session cookie has its session loaded on first read; an
// id anywhere else (the query string) is ignored.
func TestSessionStartsFromCookieOnly(t *testing.T) {
	handler := cakehttp.NewMemorySessionHandler()
	if err := handler.Write(t.Context(), "known-id", []byte(`{"n":1}`), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatal(err)
	}
	s := cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: handler}, "known-id")
	if !s.Check("n") || !s.Started() || s.ID() != "known-id" {
		t.Fatal("Check must start the session of a client with a cookie")
	}
	if s.Cookie(false) != nil {
		t.Fatal("the client already has the cookie")
	}
	s = cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: handler}, "")
	if s.Check("n") || s.Started() {
		t.Fatal("without a cookie, reading must not start a session")
	}
}

// An id the store does not know, or one PHP would reject, is never
// adopted: a client cannot choose its session id (session fixation).
func TestSessionStrictIDs(t *testing.T) {
	handler := cakehttp.NewMemorySessionHandler()
	for _, id := range []string{"attacker-chosen", "bad id;", string(make([]byte, 300))} {
		s := cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: handler}, id)
		s.Write("a", 1)
		if s.ID() == id || s.ID() == "" {
			t.Fatalf("%q: id %q", id, s.ID())
		}
		if c := s.Cookie(false); c == nil || c.Value != s.ID() {
			t.Fatalf("%q: the new id must be sent, cookie %v", id, c)
		}
	}
}

// Renew is what login calls: the data stays, the id changes, and the old
// id no longer reaches it.
func TestSessionRenew(t *testing.T) {
	handler := cakehttp.NewMemorySessionHandler()
	s := cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: handler}, "")
	s.Write("cart", "full")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	old := s.ID()
	s = cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: handler}, old)
	s.Renew()
	if s.ID() == old || s.Read("cart") != "full" {
		t.Fatalf("renewed to %q with %v", s.ID(), s.ReadAll())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := handler.Read(t.Context(), old); found {
		t.Fatal("the old id still reaches the data")
	}
	if c := s.Cookie(false); c == nil || c.Value != s.ID() {
		t.Fatal("the new id must be sent")
	}
	fresh := newSession(t)
	fresh.Renew()
	if fresh.Started() {
		t.Fatal("a client without a session has nothing to renew")
	}
}

// A session idle for longer than its timeout comes back empty, under a new
// id, as Session::_timedOut has it.
func TestSessionTimeout(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	clock := func() time.Time { return now }
	handler := cakehttp.NewMemorySessionHandler()
	open := func(id string) *cakehttp.Session {
		s := cakehttp.NewSession(context.Background(), cakehttp.SessionConfig{Handler: handler, Timeout: 10 * time.Minute}, id)
		cakehttp.SetSessionClock(s, clock)
		return s
	}
	s := open("")
	s.Write("user", "alice")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	id := s.ID()
	now = now.Add(9 * time.Minute)
	s = open(id)
	if s.Read("user") != "alice" {
		t.Fatal("a session used within its timeout keeps its data")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	now = now.Add(11 * time.Minute)
	s = open(id)
	if s.Read("user") != nil || s.ID() == id {
		t.Fatalf("an idle session must time out, got %v under %q", s.ReadAll(), s.ID())
	}
}

// The in-memory store forgets sessions after their lifetime and sweeps
// them out, so abandoned sessions do not pile up.
func TestMemorySessionHandlerExpiry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	h := cakehttp.NewMemorySessionHandler()
	cakehttp.SetMemoryHandlerClock(h, func() time.Time { return now })
	ctx := t.Context()
	if err := h.Write(ctx, "a", []byte("1"), cakehttp.SessionWrite{Lifetime: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if data, found, err := h.Read(ctx, "a"); err != nil || !found || string(data) != "1" {
		t.Fatalf("read %q %v %v", data, found, err)
	}
	now = now.Add(2 * time.Minute)
	if _, found, _ := h.Read(ctx, "a"); found {
		t.Fatal("an expired session was read")
	}
	if err := h.Write(ctx, "b", []byte("2"), cakehttp.SessionWrite{Lifetime: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if h.Len() != 1 {
		t.Fatalf("expired sessions were not swept: %d held", h.Len())
	}
	if n, err := h.GC(ctx, time.Nanosecond); err != nil || n != 0 {
		t.Fatalf("GC removed %d: %v", n, err)
	}
	now = now.Add(time.Second)
	if n, _ := h.GC(ctx, time.Nanosecond); n != 1 {
		t.Fatalf("GC removed %d", n)
	}
}

// Values stored in the session survive the trip through the store as JSON.
func TestSessionDataRoundTrip(t *testing.T) {
	handler := cakehttp.NewMemorySessionHandler()
	s := cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: handler}, "")
	s.Write("Auth.id", 7)
	s.Write("Flash.flash", []any{map[string]any{"message": "hi"}})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: handler}, s.ID())
	if s.Read("Auth.id") != float64(7) || s.Read("Flash.flash.0.message") != "hi" {
		t.Fatalf("data = %v", s.ReadAll())
	}
}

type failingHandler struct{ cakehttp.MemorySessionHandler }

var errStore = errors.New("store unavailable")

func (*failingHandler) Read(context.Context, string) ([]byte, bool, error) {
	return nil, false, errStore
}

// A store that fails leaves the session empty and reports the error when
// the request ends, instead of losing it.
func TestSessionStoreFailure(t *testing.T) {
	s := cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: &failingHandler{}}, "some-id")
	if s.Read("x") != nil {
		t.Fatal("a failed start has no data")
	}
	if err := s.Close(); !errors.Is(err, errStore) {
		t.Fatalf("Close = %v", err)
	}
}

// flakyHandler fails its first Read and then recovers, as a store with a
// passing network error does.
type flakyHandler struct {
	*cakehttp.MemorySessionHandler
	failed bool
}

func (h *flakyHandler) Read(ctx context.Context, id string) ([]byte, bool, error) {
	if !h.failed {
		h.failed = true
		return nil, false, errStore
	}
	return h.MemorySessionHandler.Read(ctx, id)
}

// A login renews the id and then writes the identity. If the store fails
// while the session starts, Renew cannot give it a new id; a Write that
// then started the session again once the store recovered would store the
// identity under the id the client sent, which an attacker may have planted
// (session fixation). PHP's start() throws and the request stops: the
// session stays failed for the rest of the request (REV-154).
func TestSessionFailedStartRenewDoesNotWriteUnderClientID(t *testing.T) {
	memory := cakehttp.NewMemorySessionHandler()
	planted := cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: memory}, "")
	planted.Write("Attacker", true)
	if err := planted.Close(); err != nil {
		t.Fatal(err)
	}
	id := planted.ID()

	handler := &flakyHandler{MemorySessionHandler: memory}
	s := cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: handler}, id)
	s.Renew()
	s.Write("Auth.id", 7)
	if err := s.Close(); !errors.Is(err, errStore) {
		t.Fatalf("Close = %v, want the store's error", err)
	}
	raw, _, err := memory.Read(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) == "" || strings.Contains(string(raw), "Auth") {
		t.Fatalf("the planted id holds %s", raw)
	}
}

// Once Start has failed, the session does not start again within the
// request: neither a Write nor a Renew starts it, nothing is stored and no
// cookie is sent (REV-154).
func TestSessionFailedStartIsFinal(t *testing.T) {
	memory := cakehttp.NewMemorySessionHandler()
	handler := &flakyHandler{MemorySessionHandler: memory}
	s := cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{Handler: handler}, "client-id")
	if err := s.Start(); !errors.Is(err, errStore) {
		t.Fatalf("Start = %v", err)
	}
	if err := s.Start(); !errors.Is(err, errStore) {
		t.Fatalf("a second Start = %v, want the first error", err)
	}
	s.Renew()
	s.Write("Auth.id", 7)
	if s.Started() || s.Read("Auth.id") != nil {
		t.Fatalf("the failed session started again: %v", s.ReadAll())
	}
	if c := s.Cookie(false); c != nil {
		t.Fatalf("cookie = %v", c)
	}
	if err := s.Close(); !errors.Is(err, errStore) {
		t.Fatalf("Close = %v", err)
	}
	if _, found, _ := memory.Read(t.Context(), "client-id"); found {
		t.Fatal("the client's id was stored")
	}
}

// A logout destroys or renews the session id while another request of the
// same client may still be running with the old id. When that request ends
// it must not write the old id back: that would undo the logout and let a
// stolen id in again (review 25, REV-2).
func TestSessionDestroyedIDIsNotWrittenBack(t *testing.T) {
	for _, logout := range []string{"destroy", "renew"} {
		t.Run(logout, func(t *testing.T) {
			handler := cakehttp.NewMemorySessionHandler()
			config := cakehttp.SessionConfig{Handler: handler}
			s := cakehttp.NewSession(t.Context(), config, "")
			s.Write("Auth.id", 1)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			id := s.ID()

			slow := cakehttp.NewSession(t.Context(), config, id)
			if slow.Read("Auth.id") == nil {
				t.Fatal("the stored session was not loaded")
			}
			out := cakehttp.NewSession(t.Context(), config, id)
			if logout == "destroy" {
				out.Destroy()
			} else {
				out.Renew()
			}
			if err := out.Close(); err != nil {
				t.Fatal(err)
			}
			if err := slow.Close(); err != nil {
				t.Fatal(err)
			}
			if _, found, _ := handler.Read(t.Context(), id); found {
				t.Fatal("the old id was written back after the logout")
			}
		})
	}
}

// A write-back of a session the request read is ignored when the store no
// longer holds the id, so no memory of destroyed ids is needed and none
// can be pushed out: a flood of logouts cannot reopen the window in which
// a slow request writes back an id a logout destroyed (REV-2, SEC-04). A
// new session's id has never been used, so its write always inserts.
func TestMemorySessionHandlerIgnoresWriteBackOfRemovedIDs(t *testing.T) {
	h := cakehttp.NewMemorySessionHandler()
	h.SetMaxSessions(2)
	ctx := t.Context()
	if err := h.Write(ctx, "a", []byte("1"), cakehttp.SessionWrite{Lifetime: time.Minute, Identified: true}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := h.Read(ctx, "a"); !found {
		t.Fatal("the session was not stored")
	}
	if err := h.Destroy(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	// Many logouts after the victim's.
	for i := range 10 {
		id := fmt.Sprint("x", i)
		if err := h.Write(ctx, id, nil, cakehttp.SessionWrite{Lifetime: time.Minute}); err != nil {
			t.Fatal(err)
		}
		if err := h.Destroy(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Write(ctx, "a", []byte("2"), cakehttp.SessionWrite{Lifetime: time.Minute, Loaded: true, Identified: true}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := h.Read(ctx, "a"); found {
		t.Fatal("a destroyed id was written back")
	}
	if h.Len() != 0 {
		t.Fatalf("%d sessions held after a write-back to a removed id, want 0", h.Len())
	}
	if err := h.Write(ctx, "new", []byte("3"), cakehttp.SessionWrite{Lifetime: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := h.Read(ctx, "new"); !found {
		t.Fatal("a new session must be stored")
	}
}

// A read counts as use: a session read just before its lifetime ends is
// not expired when the same request writes it back, or the write-back
// would be ignored and the user's session lost.
func TestMemorySessionHandlerReadKeepsSessionAlive(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	h := cakehttp.NewMemorySessionHandler()
	cakehttp.SetMemoryHandlerClock(h, func() time.Time { return now })
	ctx := t.Context()
	if err := h.Write(ctx, "a", []byte("1"), cakehttp.SessionWrite{Lifetime: time.Minute}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(59 * time.Second)
	if _, found, _ := h.Read(ctx, "a"); !found {
		t.Fatal("a live session was not read")
	}
	now = now.Add(2 * time.Second)
	if err := h.Write(ctx, "a", []byte("2"), cakehttp.SessionWrite{Lifetime: time.Minute, Loaded: true}); err != nil {
		t.Fatal(err)
	}
	if data, found, _ := h.Read(ctx, "a"); !found || string(data) != "2" {
		t.Fatalf("the write-back was lost: %q %v", data, found)
	}
}

// Clearing a session the request has not read yet must empty it, not let
// the stored data come back on the next read; Close stores the emptied
// session (review 25, REV-2).
func TestSessionClearBeforeStart(t *testing.T) {
	handler := cakehttp.NewMemorySessionHandler()
	config := cakehttp.SessionConfig{Handler: handler}
	s := cakehttp.NewSession(t.Context(), config, "")
	s.Write("Auth.id", 1)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	id := s.ID()

	s = cakehttp.NewSession(t.Context(), config, id)
	s.Clear(false)
	if v := s.Read("Auth.id"); v != nil {
		t.Fatalf("read %v after Clear", v)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = cakehttp.NewSession(t.Context(), config, id)
	if s.Read("Auth") != nil {
		t.Fatalf("Close did not store the cleared session: %v", s.ReadAll())
	}
}

// The in-memory store holds a bounded number of sessions: past its maximum
// the session written least recently (of those never read back) is
// evicted, so that no stream of new
// sessions can use up the process's memory (REV-4).
func TestMemorySessionHandlerMaxSessions(t *testing.T) {
	h := cakehttp.NewMemorySessionHandler()
	h.SetMaxSessions(2)
	ctx := t.Context()
	for _, id := range []string{"a", "b", "a", "c"} {
		if err := h.Write(ctx, id, []byte(id), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
			t.Fatal(err)
		}
	}
	if h.Len() != 2 {
		t.Fatalf("%d sessions held, want 2", h.Len())
	}
	if _, found, _ := h.Read(ctx, "b"); found {
		t.Fatal("the session written least recently must be evicted")
	}
	for _, id := range []string{"a", "c"} {
		if _, found, _ := h.Read(ctx, id); !found {
			t.Fatalf("session %q was evicted", id)
		}
	}
	h.SetMaxSessions(0)
	if err := h.Write(ctx, "f", nil, cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil || h.Len() != 1 {
		t.Fatalf("a maximum below one must hold one session: %d held, %v", h.Len(), err)
	}
}

// A full store makes room by evicting sessions whose client never came
// back before any session that was read back. Otherwise a flood of requests
// without a cookie that write a session (each failed login writes a flash
// message) would push every idle logged-in user out of the store and log
// them out (review 50, REV-13).
func TestMemorySessionHandlerKeepsReturnedSessions(t *testing.T) {
	handler := cakehttp.NewMemorySessionHandler()
	handler.SetMaxSessions(3)
	config := cakehttp.SessionConfig{Handler: handler}
	login := cakehttp.NewSession(t.Context(), config, "")
	login.Write("Auth", map[string]any{"id": 1, "email": "ana@example.com"})
	if err := login.Close(); err != nil {
		t.Fatal(err)
	}
	user := login.ID()
	// The login redirects, and the browser comes back with the cookie.
	next := cakehttp.NewSession(t.Context(), config, user)
	if next.Read("Auth.id") != float64(1) {
		t.Fatalf("the stored session was not loaded: %v", next.ReadAll())
	}
	if err := next.Close(); err != nil {
		t.Fatal(err)
	}

	for range 3 {
		failed := cakehttp.NewSession(t.Context(), config, "")
		failed.Write("Flash.flash", []any{map[string]any{"message": "Invalid username or password"}})
		if err := failed.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if handler.Len() != 3 {
		t.Fatalf("%d sessions held, want 3", handler.Len())
	}
	back := cakehttp.NewSession(t.Context(), config, user)
	if back.Read("Auth.email") != "ana@example.com" {
		t.Fatalf("anonymous sessions evicted the logged-in one: %v under %q", back.ReadAll(), back.ID())
	}

	// With no session left that was never read back, the returned session
	// written least recently goes.
	ctx := t.Context()
	h := cakehttp.NewMemorySessionHandler()
	h.SetMaxSessions(2)
	for _, id := range []string{"a", "b"} {
		if err := h.Write(ctx, id, []byte(id), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
			t.Fatal(err)
		}
		if _, found, _ := h.Read(ctx, id); !found {
			t.Fatalf("session %q not stored", id)
		}
	}
	if err := h.Write(ctx, "a", []byte("a2"), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if err := h.Write(ctx, "c", []byte("c"), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := h.Read(ctx, "b"); found {
		t.Fatal("the returned session written least recently must be evicted")
	}
	for _, id := range []string{"a", "c"} {
		if _, found, _ := h.Read(ctx, id); !found {
			t.Fatalf("session %q was evicted", id)
		}
	}
}

// A logged-in user stays in a full store whatever anonymous clients do:
// clients that echo their cookie back are read back like a returned user,
// so only the identity tells them apart. An anonymous session never
// evicts an identified one (when the store holds nothing else the new
// anonymous session is dropped); an identified one evicts the identified
// session used least recently only when no anonymous one is left (SEC-04).
func TestMemorySessionHandlerKeepsIdentifiedSessions(t *testing.T) {
	handler := cakehttp.NewMemorySessionHandler()
	handler.SetMaxSessions(3)
	config := cakehttp.SessionConfig{Handler: handler}
	login := func() string {
		t.Helper()
		s := cakehttp.NewSession(t.Context(), config, "")
		s.Write("Auth", map[string]any{"id": 1})
		s.SetIdentified(true)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		return s.ID()
	}
	loggedIn := func(id string) bool {
		t.Helper()
		s := cakehttp.NewSession(t.Context(), config, id)
		ok := s.Read("Auth.id") != nil && s.ID() == id
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	anonymous := func() string {
		t.Helper()
		a := cakehttp.NewSession(t.Context(), config, "")
		a.Write("x", 1)
		if err := a.Close(); err != nil {
			t.Fatal(err)
		}
		b := cakehttp.NewSession(t.Context(), config, a.ID())
		b.Read("x")
		if err := b.Close(); err != nil {
			t.Fatal(err)
		}
		return a.ID()
	}
	user := login()
	if !loggedIn(user) {
		t.Fatal("the logged-in session was not stored")
	}
	for range 5 {
		anonymous()
	}
	if !loggedIn(user) {
		t.Fatal("anonymous clients echoing their cookie evicted the logged-in session")
	}
	second, third := login(), login()
	if handler.Len() != 3 {
		t.Fatalf("%d sessions held, want 3", handler.Len())
	}
	if late := anonymous(); handler.Len() != 3 || loggedIn(late) {
		t.Fatal("an anonymous session was kept in a store full of identified ones")
	}
	for _, id := range []string{user, second, third} {
		if !loggedIn(id) {
			t.Fatalf("an anonymous session evicted the identified session %q", id)
		}
	}
	// user was read least recently; a fourth login evicts it.
	for _, id := range []string{second, third} {
		loggedIn(id)
	}
	fourth := login()
	if loggedIn(user) || !loggedIn(fourth) {
		t.Fatal("a login must evict the identified session used least recently")
	}
}

// When max is exceeded by an identified insert or by SetMaxSessions, a lone
// fresh session that is not the newly inserted session is evicted before
// returned ones (REV-160).
func TestMemorySessionHandlerEvictsLoneFreshBeforeReturned(t *testing.T) {
	ctx := t.Context()

	// Case 1: identified insert when fresh=[f] and returned=[r], max=2.
	h := cakehttp.NewMemorySessionHandler()
	h.SetMaxSessions(2)
	if err := h.Write(ctx, "f", []byte("fresh"), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if err := h.Write(ctx, "r", []byte("ret"), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := h.Read(ctx, "r"); !found {
		t.Fatal("r not stored")
	}
	if err := h.Write(ctx, "id", []byte("user"), cakehttp.SessionWrite{Lifetime: time.Hour, Identified: true}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := h.Read(ctx, "f"); found {
		t.Error("lone fresh session f should be evicted before returned r on identified insert")
	}
	if _, found, _ := h.Read(ctx, "r"); !found {
		t.Error("returned session r was evicted instead of fresh f")
	}
	if _, found, _ := h.Read(ctx, "id"); !found {
		t.Error("new identified session id was not kept")
	}

	// Case 2: SetMaxSessions shrinks the store with fresh=[f] and returned=[r].
	h2 := cakehttp.NewMemorySessionHandler()
	h2.SetMaxSessions(2)
	if err := h2.Write(ctx, "f", []byte("fresh"), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if err := h2.Write(ctx, "r", []byte("ret"), cakehttp.SessionWrite{Lifetime: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := h2.Read(ctx, "r"); !found {
		t.Fatal("r not stored")
	}
	h2.SetMaxSessions(1)
	if _, found, _ := h2.Read(ctx, "f"); found {
		t.Error("SetMaxSessions should evict lone fresh f before returned r")
	}
	if _, found, _ := h2.Read(ctx, "r"); !found {
		t.Error("SetMaxSessions evicted returned r instead of fresh f")
	}
}

// A Loaded write to a session that has already expired (even if not yet
// swept) is ignored, as SessionWrite.Loaded promises (REV-160).
func TestMemorySessionHandlerIgnoresLoadedWriteToExpired(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	h := cakehttp.NewMemorySessionHandler()
	cakehttp.SetMemoryHandlerClock(h, func() time.Time { return now })
	ctx := t.Context()

	if err := h.Write(ctx, "exp", []byte("old"), cakehttp.SessionWrite{Lifetime: time.Minute}); err != nil {
		t.Fatal(err)
	}
	// Advance past expiry without triggering a sweep first.
	now = now.Add(2 * time.Minute)
	if err := h.Write(ctx, "exp", []byte("resurrected"), cakehttp.SessionWrite{Lifetime: time.Minute, Loaded: true}); err != nil {
		t.Fatal(err)
	}
	if data, found, _ := h.Read(ctx, "exp"); found {
		t.Fatalf("loaded write resurrected expired session: %q", data)
	}
}

// A session that a request starts and leaves with nothing in it is not
// stored and its id is not sent; one that came from the store is written
// back even when empty, so that clearing it sticks.
func TestSessionUnusedIsNotStored(t *testing.T) {
	handler := cakehttp.NewMemorySessionHandler()
	config := cakehttp.SessionConfig{Handler: handler}
	s := cakehttp.NewSession(t.Context(), config, "made-up")
	if s.HasData() == false && !s.Started() {
		t.Fatal("a client with a cookie has its session started on read")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if handler.Len() != 0 || s.Cookie(false) != nil {
		t.Fatalf("an unused session was stored (%d) or sent (%v)", handler.Len(), s.Cookie(false))
	}
	s = cakehttp.NewSession(t.Context(), config, "")
	s.Write("Config.userAgent", "x")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if handler.Len() != 1 || s.Cookie(false) == nil {
		t.Fatal("a session holding data must be stored and sent")
	}
}
