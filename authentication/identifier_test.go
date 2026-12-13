package authentication_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// recordingResolver returns a fixed identity and records how it was asked.
type recordingResolver struct {
	identity   any
	calls      int
	conditions map[string]any
	joinType   string
}

func (r *recordingResolver) Find(_ context.Context, conditions map[string]any, joinType string) (any, error) {
	r.calls++
	r.conditions = conditions
	r.joinType = joinType
	return r.identity, nil
}

// recordingHasher answers Check with ok and records its calls.
type recordingHasher struct {
	ok          bool
	checks      [][2]string
	rehashCalls []string
	rehash      bool
}

func (h *recordingHasher) Hash(password string) (string, error) { return "h:" + password, nil }
func (h *recordingHasher) Check(password, hash string) bool {
	h.checks = append(h.checks, [2]string{password, hash})
	return h.ok
}
func (h *recordingHasher) NeedsRehash(hash string) bool {
	h.rehashCalls = append(h.rehashCalls, hash)
	return h.rehash
}

func mariano() map[string]any {
	return map[string]any{"username": "mariano", "password": "h45hedpa55w0rd"}
}

// Ports: Authentication/Identifier/PasswordIdentifierTest::testIdentifyValid, Authentication/Identifier/PasswordIdentifierTest::testIdentifyNeedsRehash, Authentication/Identifier/PasswordIdentifierTest::testIdentifyInvalidPassword, Authentication/Identifier/PasswordIdentifierTest::testIdentifyEmptyPassword
// A user is identified only when the hasher accepts the password, and the
// identifier remembers whether the stored hash is out of date so the
// application can upgrade it.
func TestPasswordIdentifierIdentify(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		password string
		ok       bool
		rehash   bool
	}{{"password", true, false}, {"password", true, true}, {"wrongpassword", false, false}, {"", false, false}} {
		resolver := &recordingResolver{identity: mariano()}
		hasher := &recordingHasher{ok: tc.ok, rehash: tc.rehash}
		id := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{Resolver: resolver, PasswordHasher: hasher})
		got, err := id.Identify(ctx, map[string]string{"username": "mariano", "password": tc.password})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(resolver.conditions, map[string]any{"username": "mariano"}) || resolver.joinType != authentication.ResolverOr {
			t.Errorf("resolver asked %v %s", resolver.conditions, resolver.joinType)
		}
		if len(hasher.checks) != 1 || hasher.checks[0] != [2]string{tc.password, "h45hedpa55w0rd"} {
			t.Errorf("checks = %v", hasher.checks)
		}
		if tc.ok != (got != nil) {
			t.Errorf("%q: identity = %v", tc.password, got)
		}
		if id.NeedsPasswordRehash() != tc.rehash {
			t.Errorf("%q: NeedsPasswordRehash = %v", tc.password, id.NeedsPasswordRehash())
		}
	}
}

// Ports: Authentication/Identifier/PasswordIdentifierTest::testIdentifyNoPassword, Authentication/Identifier/PasswordIdentifierTest::testIdentifyMissingCredentials, Authentication/Identifier/PasswordIdentifierTest::testIdentifyPasswordAgainstNullValue, Authentication/Identifier/PasswordIdentifierTest::testIdentifyInvalidUser
// Without a password the user is found without a check; without a
// username nothing is looked up; a user without a hash never logs in; an
// unknown user still costs a password check, as CakePHP does. Both are
// checked against a hash the hasher made, not "" (HOST-05).
func TestPasswordIdentifierEdgeCases(t *testing.T) {
	ctx := context.Background()
	resolver := &recordingResolver{identity: mariano()}
	hasher := &recordingHasher{}
	id := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{Resolver: resolver, PasswordHasher: hasher})
	if got, _ := id.Identify(ctx, map[string]string{"username": "mariano"}); got == nil || len(hasher.checks) != 0 {
		t.Errorf("no password: %v, checks %v", got, hasher.checks)
	}
	resolver.calls = 0
	if got, _ := id.Identify(ctx, map[string]string{}); got != nil || resolver.calls != 0 {
		t.Errorf("no credentials: %v, %d finds", got, resolver.calls)
	}
	dummy := [2]string{"password", "h:gocake: no such account"}
	resolver.identity = map[string]any{"username": "mariano", "password": nil}
	if got, _ := id.Identify(ctx, map[string]string{"username": "mariano", "password": "password"}); got != nil {
		t.Errorf("null hash: %v", got)
	}
	if len(hasher.checks) != 1 || hasher.checks[0] != dummy {
		t.Errorf("null hash checks = %v", hasher.checks)
	}
	resolver.identity = nil
	if got, _ := id.Identify(ctx, map[string]string{"username": "does-not", "password": "password"}); got != nil {
		t.Errorf("unknown user: %v", got)
	}
	if len(hasher.checks) != 2 || hasher.checks[1] != dummy {
		t.Errorf("unknown user checks = %v", hasher.checks)
	}
	if len(hasher.rehashCalls) != 0 {
		t.Errorf("a refused login asked about rehashing: %v", hasher.rehashCalls)
	}
}

// costHasher is bcrypt at a low cost that records the hashes it checks.
type costHasher struct {
	authentication.DefaultPasswordHasher
	checked *[]string
}

func (h costHasher) Check(password, hash string) bool {
	*h.checked = append(*h.checked, hash)
	return h.DefaultPasswordHasher.Check(password, hash)
}

// An unknown account's password is checked against a real hash at the
// hasher's cost, so that the failed login takes as long as one with a
// wrong password: bcrypt refuses "" without hashing, which would let
// response times tell which accounts exist. The dummy hash is made once
// per hasher, not on every login.
func TestPasswordIdentifierUnknownUserCostsAHash(t *testing.T) {
	ctx := context.Background()
	var checked []string
	bcryptHasher, err := authentication.NewDefaultPasswordHasher(5)
	if err != nil {
		t.Fatal(err)
	}
	hasher := costHasher{bcryptHasher, &checked}
	for range 2 {
		id := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{
			Resolver: &recordingResolver{}, PasswordHasher: hasher,
		})
		if got, err := id.Identify(ctx, map[string]string{"username": "nobody", "password": "secret"}); got != nil || err != nil {
			t.Fatalf("unknown user: %v, %v", got, err)
		}
	}
	if len(checked) != 2 || checked[0] != checked[1] {
		t.Fatalf("checked %q, want the same dummy hash twice", checked)
	}
	if hasher.NeedsRehash(checked[0]) {
		t.Fatalf("dummy hash %q is not a bcrypt hash at the hasher's cost", checked[0])
	}
}

func TestPasswordIdentifierEmptyHashAndDefaultTimingEqualization(t *testing.T) {
	ctx := context.Background()

	// Stored empty string hash (e.g. OAuth-only user) must still trigger dummy check.
	resolver := &recordingResolver{identity: map[string]any{"username": "oauth-user", "password": ""}}
	hasher := &recordingHasher{}
	id := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{
		Resolver: resolver, PasswordHasher: hasher,
	})
	if got, err := id.Identify(ctx, map[string]string{"username": "oauth-user", "password": "secret"}); got != nil || err != nil {
		t.Fatalf("empty stored hash: got=%v err=%v", got, err)
	}
	if len(hasher.checks) != 1 || hasher.checks[0] != [2]string{"secret", "h:gocake: no such account"} {
		t.Fatalf("empty stored hash checks = %v", hasher.checks)
	}

	// DefaultPasswordHasher (cost 10) must run dummy bcrypt verification when user is absent.
	var checked []string
	defHasher := costHasher{authentication.DefaultPasswordHasher{}, &checked}
	idDef := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{
		Resolver: &recordingResolver{}, PasswordHasher: defHasher,
	})
	if got, err := idDef.Identify(ctx, map[string]string{"username": "missing", "password": "secret"}); got != nil || err != nil {
		t.Fatalf("missing user default hasher: got=%v err=%v", got, err)
	}
	if len(checked) != 1 || defHasher.NeedsRehash(checked[0]) {
		t.Fatalf("default dummy hash checks = %q, expected valid default-cost bcrypt hash", checked)
	}
}

// Ports: Authentication/Identifier/PasswordIdentifierTest::testIdentifyMultiField, Authentication/Identifier/PasswordIdentifierTest::testDefaultPasswordHasher, Authentication/Identifier/PasswordIdentifierTest::testCustomPasswordHasher
// A login may use any of several columns (email or username), and the
// hasher defaults to bcrypt unless the application gives its own.
func TestPasswordIdentifierFieldsAndHasher(t *testing.T) {
	user := map[string]any{"username": "mariano", "email": "mariano@example.com", "password": "h45hedpa55w0rd"}
	resolver := &recordingResolver{identity: user}
	hasher := &recordingHasher{ok: true}
	id := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{
		UsernameFields: []string{"email", "username"}, Resolver: resolver, PasswordHasher: hasher,
	})
	got, err := id.Identify(context.Background(), map[string]string{"username": "mariano@example.com", "password": "password"})
	if err != nil || !reflect.DeepEqual(got, user) {
		t.Errorf("identity = %v, %v", got, err)
	}
	want := map[string]any{"username": "mariano@example.com", "email": "mariano@example.com"}
	if !reflect.DeepEqual(resolver.conditions, want) || resolver.joinType != "OR" {
		t.Errorf("resolver asked %v %s", resolver.conditions, resolver.joinType)
	}
	if len(hasher.rehashCalls) != 1 || hasher.rehashCalls[0] != "h45hedpa55w0rd" {
		t.Errorf("needsRehash calls = %v", hasher.rehashCalls)
	}
	if id.PasswordHasher() != authentication.PasswordHasher(hasher) {
		t.Error("custom hasher not used")
	}
	def := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{Resolver: resolver})
	if _, ok := def.PasswordHasher().(authentication.DefaultPasswordHasher); !ok {
		t.Errorf("default hasher = %T", def.PasswordHasher())
	}
}

// AuthUser is the entity of the plugin's users fixture.
type AuthUser struct {
	ID       int
	Username string
	Password string
}

// usersTable creates the users fixture on a fresh database and returns
// its table.
func usersTable(t *testing.T, kind, dsn string) *orm.Table[AuthUser] {
	t.Helper()
	name := fmt.Sprintf("authn_%s_%s", strings.ReplaceAll(t.Name(), "/", "_"), kind)
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig(name, config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	ctx := context.Background()
	for _, stmt := range []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY, username VARCHAR(255), password VARCHAR(255))",
		"INSERT INTO users (id, username, password) VALUES (1, 'mariano', '$2y$10$u05j8FjsvLBNdfhBhc21LOuVMpzpabVXQ9OpC2wO3pSO0q6t7HHMO'), (2, 'nate', 'x'), (3, 'larry', 'x'), (4, 'garrett', 'x'), (5, 'luigiano', 'x')",
	} {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	return orm.NewTable[AuthUser](orm.TableConfig{Alias: "Users", Connection: name})
}

// Ports: Authentication/Identifier/Resolver/OrmResolverTest::testFindDefault, Authentication/Identifier/Resolver/OrmResolverTest::testFindAnd, Authentication/Identifier/Resolver/OrmResolverTest::testFindOr, Authentication/Identifier/Resolver/OrmResolverTest::testFindMissing, Authentication/Identifier/Resolver/OrmResolverTest::testFindMultipleValues
// The ORM resolver turns credentials into conditions on the users table,
// joined by AND or OR, with lists as IN, on every database.
func TestOrmResolverFind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		resolver := authentication.NewOrmResolver(usersTable(t, kind, dsn))
		ctx := context.Background()
		id := func(conditions map[string]any, join string) int {
			t.Helper()
			got, err := resolver.Find(ctx, conditions, join)
			if err != nil {
				t.Fatal(err)
			}
			if got == nil {
				return 0
			}
			return got.(*AuthUser).ID
		}
		if got := id(map[string]any{"username": "mariano"}, "AND"); got != 1 {
			t.Errorf("default: %d", got)
		}
		if got := id(map[string]any{"id": 1, "username": "mariano"}, "AND"); got != 1 {
			t.Errorf("AND: %d", got)
		}
		if got := id(map[string]any{"id": 1, "username": "luigiano"}, "OR"); got != 1 {
			t.Errorf("OR: %d", got)
		}
		if got := id(map[string]any{"id": 1, "username": "luigiano"}, "AND"); got != 0 {
			t.Errorf("missing: %d", got)
		}
		if got := id(map[string]any{"username": []string{"luigiano", "mariano"}}, "AND"); got != 1 {
			t.Errorf("multiple values: %d", got)
		}
		if _, err := resolver.Find(ctx, map[string]any{"id": 1}, "XOR"); err == nil {
			t.Error("unknown join type accepted")
		}
	})
}
