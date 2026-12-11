package utility

import (
	"errors"
	"regexp"
	"testing"
)

// Ports: Utility/SecurityTest::testSalt, Utility/SecurityTest::testGetSetSalt
// The salt is the root of every token the framework signs, so what is set
// must be what is read back.
func TestSalt(t *testing.T) {
	security.mu.Lock()
	savedSalt, savedSet := security.salt, security.set
	security.set = false
	security.mu.Unlock()
	t.Cleanup(func() {
		security.mu.Lock()
		security.salt, security.set = savedSalt, savedSet
		security.mu.Unlock()
	})

	if _, err := Salt(); !errors.Is(err, ErrSaltNotSet) {
		t.Fatalf("Salt() before SetSalt: err = %v, want ErrSaltNotSet", err)
	}
	SetSalt("foobarbaz")
	got, err := Salt()
	if err != nil || got != "foobarbaz" {
		t.Fatalf("Salt() = %q, %v; want foobarbaz", got, err)
	}
}

// Ports: Utility/SecurityTest::testRandomBytes
// Tokens are made of random bytes; they must have the asked length and be
// raw bytes, not text.
func TestRandomBytes(t *testing.T) {
	for _, n := range []int{16, 64} {
		b, err := RandomBytes(n)
		if err != nil || len(b) != n {
			t.Fatalf("RandomBytes(%d) = %d bytes, %v", n, len(b), err)
		}
	}
	b, _ := RandomBytes(64)
	if !regexp.MustCompile(`[^0-9a-f]`).Match(b) {
		t.Errorf("RandomBytes(64) looks like hex text: %q", b)
	}
	if _, err := RandomBytes(0); !errors.Is(err, ErrInvalidLength) {
		t.Errorf("RandomBytes(0): err = %v, want ErrInvalidLength", err)
	}
}

// Ports: Utility/SecurityTest::testRandomString
// Random strings are hexadecimal of exactly the asked length, odd lengths
// included.
func TestRandomString(t *testing.T) {
	hexOnly := regexp.MustCompile(`^[0-9a-f]+$`)
	for _, n := range []int{7, 64} {
		s, err := RandomString(n)
		if err != nil || len(s) != n || !hexOnly.MatchString(s) {
			t.Errorf("RandomString(%d) = %q, %v", n, s, err)
		}
	}
}

// withSecurityState restores the package's security settings after a test
// that changes them.
func withSecurityState(t *testing.T) {
	t.Helper()
	security.mu.Lock()
	saved := struct {
		salt       string
		set        bool
		hashType   string
		engine     Engine
		rawKeyMode bool
	}{security.salt, security.set, security.hashType, security.engine, security.rawKeyMode}
	security.mu.Unlock()
	t.Cleanup(func() {
		security.mu.Lock()
		defer security.mu.Unlock()
		security.salt, security.set, security.hashType = saved.salt, saved.set, saved.hashType
		security.engine, security.rawKeyMode = saved.engine, saved.rawKeyMode
	})
}

// Ports: Utility/SecurityTest::testHash
// Hash lengths follow the algorithm, the default type is settable, and a
// salted digest is the digest of salt followed by the data, which is what
// lets values hashed by CakePHP be compared.
func TestHash(t *testing.T) {
	withSecurityState(t)
	SetSalt("app salt")
	key := "someKey"
	length := func(algorithm string, salted bool) int {
		t.Helper()
		var s string
		var err error
		if salted {
			s, err = HashWithAppSalt(key, algorithm)
		} else {
			s, err = Hash(key, algorithm, "")
		}
		if err != nil {
			t.Fatalf("Hash(%q, %q): %v", key, algorithm, err)
		}
		return len(s)
	}
	for _, c := range []struct {
		algorithm string
		want      int
	}{{"", 40}, {"sha1", 40}, {"md5", 32}, {"sha256", 64}} {
		for _, salted := range []bool{false, true} {
			if got := length(c.algorithm, salted); got != c.want {
				t.Errorf("len(Hash(%q, salted %v)) = %d, want %d", c.algorithm, salted, got, c.want)
			}
		}
	}
	for _, algorithm := range []string{"", "sha1", "SHA1"} {
		if got, _ := Hash(key, algorithm, "someHash"); got != "e38fcb877dccb6a94729a81523851c931a46efb1" {
			t.Errorf("Hash(%q, %q, someHash) = %s", key, algorithm, got)
		}
	}
	SetHashType("md5")
	if HashType() != "md5" || length("", false) != 32 || length("", true) != 32 {
		t.Errorf("after SetHashType(md5): type %q, lengths %d, %d", HashType(), length("", false), length("", true))
	}
}

// Digests must match PHP's hash() for every name offered, or values hashed
// on one side cannot be checked on the other. Vectors from openssl and the
// algorithms' published test values.
func TestHashVectors(t *testing.T) {
	for _, c := range []struct{ algorithm, data, want string }{
		{"md5", "", "d41d8cd98f00b204e9800998ecf8427e"},
		{"sha3-256", "abc", "3a985da74fe225b2045c172d6bd390bd855f086e3e9d525b46bfe24511431532"},
		{"sha512/256", "", "c672b8d1ef56ed28ab87c3622c5114069bdd3ad7b8f9737498d0c01ecef0967a"},
		{"crc32b", "The quick brown fox jumps over the lazy dog", "414fa339"},
		{"fnv1a32", "", "811c9dc5"},
		{"adler32", "Wikipedia", "11e60398"},
	} {
		if got, err := Hash(c.data, c.algorithm, ""); err != nil || got != c.want {
			t.Errorf("Hash(%q, %q) = %s, %v; want %s", c.data, c.algorithm, got, err, c.want)
		}
	}
}

// Ports: Utility/SecurityTest::testInvalidHashTypeException
// An unknown algorithm is an error naming the available ones, never a
// silent fallback to another digest.
func TestHashUnknownAlgorithm(t *testing.T) {
	_, err := Hash("test", "doesnotexist", "")
	if !errors.Is(err, ErrUnknownHash) {
		t.Fatalf("err = %v, want ErrUnknownHash", err)
	}
	if !regexp.MustCompile("the hash type `doesnotexist` was not found. Available algorithms are: `\\w+").MatchString(err.Error()) {
		t.Errorf("message = %q", err)
	}
}

// Ports: Utility/SecurityTest::testInsecureRandomBytes
// Insecure random bytes still have the asked length and are binary.
func TestInsecureRandomBytes(t *testing.T) {
	if b := InsecureRandomBytes(16); len(b) != 16 {
		t.Errorf("len = %d, want 16", len(b))
	}
	b := InsecureRandomBytes(64)
	if len(b) != 64 || !regexp.MustCompile(`[^0-9a-f]`).Match(b) {
		t.Errorf("InsecureRandomBytes(64) = %q", b)
	}
	if b := InsecureRandomBytes(0); len(b) != 0 {
		t.Errorf("InsecureRandomBytes(0) = %q", b)
	}
}

// Ports: Utility/SecurityTest::testConstantEquals
// Comparing secrets must be exact: different lengths, prefixes and
// multi-byte text all count. (The PHP rows with non-string operands are
// rejected by Go's types.)
func TestConstantEquals(t *testing.T) {
	snowman := "\xe2\x98\x83"
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"abcde", "abcde", true},
		{"abcdef", "abcde", false},
		{"abcde", "abcdef", false},
		{"a", "abcdef", false},
		{"abcde", "", false},
		{snowman, snowman, true},
		{snowman + snowman + snowman, snowman, false},
	} {
		if got := ConstantEquals(c.a, c.b); got != c.want {
			t.Errorf("ConstantEquals(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

type otherEngine struct{ AES256CBC }

// Ports: Utility/SecurityTest::testEngineEquivalence
// The cipher is replaceable, and the one set is the one used.
func TestEngine(t *testing.T) {
	withSecurityState(t)
	if _, ok := CurrentEngine().(AES256CBC); !ok {
		t.Fatalf("default engine = %T, want AES256CBC", CurrentEngine())
	}
	e := &otherEngine{}
	SetEngine(e)
	if CurrentEngine() != Engine(e) {
		t.Errorf("CurrentEngine() = %v, want the engine set", CurrentEngine())
	}
}

// Ports: Utility/SecurityTest::testEncryptDecrypt, Utility/SecurityTest::testEncryptDecryptFalseyData
// Encrypted data must differ from the text and from every other encryption
// of it (random IV), and decrypt back exactly, empty text included.
func TestEncryptDecrypt(t *testing.T) {
	withSecurityState(t)
	SetSalt("app salt")
	key := []byte("This key is longer than 32 bytes long.")
	txt := []byte("The quick brown fox")
	result, err := Encrypt(txt, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := Encrypt(txt, key, nil)
	if string(result) == string(txt) || string(result) == string(again) {
		t.Errorf("Encrypt is not encrypting with a fresh IV: %q, %q", result, again)
	}
	if got, err := Decrypt(result, key, nil); err != nil || string(got) != string(txt) {
		t.Errorf("Decrypt = %q, %v", got, err)
	}
	key = []byte("This is a key that is long enough to be ok.")
	for _, plain := range []string{"", "0"} {
		enc, _ := Encrypt([]byte(plain), key, nil)
		if got, err := Decrypt(enc, key, nil); err != nil || string(got) != plain {
			t.Errorf("Decrypt(Encrypt(%q)) = %q, %v", plain, got, err)
		}
	}
}

// Ports: Utility/SecurityTest::testEncryptDecryptRawKey
// Raw-key mode works on its own, and data from one mode does not decrypt in
// the other, so switching modes cannot silently read garbage.
func TestEncryptDecryptRawKey(t *testing.T) {
	withSecurityState(t)
	SetSalt("app salt")
	key := []byte("This key is longer than 32 bytes long.")
	txt := []byte("The quick brown fox")
	SetEncryptWithRawKey(true)
	result, _ := Encrypt(txt, key, nil)
	again, _ := Encrypt(txt, key, nil)
	if string(result) == string(txt) || string(result) == string(again) {
		t.Errorf("not encrypted with a fresh IV")
	}
	if got, err := Decrypt(result, key, nil); err != nil || string(got) != string(txt) {
		t.Errorf("raw-key Decrypt = %q, %v", got, err)
	}
	SetEncryptWithRawKey(false)
	old, _ := Encrypt(txt, key, nil)
	if got, err := Decrypt(old, key, nil); err != nil || string(got) != string(txt) {
		t.Errorf("Decrypt = %q, %v", got, err)
	}
	if _, err := Decrypt(result, key, nil); !errors.Is(err, ErrDecrypt) {
		t.Errorf("raw-key data decrypted in the other mode: err = %v", err)
	}
}

// Ports: Utility/SecurityTest::testDecryptKeyFailure, Utility/SecurityTest::testDecryptHmacFailure, Utility/SecurityTest::testDecryptHmacSaltFailure
// A different key, a changed byte or a different HMAC salt must all be
// refused: this is what makes encrypted cookies tamper-proof.
func TestDecryptFailures(t *testing.T) {
	txt := []byte("The quick brown fox")
	key := []byte("This key is quite long and works well.")
	salt := []byte("this is a delicious salt!")
	result, err := Encrypt(txt, key, salt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Decrypt(result, []byte("Not the same key. This one will fail"), salt); !errors.Is(err, ErrDecrypt) {
		t.Errorf("other key: err = %v", err)
	}
	changed := append([]byte{}, result...)
	changed[10] = 'x'
	if changed[10] == result[10] {
		changed[10] = 'y'
	}
	if _, err := Decrypt(changed, key, salt); !errors.Is(err, ErrDecrypt) {
		t.Errorf("changed HMAC: err = %v", err)
	}
	if _, err := Decrypt(result, key, []byte("humpty dumpty had a great fall.")); !errors.Is(err, ErrDecrypt) {
		t.Errorf("other salt: err = %v", err)
	}
	if _, err := Decrypt(result[:40], key, salt); !errors.Is(err, ErrDecrypt) {
		t.Errorf("truncated: err = %v", err)
	}
}

// Ports: Utility/SecurityTest::testEncryptInvalidKey, Utility/SecurityTest::testDecryptInvalidKey, Utility/SecurityTest::testDecryptInvalidData
// Short keys and empty data are programming errors, reported as such
// rather than as data that does not decrypt.
func TestEncryptInvalidInput(t *testing.T) {
	short := []byte("this is too short")
	if _, err := Encrypt([]byte("The quick brown fox jumped over the lazy dog."), short, []byte("s")); !errors.Is(err, ErrInvalidKey) ||
		err.Error() != "invalid key for Encrypt: key must be at least 256 bits (32 bytes) long" {
		t.Errorf("Encrypt short key: err = %v", err)
	}
	if _, err := Decrypt([]byte("The quick brown fox jumped over the lazy dog."), short, []byte("s")); !errors.Is(err, ErrInvalidKey) ||
		err.Error() != "invalid key for Decrypt: key must be at least 256 bits (32 bytes) long" {
		t.Errorf("Decrypt short key: err = %v", err)
	}
	if _, err := Decrypt(nil, []byte("This is a key that is long enough to be ok."), []byte("s")); !errors.Is(err, ErrEmptyCipher) {
		t.Errorf("Decrypt empty: err = %v", err)
	}
}
