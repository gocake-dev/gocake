package utility

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // md5 is one of the algorithms Hash offers by name, as CakePHP's Security::hash does; not used for secrets here
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // sha1 is CakePHP's default hash type for Security::hash; not used for secrets here
	"crypto/sha256"
	"crypto/sha3"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"hash/adler32"
	"hash/crc32"
	"hash/fnv"
	mathrand "math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// ErrSaltNotSet is returned by Salt before SetSalt was called.
var ErrSaltNotSet = errors.New("salt not set: use utility.SetSalt to set one, ideally at bootstrap")

// ErrInvalidLength is returned for a length below 1.
var ErrInvalidLength = errors.New("length must be at least 1")

// ErrUnknownHash is returned by Hash for an algorithm it does not offer.
var ErrUnknownHash = errors.New("hash type not found")

// ErrInvalidKey is returned by Encrypt and Decrypt for a key shorter than
// 32 bytes.
var ErrInvalidKey = errors.New("key must be at least 256 bits (32 bytes) long")

// ErrEmptyCipher is returned by Decrypt for empty data.
var ErrEmptyCipher = errors.New("the data to decrypt cannot be empty")

// ErrDecrypt is returned by Decrypt when the data cannot be decrypted: its
// HMAC does not match (it was changed, or the key or HMAC salt differs) or
// the engine rejects it. CakePHP's Security::decrypt returns null then.
var ErrDecrypt = errors.New("the data could not be decrypted")

var security struct {
	mu         sync.RWMutex
	salt       string
	set        bool
	hashType   string
	engine     Engine
	rawKeyMode bool
}

func init() {
	security.hashType = "sha1"
	security.engine = AES256CBC{}
}

// SetSalt sets the application's secret salt (Security::setSalt), which
// CSRF tokens, signed cookies and encryption keys derive from. Set it once
// at start-up, from SECURITY_SALT.
func SetSalt(salt string) {
	security.mu.Lock()
	defer security.mu.Unlock()
	security.salt = salt
	security.set = true
}

// Salt returns the salt set with SetSalt (Security::getSalt), or
// ErrSaltNotSet.
func Salt() (string, error) {
	security.mu.RLock()
	defer security.mu.RUnlock()
	if !security.set {
		return "", ErrSaltNotSet
	}
	return security.salt, nil
}

// LoadOrCreateDevSalt returns SECURITY_SALT from the environment when set;
// otherwise it reads a persisted development salt from path, creating and
// writing a random 32-byte hex salt (mode 0600) when the file does not
// exist. This keeps CSRF tokens and signed cookies valid across local dev
// restarts without hardcoding secrets in source control.
func LoadOrCreateDevSalt(path string) (string, error) {
	if env := strings.TrimSpace(os.Getenv("SECURITY_SALT")); env != "" {
		return env, nil
	}
	if path == "" {
		return "", fmt.Errorf("utility: dev salt path must not be empty")
	}
	if data, err := os.ReadFile(path); err == nil {
		if s := strings.TrimSpace(string(data)); s != "" {
			return s, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return "", err
	}
	b, err := RandomBytes(32)
	if err != nil {
		return "", err
	}
	salt := hex.EncodeToString(b)
	if err := os.WriteFile(path, []byte(salt+"\n"), 0o600); err != nil {
		return "", err
	}
	return salt, nil
}

// RandomBytes returns length cryptographically secure random bytes
// (Security::randomBytes).
func RandomBytes(length int) ([]byte, error) {
	if length < 1 {
		return nil, ErrInvalidLength
	}
	b := make([]byte, length)
	_, _ = rand.Read(b) // crypto/rand.Read never fails; it crashes the program instead
	return b, nil
}

// RandomString returns a random string of length lower-case hexadecimal
// characters (Security::randomString); CakePHP's default length is 64.
func RandomString(length int) (string, error) {
	b, err := RandomBytes((length + 1) / 2)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b)[:length], nil
}

// InsecureRandomBytes returns length pseudo-random bytes that are fast to
// make and not fit for secrets (Security::insecureRandomBytes). A length
// below 1 gives no bytes.
func InsecureRandomBytes(length int) []byte {
	if length < 1 {
		return []byte{}
	}
	b := make([]byte, length)
	for i := range b {
		b[i] = byte(mathrand.Uint32()) //nolint:gosec // insecure by contract: the function exists for non-secret randomness
	}
	return b
}

// hashAlgorithms are the algorithms Hash offers, named as PHP's hash_algos()
// names them, in that order. Each gives the digest PHP's hash() gives for
// the same name.
var hashAlgorithms = []struct {
	name string
	new  func() hash.Hash
}{
	{"md5", md5.New},
	{"sha1", sha1.New},
	{"sha224", sha256.New224},
	{"sha256", sha256.New},
	{"sha384", sha512.New384},
	{"sha512/224", sha512.New512_224},
	{"sha512/256", sha512.New512_256},
	{"sha512", sha512.New},
	{"sha3-224", func() hash.Hash { return sha3.New224() }},
	{"sha3-256", func() hash.Hash { return sha3.New256() }},
	{"sha3-384", func() hash.Hash { return sha3.New384() }},
	{"sha3-512", func() hash.Hash { return sha3.New512() }},
	{"adler32", func() hash.Hash { return adler32.New() }},
	{"crc32b", func() hash.Hash { return crc32.NewIEEE() }},
	{"fnv132", func() hash.Hash { return fnv.New32() }},
	{"fnv1a32", func() hash.Hash { return fnv.New32a() }},
	{"fnv164", func() hash.Hash { return fnv.New64() }},
	{"fnv1a64", func() hash.Hash { return fnv.New64a() }},
}

// HashAlgorithms returns the names Hash accepts, in PHP's hash_algos()
// order.
func HashAlgorithms() []string {
	names := make([]string, len(hashAlgorithms))
	for i, a := range hashAlgorithms {
		names[i] = a.name
	}
	return names
}

// SetHashType sets the algorithm Hash uses when it is given none
// (Security::setHash); the default is "sha1".
func SetHashType(algorithm string) {
	security.mu.Lock()
	defer security.mu.Unlock()
	security.hashType = algorithm
}

// HashType returns the algorithm Hash uses when it is given none.
func HashType() string {
	security.mu.RLock()
	defer security.mu.RUnlock()
	return security.hashType
}

// Hash returns the lower-case hexadecimal digest of salt followed by data
// (Security::hash). An empty algorithm means HashType(); names are matched
// case-insensitively against HashAlgorithms(), and any other gives an error
// wrapping ErrUnknownHash. An empty salt means none; HashWithAppSalt uses
// the application's salt.
//
// Hash is not a password hash: use golang.org/x/crypto/bcrypt or argon2 for
// passwords, as the authentication package does.
func Hash(data, algorithm, salt string) (string, error) {
	if algorithm == "" {
		algorithm = HashType()
	}
	algorithm = strings.ToLower(algorithm)
	for _, a := range hashAlgorithms {
		if a.name == algorithm {
			h := a.new()
			_, _ = h.Write([]byte(salt + data)) // hash.Hash.Write never returns an error
			return hex.EncodeToString(h.Sum(nil)), nil
		}
	}
	return "", fmt.Errorf("%w: the hash type `%s` was not found. Available algorithms are: `%s`",
		ErrUnknownHash, algorithm, strings.Join(HashAlgorithms(), ", "))
}

// HashWithAppSalt is Hash salted with the salt set by SetSalt
// (Security::hash with $salt = true); it fails with ErrSaltNotSet before
// one is set.
func HashWithAppSalt(data, algorithm string) (string, error) {
	salt, err := Salt()
	if err != nil {
		return "", err
	}
	return Hash(data, algorithm, salt)
}

// ConstantEquals reports whether two strings are equal, in a time that
// depends on their lengths only (Security::constantEquals). Use it to
// compare a secret, such as a token or an HMAC, with what a client sent.
func ConstantEquals(original, compare string) bool {
	return subtle.ConstantTimeCompare([]byte(original), []byte(compare)) == 1
}

// Engine is the symmetric cipher Encrypt and Decrypt use (CakePHP's crypto
// engine). Decrypt returns an error wrapping ErrDecrypt for data it cannot
// decrypt.
type Engine interface {
	Encrypt(plain, key []byte) ([]byte, error)
	Decrypt(cipher, key []byte) ([]byte, error)
}

// SetEngine replaces the engine Encrypt and Decrypt use
// (Security::engine($instance)). The default is AES256CBC.
func SetEngine(e Engine) {
	security.mu.Lock()
	defer security.mu.Unlock()
	security.engine = e
}

// CurrentEngine returns the engine Encrypt and Decrypt use
// (Security::engine()).
func CurrentEngine() Engine {
	security.mu.RLock()
	defer security.mu.RUnlock()
	return security.engine
}

// SetEncryptWithRawKey chooses how Encrypt and Decrypt derive their keys
// (CakePHP's Security.encryptWithRawKey setting). Off, the default, both the
// encryption and the HMAC key are the first 32 hexadecimal characters of
// SHA-256(key + HMAC salt), which reads what CakePHP wrote. On, they are two
// distinct HKDF-SHA256 keys with the HMAC salt as HKDF salt, which is
// stronger; data encrypted in one mode does not decrypt in the other.
func SetEncryptWithRawKey(on bool) {
	security.mu.Lock()
	defer security.mu.Unlock()
	security.rawKeyMode = on
}

// Encrypt encrypts plain with key and authenticates the result with an
// HMAC-SHA256 (Security::encrypt). The result is the HMAC in hexadecimal
// (64 bytes) followed by what the engine wrote; it is binary. key must be
// at least 32 bytes long. A nil hmacSalt means the application's salt (see
// SetSalt); an empty one is used as given.
func Encrypt(plain, key, hmacSalt []byte) ([]byte, error) {
	if len(key) < 32 {
		return nil, fmt.Errorf("invalid key for Encrypt: %w", ErrInvalidKey)
	}
	encKey, hmacKey, err := encryptionKeys(key, hmacSalt)
	if err != nil {
		return nil, err
	}
	ciphertext, err := CurrentEngine().Encrypt(plain, encKey)
	if err != nil {
		return nil, err
	}
	return append(hmacHex(ciphertext, hmacKey), ciphertext...), nil
}

// Decrypt reverses Encrypt (Security::decrypt) with the same key and HMAC
// salt. Data whose HMAC does not match, because it was changed or the key
// or salt differ, gives an error wrapping ErrDecrypt.
func Decrypt(cipher, key, hmacSalt []byte) ([]byte, error) {
	if len(key) < 32 {
		return nil, fmt.Errorf("invalid key for Decrypt: %w", ErrInvalidKey)
	}
	if len(cipher) == 0 {
		return nil, ErrEmptyCipher
	}
	encKey, hmacKey, err := encryptionKeys(key, hmacSalt)
	if err != nil {
		return nil, err
	}
	const macSize = 64
	mac, body := cipher, []byte(nil)
	if len(cipher) > macSize {
		mac, body = cipher[:macSize], cipher[macSize:]
	}
	if !hmac.Equal(mac, hmacHex(body, hmacKey)) {
		return nil, ErrDecrypt
	}
	return CurrentEngine().Decrypt(body, encKey)
}

func hmacHex(data, key []byte) []byte {
	m := hmac.New(sha256.New, key)
	_, _ = m.Write(data) // hash.Hash.Write never returns an error
	sum := m.Sum(nil)
	out := make([]byte, hex.EncodedLen(len(sum)))
	hex.Encode(out, sum)
	return out
}

// encryptionKeys derives the encryption and HMAC keys
// (Security::makeEncryptionKeys).
func encryptionKeys(key, hmacSalt []byte) (encKey, hmacKey []byte, err error) {
	if hmacSalt == nil {
		salt, err := Salt()
		if err != nil {
			return nil, nil, err
		}
		hmacSalt = []byte(salt)
	}
	security.mu.RLock()
	raw := security.rawKeyMode
	security.mu.RUnlock()
	if raw {
		if encKey, err = hkdf.Key(sha256.New, key, hmacSalt, "encryption", 32); err != nil {
			return nil, nil, err
		}
		if hmacKey, err = hkdf.Key(sha256.New, key, hmacSalt, "authentication", 32); err != nil {
			return nil, nil, err
		}
		return encKey, hmacKey, nil
	}
	sum := sha256.Sum256(append(append([]byte{}, key...), hmacSalt...))
	hashKey := []byte(hex.EncodeToString(sum[:])[:32])
	return hashKey, hashKey, nil
}
