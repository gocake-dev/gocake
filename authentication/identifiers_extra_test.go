package authentication_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: Authentication/Identifier/TokenIdentifierTest::testIdentify, Authentication/Identifier/TokenIdentifierTest::testIdentifyMissingData, Authentication/Identifier/TokenIdentifierTest::testIdentifyHashed
func TestTokenIdentifier(t *testing.T) {
	ctx := context.Background()

	// Custom dataField and tokenField
	user := map[string]any{"username": "larry"}
	resolver := &recordingResolver{identity: user}
	id := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{
		DataField:  "user",
		TokenField: "username",
	})
	id.SetResolver(resolver)

	got, err := id.Identify(ctx, map[string]string{"user": "larry"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, user) || !reflect.DeepEqual(resolver.conditions, map[string]any{"username": "larry"}) {
		t.Errorf("got=%v conditions=%v", got, resolver.conditions)
	}

	// Missing data does not call resolver
	resolver2 := &recordingResolver{identity: user}
	idDefault := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{Resolver: resolver2})
	got, err = idDefault.Identify(ctx, map[string]string{"user": "larry"})
	if err != nil || got != nil || resolver2.calls != 0 {
		t.Errorf("missing data: got=%v err=%v calls=%d", got, err, resolver2.calls)
	}

	// Hashed token
	resolver3 := &recordingResolver{identity: user}
	idHashed := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{
		HashAlgorithm: "sha256",
		Resolver:      resolver3,
	})
	got, err = idHashed.Identify(ctx, map[string]string{"token": "SomeSecretToken"})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("SomeSecretToken"))
	wantHash := hex.EncodeToString(sum[:])
	if !reflect.DeepEqual(got, user) || resolver3.conditions["token"] != wantHash {
		t.Errorf("hashed: got=%v token=%v want=%s", got, resolver3.conditions["token"], wantHash)
	}
}

type testCallbackTarget struct{}

func (testCallbackTarget) callme(_ context.Context, _ map[string]string) (any, error) {
	return &AuthUser{ID: 9, Username: "callback"}, nil
}

// Ports: Authentication/Identifier/CallbackIdentifierTest::testIdentify, Authentication/Identifier/CallbackIdentifierTest::testValidCallable, Authentication/Identifier/CallbackIdentifierTest::testInvalidReturnValue, Authentication/Identifier/CallbackIdentifierTest::testResultReturn
func TestCallbackIdentifier(t *testing.T) {
	ctx := context.Background()

	id := authentication.NewCallbackIdentifier(func(_ context.Context, data map[string]string) (any, error) {
		if data["username"] == "florian" {
			return &AuthUser{Username: "florian"}, nil
		}
		return nil, nil
	})
	if got, err := id.Identify(ctx, nil); err != nil || got != nil {
		t.Errorf("empty: %v %v", got, err)
	}
	if got, err := id.Identify(ctx, map[string]string{"username": "larry"}); err != nil || got != nil {
		t.Errorf("larry: %v %v", got, err)
	}
	got, err := id.Identify(ctx, map[string]string{"username": "florian"})
	if err != nil {
		t.Fatal(err)
	}
	if u, ok := got.(*AuthUser); !ok || u.Username != "florian" {
		t.Errorf("florian = %#v", got)
	}

	// Valid callable (closure and method value)
	var target testCallbackTarget
	idMethod := authentication.NewCallbackIdentifier(target.callme)
	got, err = idMethod.Identify(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if u, ok := got.(*AuthUser); !ok || u.ID != 9 {
		t.Errorf("method callable = %#v", got)
	}

	// Invalid scalar return value
	idBad := authentication.NewCallbackIdentifier(func(_ context.Context, _ map[string]string) (any, error) {
		return "no", nil
	})
	if _, err := idBad.Identify(ctx, nil); !errors.Is(err, authentication.ErrInvalidCallbackReturn) {
		t.Errorf("invalid return err = %v, want ErrInvalidCallbackReturn", err)
	}

	// *Result return propagates errors and data
	idResult := authentication.NewCallbackIdentifier(func(_ context.Context, data map[string]string) (any, error) {
		if data["username"] == "florian" {
			return authentication.NewResult(&AuthUser{Username: "florian"}, authentication.StatusSuccess), nil
		}
		return authentication.NewResult(nil, authentication.StatusFailureOther, "Access denied by 3rd party API"), nil
	})
	got, err = idResult.Identify(ctx, map[string]string{"username": "florian"})
	if err != nil {
		t.Fatal(err)
	}
	if u, ok := got.(*AuthUser); !ok || u.Username != "florian" {
		t.Errorf("result success = %#v", got)
	}
	got, err = idResult.Identify(ctx, map[string]string{"username": "larry"})
	if err != nil || got != nil {
		t.Errorf("result fail = %v %v", got, err)
	}
	if !reflect.DeepEqual(idResult.Errors(), []string{"Access denied by 3rd party API"}) {
		t.Errorf("result errors = %v", idResult.Errors())
	}
}

type fakeLdapAdapter struct {
	connectHost    string
	connectPort    int
	connectOptions map[string]any
	bindDN         string
	bindPassword   string
	bindOK         bool
	bindErr        error
	diagMsg        string
	unbound        bool
}

func (f *fakeLdapAdapter) Connect(host string, port int, options map[string]any) error {
	f.connectHost = host
	f.connectPort = port
	f.connectOptions = options
	return nil
}

func (f *fakeLdapAdapter) Bind(bindDN, password string) (bool, error) {
	f.bindDN = bindDN
	f.bindPassword = password
	return f.bindOK, f.bindErr
}

func (f *fakeLdapAdapter) Unbind() error {
	f.unbound = true
	return nil
}

func (f *fakeLdapAdapter) DiagnosticMessage() string {
	return f.diagMsg
}

// Ports: Authentication/Identifier/LdapIdentifierTest::testIdentify, Authentication/Identifier/LdapIdentifierTest::testIdentifyMissingCredentials, Authentication/Identifier/LdapIdentifierTest::testMissingBindDN, Authentication/Identifier/LdapIdentifierTest::testMissingHost, Authentication/Identifier/LdapIdentifierTest::testHandleError
func TestLdapIdentifier(t *testing.T) {
	ctx := context.Background()
	bindDN := func(u string) string { return "cn=" + u + ",dc=example,dc=com" }

	// Successful bind
	adapter := &fakeLdapAdapter{bindOK: true}
	id, err := authentication.NewLdapIdentifier(authentication.LdapIdentifierConfig{
		Host:    "ldap.example.com",
		BindDN:  bindDN,
		Adapter: adapter,
		Options: map[string]any{"foo": 3, "tls": false},
	})
	if err != nil {
		t.Fatal(err)
	}
	if id.Adapter() != adapter {
		t.Error("Adapter() did not return configured adapter")
	}
	got, err := id.Identify(ctx, map[string]string{"username": "john", "password": "doe"})
	if err != nil {
		t.Fatal(err)
	}
	if adapter.connectHost != "ldap.example.com" || adapter.connectPort != 389 || adapter.connectOptions["foo"] != 3 {
		t.Errorf("connect = %s:%d %v", adapter.connectHost, adapter.connectPort, adapter.connectOptions)
	}
	if adapter.bindDN != "cn=john,dc=example,dc=com" || adapter.bindPassword != "doe" || !adapter.unbound {
		t.Errorf("bind = %s %s unbound=%v", adapter.bindDN, adapter.bindPassword, adapter.unbound)
	}
	if m, ok := got.(map[string]any); !ok || m["username"] != "john" {
		t.Errorf("got = %#v", got)
	}

	// Missing credentials / bind false
	failAdapter := &fakeLdapAdapter{bindOK: false}
	idFail, err := authentication.NewLdapIdentifier(authentication.LdapIdentifierConfig{
		Host:    "ldap.example.com",
		BindDN:  bindDN,
		Adapter: failAdapter,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := idFail.Identify(ctx, map[string]string{"username": "john", "password": "doe"}); err != nil || got != nil {
		t.Errorf("bind false: %v %v", got, err)
	}
	if got, err := idFail.Identify(ctx, map[string]string{}); err != nil || got != nil {
		t.Errorf("empty credentials: %v %v", got, err)
	}

	// Missing bindDN / missing host
	if _, err := authentication.NewLdapIdentifier(authentication.LdapIdentifierConfig{Host: "ldap.example.com", Adapter: adapter}); !errors.Is(err, authentication.ErrMissingBindDN) {
		t.Errorf("missing bindDN err = %v", err)
	}
	if _, err := authentication.NewLdapIdentifier(authentication.LdapIdentifierConfig{BindDN: bindDN, Adapter: adapter}); !errors.Is(err, authentication.ErrMissingHost) {
		t.Errorf("missing host err = %v", err)
	}

	// Handle LDAP error + diagnostic message
	errAdapter := &fakeLdapAdapter{
		bindErr: errors.New("This is an error."),
		diagMsg: "This is another error.",
	}
	idErr, err := authentication.NewLdapIdentifier(authentication.LdapIdentifierConfig{
		Host:    "ldap.example.com",
		BindDN:  bindDN,
		Adapter: errAdapter,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := idErr.Identify(ctx, map[string]string{"username": "john", "password": "doe"}); err != nil || got != nil {
		t.Errorf("ldap error should return nil identity, got %v %v", got, err)
	}
	wantErrs := []string{"This is another error.", "This is an error."}
	if !reflect.DeepEqual(idErr.Errors(), wantErrs) {
		t.Errorf("ldap errors = %v, want %v", idErr.Errors(), wantErrs)
	}
}

// Ports: Authentication/Identifier/Resolver/OrmResolverTest::testFindConfig
func TestOrmResolverCustomFinder(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		table := usersTable(t, kind, dsn)
		var finderCalled bool
		var gotArg any
		table.AddFinder("auth", func(q *orm.Query[AuthUser], args ...any) (*orm.Query[AuthUser], error) {
			finderCalled = true
			if len(args) > 0 {
				gotArg = args[0]
			}
			return q.Where(map[string]any{table.AliasField("username"): "mariano"}), nil
		})
		resolver := authentication.NewOrmResolver(table).
			WithFinder("all").
			WithFinder("auth", map[string]any{"returnCreated": true})

		got, err := resolver.Find(context.Background(), map[string]any{"username": "mariano"}, authentication.ResolverAnd)
		if err != nil {
			t.Fatal(err)
		}
		if !finderCalled {
			t.Fatal("expected custom auth finder to be invoked")
		}
		if m, ok := gotArg.(map[string]any); !ok || m["returnCreated"] != true {
			t.Errorf("finder arg = %#v", gotArg)
		}
		if u, ok := got.(*AuthUser); !ok || u.Username != "mariano" {
			t.Errorf("got = %#v", got)
		}
	})
}

// Ports: Authentication/Identifier/Resolver/ResolverAwareTraitTest::testBuildResolverFromClassName, Authentication/Identifier/Resolver/ResolverAwareTraitTest::testBuildResolverFromArray, Authentication/Identifier/Resolver/ResolverAwareTraitTest::testBuildResolverInvalid, Authentication/Identifier/Resolver/ResolverAwareTraitTest::testBuildResolverMissing, Authentication/Identifier/Resolver/ResolverAwareTraitTest::testBuildResolverMissingClassNameOption, Authentication/Identifier/Resolver/ResolverAwareTraitTest::testGetResolverNotSet
func TestResolverAwareBuild(t *testing.T) {
	testResolver := &recordingResolver{}
	authentication.RegisterResolver("Test", func(_ map[string]any) (authentication.Resolver, error) {
		return testResolver, nil
	})
	authentication.RegisterResolver("Invalid", func(_ map[string]any) (authentication.Resolver, error) {
		return nil, nil
	})
	t.Cleanup(func() {
		authentication.UnregisterResolver("Test")
		authentication.UnregisterResolver("Invalid")
	})

	// From class name
	var a1 authentication.ResolverAware
	a1.SetResolverConfig("Test", nil)
	if r, err := a1.Resolver(); err != nil || r != testResolver {
		t.Errorf("from name: %v %v", r, err)
	}

	// From array config
	var a2 authentication.ResolverAware
	a2.SetResolverConfig("", map[string]any{"className": "Test"})
	if r, err := a2.Resolver(); err != nil || r != testResolver {
		t.Errorf("from config: %v %v", r, err)
	}

	// Invalid resolver
	var a3 authentication.ResolverAware
	a3.SetResolverConfig("Invalid", nil)
	if _, err := a3.Resolver(); !errors.Is(err, authentication.ErrInvalidResolver) {
		t.Errorf("invalid err = %v", err)
	}

	// Missing resolver
	var a4 authentication.ResolverAware
	a4.SetResolverConfig("Missing", nil)
	if _, err := a4.Resolver(); !errors.Is(err, authentication.ErrResolverNotFound) {
		t.Errorf("missing err = %v", err)
	}

	// Missing className option
	var a5 authentication.ResolverAware
	a5.SetResolverConfig("", map[string]any{})
	if _, err := a5.Resolver(); !errors.Is(err, authentication.ErrMissingResolverClassName) {
		t.Errorf("missing className err = %v", err)
	}

	// Resolver not set
	var a6 authentication.ResolverAware
	if _, err := a6.Resolver(); !errors.Is(err, authentication.ErrResolverNotSet) {
		t.Errorf("not set err = %v", err)
	}
}

// Ports: Authentication/Identifier/Resolver/ResolverAwareTraitTest::testSetResolver
func TestResolverAwareSetResolver(t *testing.T) {
	var aware authentication.ResolverAware
	res := &recordingResolver{}
	aware.SetResolver(res)
	got, err := aware.Resolver()
	if err != nil || got != res {
		t.Errorf("SetResolver = %v %v", got, err)
	}
}

// Ports: Authentication/Identifier/IdentifierCollectionTest::testConstruct, Authentication/Identifier/IdentifierCollectionTest::testLoad, Authentication/Identifier/IdentifierCollectionTest::testSet, Authentication/Identifier/IdentifierCollectionTest::testLoadException, Authentication/Identifier/IdentifierCollectionTest::testIsEmpty, Authentication/Identifier/IdentifierCollectionTest::testIterator
func TestIdentifierCollectionBasics(t *testing.T) {
	pw := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{
		Resolver:       &recordingResolver{identity: mariano()},
		PasswordHasher: &recordingHasher{ok: true},
	})
	authentication.RegisterIdentifier("TestPassword", func(_ map[string]any) (authentication.Identifier, error) {
		return pw, nil
	})
	t.Cleanup(func() { authentication.UnregisterIdentifier("TestPassword") })

	// Construct
	c := authentication.NewIdentifierCollection(authentication.NamedIdentifier{Name: "Password", Identifier: pw})
	if c.Get("Password") != pw || !c.Has("Password") {
		t.Error("construct failed")
	}

	// IsEmpty & Load
	empty := authentication.NewIdentifierCollection()
	if !empty.IsEmpty() {
		t.Error("new collection should be empty")
	}
	loaded, err := empty.Load("Authentication.TestPassword", nil)
	if err != nil || loaded != pw || empty.IsEmpty() {
		t.Errorf("load = %v %v empty=%v", loaded, err, empty.IsEmpty())
	}

	// Load exception
	if _, err := empty.Load("Does-not-exist", nil); !errors.Is(err, authentication.ErrIdentifierNotFound) {
		t.Errorf("unknown load err = %v", err)
	}

	// Set & Iterator
	c2 := authentication.NewIdentifierCollection()
	c2.Set("Password", pw)
	var seen []authentication.Identifier
	for _, id := range c2.All() {
		seen = append(seen, id)
	}
	if len(seen) != 1 || seen[0] != pw {
		t.Errorf("iterator = %v", seen)
	}
}

// Ports: Authentication/Identifier/IdentifierCollectionTest::testIdentify
func TestIdentifierCollectionIdentify(t *testing.T) {
	ctx := context.Background()
	pw := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{
		Resolver:       &recordingResolver{identity: map[string]any{"username": "mariano", "password": "h:password"}},
		PasswordHasher: &checkingHasher{},
	})
	c := authentication.NewIdentifierCollection(authentication.NamedIdentifier{Name: "Password", Identifier: pw})

	got, err := c.Identify(ctx, map[string]string{"username": "mariano", "password": "password"})
	if err != nil || got == nil {
		t.Fatalf("identify valid = %v %v", got, err)
	}
	if c.IdentificationProvider() != pw {
		t.Error("expected IdentificationProvider to be PasswordIdentifier")
	}

	got, err = c.Identify(ctx, map[string]string{"username": "mariano", "password": "invalid password"})
	if err != nil || got != nil {
		t.Fatalf("identify invalid = %v %v", got, err)
	}
	if c.IdentificationProvider() != nil {
		t.Error("expected IdentificationProvider to be nil after failure")
	}
}

// Ports: Authentication/Authenticator/AuthenticatorCollectionTest::testConstruct, Authentication/Authenticator/AuthenticatorCollectionTest::testLoad, Authentication/Authenticator/AuthenticatorCollectionTest::testSet, Authentication/Authenticator/AuthenticatorCollectionTest::testLoadException, Authentication/Authenticator/AuthenticatorCollectionTest::testIsEmpty, Authentication/Authenticator/AuthenticatorCollectionTest::testIterator
func TestAuthenticatorCollection(t *testing.T) {
	ids := authentication.NewIdentifierCollection()
	form := authentication.NewFormAuthenticator(ids, authentication.FormAuthenticatorConfig{})

	authentication.RegisterAuthenticator("TestForm", func(id authentication.Identifier, _ map[string]any) (authentication.Authenticator, error) {
		return authentication.NewFormAuthenticator(id, authentication.FormAuthenticatorConfig{}), nil
	})
	t.Cleanup(func() { authentication.UnregisterAuthenticator("TestForm") })

	// Construct
	c := authentication.NewAuthenticatorCollection(ids, authentication.NamedAuthenticator{Name: "Form", Authenticator: form})
	if c.Get("Form") != form || !c.Has("Form") {
		t.Error("construct failed")
	}

	// IsEmpty & Load
	empty := authentication.NewAuthenticatorCollection(ids)
	if !empty.IsEmpty() {
		t.Error("new collection should be empty")
	}
	loaded, err := empty.Load("Authentication.TestForm", nil)
	if err != nil || empty.IsEmpty() {
		t.Fatalf("load = %v %v", loaded, err)
	}
	if _, ok := loaded.(*authentication.FormAuthenticator); !ok {
		t.Errorf("loaded = %T, want *FormAuthenticator", loaded)
	}

	// Load exception
	if _, err := empty.Load("Does-not-exist", nil); !errors.Is(err, authentication.ErrAuthenticatorNotFound) {
		t.Errorf("unknown load err = %v", err)
	}

	// Set & Iterator
	c2 := authentication.NewAuthenticatorCollection(ids)
	c2.Set("Form", form)
	var seen []authentication.Authenticator
	for _, a := range c2.All() {
		seen = append(seen, a)
	}
	if len(seen) != 1 || seen[0] != form {
		t.Errorf("iterator = %v", seen)
	}
}

type stubAuth struct {
	id authentication.Identifier
}

func (s *stubAuth) Authenticate(_ *cakehttp.ServerRequest) (*authentication.Result, error) {
	return authentication.NewResult(map[string]any{"ok": true}, authentication.StatusSuccess), nil
}
func (s *stubAuth) Identifier() authentication.Identifier { return s.id }

// Ports: Authentication/Authenticator/AbstractAuthenticatorTest::testGetIdentifier, Authentication/Authenticator/AbstractAuthenticatorTest::testSetIdentifier
func TestAuthenticatorGetSetIdentifier(t *testing.T) {
	id1 := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{})
	id2 := authentication.NewTokenIdentifier(authentication.TokenIdentifierConfig{TokenField: "api_key"})

	auth := authentication.NewFormAuthenticator(id1, authentication.FormAuthenticatorConfig{})
	if auth.Identifier() != id1 {
		t.Error("Identifier() did not return initial identifier")
	}
	auth.SetIdentifier(id2)
	if auth.Identifier() != id2 {
		t.Error("SetIdentifier() did not replace identifier")
	}
	_ = &stubAuth{id: id1}
}
