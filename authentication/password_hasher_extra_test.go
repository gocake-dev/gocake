package authentication_test

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/utility"
)

func withTestSalt(t *testing.T, salt string) {
	t.Helper()
	prev, had := utility.Salt()
	utility.SetSalt(salt)
	t.Cleanup(func() {
		if had == nil {
			utility.SetSalt(prev)
		}
	})
}

// Ports: Authentication/PasswordHasher/LegacyPasswordHasherTest::testHashAndCheck, Authentication/PasswordHasher/LegacyPasswordHasherTest::testNeedsRehash
func TestLegacyPasswordHasher(t *testing.T) {
	withTestSalt(t, "YJfIxfs2guVoUubWDYhG93b0qyJfIxfs2guwvniR2G0FgaC9mi")

	hasher := authentication.NewLegacyPasswordHasher(authentication.LegacyPasswordHasherConfig{
		HashType: "md5",
	})
	pw, err := hasher.Hash("foo")
	if err != nil {
		t.Fatal(err)
	}
	if !hasher.Check("foo", pw) {
		t.Error("expected md5 password to match")
	}
	if hasher.Check("bar", pw) {
		t.Error("expected wrong password to fail")
	}

	hasher.SetHashType("sha1")
	if hasher.Check("foo", pw) {
		t.Error("md5 hash must not match under sha1")
	}

	// Salt check
	hasher.SetHashType("sha256")
	salted, err := hasher.Hash("saltcheck")
	if err != nil {
		t.Fatal(err)
	}
	if !hasher.Check("saltcheck", salted) {
		t.Error("salted sha256 password should match")
	}
	hasher.SetSalt(false)
	if hasher.Check("saltcheck", salted) {
		t.Error("salted hash must not match when salt disabled")
	}

	unsalted, err := hasher.Hash("saltcheck")
	if err != nil {
		t.Fatal(err)
	}
	if !hasher.Check("saltcheck", unsalted) {
		t.Error("unsalted password should match")
	}
	hasher.SetSalt(true)
	if hasher.Check("saltcheck", unsalted) {
		t.Error("unsalted hash must not match when salt enabled")
	}

	// NeedsRehash delegates to DefaultPasswordHasher (bcrypt cost 10).
	sum := md5.Sum([]byte("foo"))
	if !hasher.NeedsRehash(hex.EncodeToString(sum[:])) {
		t.Error("md5 hash should need rehash")
	}
	if !hasher.NeedsRehash("bar") {
		t.Error("plain string should need rehash")
	}
	if hasher.NeedsRehash("$2y$10$juOA0XVFpvZa0KTxRxEYVuX5kIS7U1fKDRcxyYhhUQECN1oHYnBMy") {
		t.Error("default-cost bcrypt hash should not need rehash")
	}
}

// Ports: Authentication/PasswordHasher/FallbackPasswordHasherTest::testHash, Authentication/PasswordHasher/FallbackPasswordHasherTest::testCheck, Authentication/PasswordHasher/FallbackPasswordHasherTest::testCheckWithConfigs, Authentication/PasswordHasher/FallbackPasswordHasherTest::testNeedsRehash
func TestFallbackPasswordHasher(t *testing.T) {
	withTestSalt(t, "YJfIxfs2guVoUubWDYhG93b0qyJfIxfs2guwvniR2G0FgaC9mi")

	legacy := authentication.NewLegacyPasswordHasher(authentication.LegacyPasswordHasherConfig{})
	def := authentication.DefaultPasswordHasher{}

	// First hasher is used for Hash.
	fb := authentication.NewFallbackPasswordHasher(legacy, def)
	legacyHash, err := legacy.Hash("foo")
	if err != nil {
		t.Fatal(err)
	}
	gotHash, err := fb.Hash("foo")
	if err != nil {
		t.Fatal(err)
	}
	if gotHash != legacyHash {
		t.Errorf("Hash = %q, want %q", gotHash, legacyHash)
	}

	// Check tries all configured hashers.
	defHash, err := def.Hash("foo")
	if err != nil {
		t.Fatal(err)
	}
	if !fb.Check("foo", defHash) || !fb.Check("foo", legacyHash) {
		t.Error("FallbackPasswordHasher should verify both default and legacy hashes")
	}
	if fb.Check("wrong", defHash) {
		t.Error("wrong password should fail")
	}

	// Check with different configs per hasher.
	md5Legacy := authentication.NewLegacyPasswordHasher(authentication.LegacyPasswordHasherConfig{HashType: "md5"})
	fbConfigs := authentication.NewFallbackPasswordHasher(def, md5Legacy)
	md5Hash, err := md5Legacy.Hash("foo")
	if err != nil {
		t.Fatal(err)
	}
	if defHash == md5Hash {
		t.Fatal("default and md5 hashes should differ")
	}
	if !fbConfigs.Check("foo", defHash) || !fbConfigs.Check("foo", md5Hash) {
		t.Error("FallbackPasswordHasher with configs should verify both hashes")
	}

	// NeedsRehash delegates to the first hasher.
	fbMigrate := authentication.NewFallbackPasswordHasher(def, legacy)
	if !fbMigrate.NeedsRehash(legacyHash) {
		t.Error("legacy hash should need rehash when default is first")
	}
	if fbMigrate.NeedsRehash(defHash) {
		t.Error("default hash should not need rehash when default is first")
	}
}

// Ports: Authentication/PasswordHasher/PasswordHasherFactoryTest::testBuild, Authentication/PasswordHasher/PasswordHasherFactoryTest::testBuildMissingHasher, Authentication/PasswordHasher/PasswordHasherFactoryTest::testBuildInvalidHasher
func TestPasswordHasherFactory(t *testing.T) {
	h, err := authentication.BuildPasswordHasher("Authentication.Default", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := h.(authentication.DefaultPasswordHasher); !ok {
		t.Errorf("got %T, want DefaultPasswordHasher", h)
	}

	h, err = authentication.BuildPasswordHasher("", map[string]any{
		"className":   "Authentication.Default",
		"hashOptions": map[string]any{"cost": 4},
	})
	if err != nil {
		t.Fatal(err)
	}
	dh, ok := h.(authentication.DefaultPasswordHasher)
	if !ok || dh.Cost() != 4 {
		t.Errorf("got %#v, want cost 4", h)
	}

	// Custom plugin hasher registration.
	authentication.RegisterPasswordHasher("TestPlugin.Legacy", func(_ map[string]any) (authentication.PasswordHasher, error) {
		return authentication.NewLegacyPasswordHasher(authentication.LegacyPasswordHasherConfig{HashType: "md5"}), nil
	})
	t.Cleanup(func() { authentication.UnregisterPasswordHasher("TestPlugin.Legacy") })

	pluginHasher, err := authentication.BuildPasswordHasher("TestPlugin.Legacy", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pluginHasher.(*authentication.LegacyPasswordHasher); !ok {
		t.Errorf("got %T, want *LegacyPasswordHasher", pluginHasher)
	}

	// Missing hasher.
	if _, err := authentication.BuildPasswordHasher("FooBar", nil); !errors.Is(err, authentication.ErrPasswordHasherNotFound) {
		t.Errorf("missing hasher err = %v, want ErrPasswordHasherNotFound", err)
	}

	// Invalid hasher (constructor returns nil).
	authentication.RegisterPasswordHasher("Invalid", func(_ map[string]any) (authentication.PasswordHasher, error) {
		return nil, nil
	})
	t.Cleanup(func() { authentication.UnregisterPasswordHasher("Invalid") })

	if _, err := authentication.BuildPasswordHasher("Invalid", nil); !errors.Is(err, authentication.ErrInvalidPasswordHasher) {
		t.Errorf("invalid hasher err = %v, want ErrInvalidPasswordHasher", err)
	}
}

// Ports: Authentication/PasswordHasher/PasswordHasherTraitTest::testGetPasswordHasher, Authentication/PasswordHasher/PasswordHasherTraitTest::testSetPasswordHasher
func TestPasswordHasherAware(t *testing.T) {
	var aware authentication.PasswordHasherAware
	if _, ok := aware.PasswordHasher().(authentication.DefaultPasswordHasher); !ok {
		t.Errorf("default hasher = %T, want DefaultPasswordHasher", aware.PasswordHasher())
	}
	custom := &recordingHasher{ok: true}
	aware.SetPasswordHasher(custom)
	if aware.PasswordHasher() != custom {
		t.Error("SetPasswordHasher did not replace hasher")
	}
}
