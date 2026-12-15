package utility

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

const (
	secretBoxVersion    = "v1"
	secretBoxMinKeySize = 32 // 256 bits
	secretBoxNonceSize  = 12 // AES-GCM standard nonce size
)

// Sentinel errors returned by SecretBox operations.
var (
	// ErrWeakSecretKey is returned when a master key is empty, shorter than 32
	// bytes, or all zero bytes.
	ErrWeakSecretKey = errors.New("utility: secret box key must be at least 32 non-zero bytes")
	// ErrInvalidKeyID is returned when a key ID is empty or contains invalid
	// characters (such as ':' or whitespace).
	ErrInvalidKeyID = errors.New("utility: secret box key ID must be non-empty and contain no ':' or whitespace")
	// ErrInvalidPurpose is returned when the HKDF domain-separation purpose
	// string is empty.
	ErrInvalidPurpose = errors.New("utility: secret box purpose must not be empty")
	// ErrInvalidCiphertext is returned when a ciphertext envelope is malformed,
	// has an unsupported version, or fails AES-GCM authentication.
	ErrInvalidCiphertext = errors.New("utility: invalid or corrupted secret box ciphertext")
	// ErrUnknownKeyID is returned (wrapped with ErrInvalidCiphertext) when the
	// ciphertext references a key ID not configured on the SecretBox.
	ErrUnknownKeyID = errors.New("utility: unknown secret box key ID")
)

// SecretBoxOption configures NewSecretBox.
type SecretBoxOption func(*secretBoxOptions)

type secretBoxOptions struct {
	fallbackKeys map[string][]byte
}

// WithFallbackKeys configures older rotation keys that SecretBox can still
// decrypt (while always encrypting new ciphertexts with the primary key).
func WithFallbackKeys(keys map[string][]byte) SecretBoxOption {
	return func(o *secretBoxOptions) {
		if len(keys) == 0 {
			return
		}
		if o.fallbackKeys == nil {
			o.fallbackKeys = make(map[string][]byte, len(keys))
		}
		for id, k := range keys {
			o.fallbackKeys[id] = k
		}
	}
}

// SecretBox provides domain-separated AES-256-GCM authenticated encryption for
// database-stored secrets (webhook signing secrets, SMTP/API keys, OIDC client
// secrets). Keys are derived via HKDF-SHA256 from (masterKey, purpose) and
// ciphertexts are encoded as versioned envelopes: "v1:<keyID>:<base64>".
//
// SecretBox is immutable after construction and safe for concurrent use.
type SecretBox struct {
	primaryID string
	purpose   string
	aeads     map[string]cipher.AEAD
}

// NewSecretBox constructs a SecretBox using primaryKeyID and primaryKey with
// HKDF-SHA256 domain separation for purpose (for example "webhook-secret" or
// "config-secret"). Pass WithFallbackKeys(oldKeys) to support seamless key
// rotation.
func NewSecretBox(primaryKeyID string, primaryKey []byte, purpose string, opts ...SecretBoxOption) (*SecretBox, error) {
	if err := validateKeyID(primaryKeyID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(purpose) == "" {
		return nil, ErrInvalidPurpose
	}
	if err := validateMasterKey(primaryKey); err != nil {
		return nil, err
	}

	var cfg secretBoxOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	aeads := make(map[string]cipher.AEAD, 1+len(cfg.fallbackKeys))
	primaryAEAD, err := derivePurposeAEAD(primaryKey, purpose)
	if err != nil {
		return nil, err
	}
	aeads[primaryKeyID] = primaryAEAD

	for id, rawKey := range cfg.fallbackKeys {
		if err := validateKeyID(id); err != nil {
			return nil, fmt.Errorf("fallback key %q: %w", id, err)
		}
		if err := validateMasterKey(rawKey); err != nil {
			return nil, fmt.Errorf("fallback key %q: %w", id, err)
		}
		if id == primaryKeyID {
			continue
		}
		a, err := derivePurposeAEAD(rawKey, purpose)
		if err != nil {
			return nil, err
		}
		aeads[id] = a
	}

	return &SecretBox{
		primaryID: primaryKeyID,
		purpose:   purpose,
		aeads:     aeads,
	}, nil
}

// Encrypt encrypts plaintext using the primary key and a fresh 12-byte CSPRNG
// nonce, returning a versioned envelope "v1:<keyID>:<base64>".
func (b *SecretBox) Encrypt(plaintext []byte) (string, error) {
	if b == nil {
		return "", ErrInvalidCiphertext
	}
	aead, ok := b.aeads[b.primaryID]
	if !ok {
		return "", ErrUnknownKeyID
	}
	nonce := make([]byte, secretBoxNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("utility: secret box nonce: %w", err)
	}
	aad := secretBoxAAD(secretBoxVersion, b.primaryID, b.purpose)
	sealed := aead.Seal(nonce, nonce, plaintext, aad)
	return secretBoxVersion + ":" + b.primaryID + ":" + base64.StdEncoding.EncodeToString(sealed), nil
}

// EncryptString encrypts a UTF-8 string secret into a versioned envelope.
func (b *SecretBox) EncryptString(plaintext string) (string, error) {
	return b.Encrypt([]byte(plaintext))
}

// Decrypt authenticates and decrypts a versioned envelope produced by Encrypt
// using the primary key or any configured fallback key.
func (b *SecretBox) Decrypt(ciphertext string) ([]byte, error) {
	if b == nil {
		return nil, ErrInvalidCiphertext
	}
	ver, keyID, payload, ok := parseSecretBoxEnvelope(ciphertext)
	if !ok || ver != secretBoxVersion {
		return nil, ErrInvalidCiphertext
	}
	aead, ok := b.aeads[keyID]
	if !ok {
		return nil, fmt.Errorf("%w: %w: %q", ErrInvalidCiphertext, ErrUnknownKeyID, keyID)
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(raw) < secretBoxNonceSize+aead.Overhead() {
		return nil, ErrInvalidCiphertext
	}
	nonce := raw[:secretBoxNonceSize]
	sealed := raw[secretBoxNonceSize:]
	aad := secretBoxAAD(ver, keyID, b.purpose)
	plain, err := aead.Open(nil, nonce, sealed, aad)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidCiphertext, ErrDecrypt)
	}
	return plain, nil
}

// DecryptString decrypts a versioned envelope and returns the plaintext as a string.
func (b *SecretBox) DecryptString(ciphertext string) (string, error) {
	plain, err := b.Decrypt(ciphertext)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// NeedsReencrypt reports whether ciphertext was encrypted with a non-primary
// key or an older envelope version and should be re-encrypted with the primary
// key during rotation.
func (b *SecretBox) NeedsReencrypt(ciphertext string) bool {
	if b == nil {
		return true
	}
	ver, keyID, _, ok := parseSecretBoxEnvelope(ciphertext)
	if !ok {
		return true
	}
	return ver != secretBoxVersion || keyID != b.primaryID
}

func validateKeyID(id string) error {
	if id == "" || strings.ContainsAny(id, ": \t\r\n") {
		return ErrInvalidKeyID
	}
	return nil
}

func validateMasterKey(key []byte) error {
	if len(key) < secretBoxMinKeySize {
		return fmt.Errorf("%w: %w", ErrWeakSecretKey, ErrInvalidKey)
	}
	var nonZero byte
	for _, b := range key {
		nonZero |= b
	}
	if nonZero == 0 {
		return ErrWeakSecretKey
	}
	return nil
}

func derivePurposeAEAD(masterKey []byte, purpose string) (cipher.AEAD, error) {
	derived, err := hkdf.Key(sha256.New, masterKey, nil, "gocake:secretbox:v1:"+purpose, 32)
	if err != nil {
		return nil, fmt.Errorf("utility: derive secret box key: %w", err)
	}
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, fmt.Errorf("utility: create AES cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("utility: create AES-GCM: %w", err)
	}
	return aead, nil
}

func secretBoxAAD(version, keyID, purpose string) []byte {
	return []byte(version + ":" + keyID + ":" + purpose)
}

func parseSecretBoxEnvelope(envelope string) (version, keyID, payload string, ok bool) {
	ver, rest, found := strings.Cut(envelope, ":")
	if !found || ver == "" {
		return "", "", "", false
	}
	kid, data, found := strings.Cut(rest, ":")
	if !found || kid == "" || data == "" || strings.Contains(data, ":") {
		return "", "", "", false
	}
	return ver, kid, data, true
}
