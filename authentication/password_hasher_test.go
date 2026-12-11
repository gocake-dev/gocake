package authentication

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

// Ports: Authentication/PasswordHasher/DefaultPasswordHasherTest::testNeedsRehash
// Legacy hashes are recognised so they can be upgraded at the next login;
// fresh hashes are not.
func TestNeedsRehash(t *testing.T) {
	h := DefaultPasswordHasher{}
	sum := md5.Sum([]byte("foo"))
	if !h.NeedsRehash(hex.EncodeToString(sum[:])) {
		t.Error("an md5 hash needs a rehash")
	}
	hash, err := h.Hash("foo")
	if err != nil {
		t.Fatal(err)
	}
	if h.NeedsRehash(hash) {
		t.Error("a fresh hash does not need a rehash")
	}
}

// Ports: Authentication/PasswordHasher/DefaultPasswordHasherTest::testNeedsRehashWithDifferentOptions
// Raising the cost makes older hashes due for a rehash.
func TestNeedsRehashWithDifferentOptions(t *testing.T) {
	hash, err := mustHasher(t, 10).Hash("foo")
	if err != nil {
		t.Fatal(err)
	}
	if !mustHasher(t, 12).NeedsRehash(hash) {
		t.Error("a cost 10 hash needs a rehash at cost 12")
	}
}

// Stored passwords are bcrypt hashes that verify the right password only;
// over-long passwords are refused rather than silently truncated.
func TestHashAndCheck(t *testing.T) {
	h := DefaultPasswordHasher{}
	hash, err := h.Hash("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$2") || len(hash) != 60 || strings.Contains(hash, "correct horse") {
		t.Errorf("hash = %q", hash)
	}
	if !h.Check("correct horse", hash) || h.Check("correct horsE", hash) || h.Check("x", "not a hash") {
		t.Error("Check")
	}
	if _, err := h.Hash(strings.Repeat("a", 73)); !errors.Is(err, ErrPasswordTooLong) {
		t.Errorf("73 bytes: %v", err)
	}
}

func mustHasher(t *testing.T, cost int) DefaultPasswordHasher {
	t.Helper()
	h, err := NewDefaultPasswordHasher(cost)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// A password longer than bcrypt's 72 bytes never matches, although bcrypt
// would compare only its first 72 bytes: otherwise any suffix of a long
// password would log in (REV-11).
func TestCheckRefusesOverlongPassword(t *testing.T) {
	h := mustHasher(t, 4)
	long := strings.Repeat("a", 72)
	hash, err := h.Hash(long)
	if err != nil {
		t.Fatal(err)
	}
	if !h.Check(long, hash) {
		t.Fatal("72 bytes must match")
	}
	if h.Check(long+"b", hash) {
		t.Error("73 bytes matched a 72-byte password's hash")
	}
}

// A cost bcrypt cannot use is a configuration error, not a hasher that
// silently hashes at cost 10 and then wants every hash rehashed (REV-11).
func TestNewDefaultPasswordHasherCost(t *testing.T) {
	for _, cost := range []int{-1, 0, 3, 32} {
		if _, err := NewDefaultPasswordHasher(cost); !errors.Is(err, ErrInvalidCost) {
			t.Errorf("cost %d: %v", cost, err)
		}
	}
	h := mustHasher(t, 4)
	hash, err := h.Hash("foo")
	if err != nil {
		t.Fatal(err)
	}
	if h.Cost() != 4 || h.NeedsRehash(hash) || !strings.HasPrefix(hash, "$2a$04$") {
		t.Errorf("cost %d, hash %q", h.Cost(), hash)
	}
	if (DefaultPasswordHasher{}).Cost() != 10 {
		t.Error("the zero value is cost 10")
	}
}
