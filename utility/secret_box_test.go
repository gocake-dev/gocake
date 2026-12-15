package utility_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/utility"
)

func TestSecretBoxEncryptDecryptDomainSeparationAndRotation(t *testing.T) {
	key1 := bytes.Repeat([]byte{0x11}, 32)
	key2 := bytes.Repeat([]byte{0x22}, 32)

	// 1. Rejects empty/weak/all-zero keys, invalid key IDs, and empty purpose.
	if _, err := utility.NewSecretBox("k1", nil, "webhook-secret"); !errors.Is(err, utility.ErrWeakSecretKey) {
		t.Fatalf("nil key err = %v, want ErrWeakSecretKey", err)
	}
	if _, err := utility.NewSecretBox("k1", []byte("too-short"), "webhook-secret"); !errors.Is(err, utility.ErrWeakSecretKey) {
		t.Fatalf("short key err = %v, want ErrWeakSecretKey", err)
	}
	if _, err := utility.NewSecretBox("k1", make([]byte, 32), "webhook-secret"); !errors.Is(err, utility.ErrWeakSecretKey) {
		t.Fatalf("zero key err = %v, want ErrWeakSecretKey", err)
	}
	if _, err := utility.NewSecretBox("bad:id", key1, "webhook-secret"); !errors.Is(err, utility.ErrInvalidKeyID) {
		t.Fatalf("bad key ID err = %v, want ErrInvalidKeyID", err)
	}
	if _, err := utility.NewSecretBox("k1", key1, ""); !errors.Is(err, utility.ErrInvalidPurpose) {
		t.Fatalf("empty purpose err = %v, want ErrInvalidPurpose", err)
	}

	// 2. Round-trip with versioned envelope and random nonces.
	webhookBox, err := utility.NewSecretBox("k1", key1, "webhook-secret")
	if err != nil {
		t.Fatal(err)
	}
	ct1, err := webhookBox.EncryptString("whsec_super_secret")
	if err != nil {
		t.Fatal(err)
	}
	ct2, err := webhookBox.EncryptString("whsec_super_secret")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ct1, "v1:k1:") {
		t.Fatalf("envelope = %q, want prefix v1:k1:", ct1)
	}
	if ct1 == ct2 {
		t.Fatal("expected random nonces to produce distinct ciphertexts")
	}
	if webhookBox.NeedsReencrypt(ct1) {
		t.Fatal("primary-key ciphertext should not need re-encryption")
	}
	got, err := webhookBox.DecryptString(ct1)
	if err != nil || got != "whsec_super_secret" {
		t.Fatalf("DecryptString = %q, %v", got, err)
	}

	// 3. Domain separation: same master key with different purpose cannot decrypt.
	smtpBox, err := utility.NewSecretBox("k1", key1, "smtp-secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := smtpBox.DecryptString(ct1); !errors.Is(err, utility.ErrInvalidCiphertext) {
		t.Fatalf("cross-purpose decrypt err = %v, want ErrInvalidCiphertext", err)
	}

	// 4. Key rotation: k2 primary with k1 fallback decrypts old ciphertext and flags NeedsReencrypt.
	rotatedBox, err := utility.NewSecretBox("k2", key2, "webhook-secret", utility.WithFallbackKeys(map[string][]byte{
		"k1": key1,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !rotatedBox.NeedsReencrypt(ct1) {
		t.Fatal("old key ciphertext should need re-encryption after rotation")
	}
	gotOld, err := rotatedBox.DecryptString(ct1)
	if err != nil || gotOld != "whsec_super_secret" {
		t.Fatalf("rotated DecryptString(old) = %q, %v", gotOld, err)
	}
	ctNew, err := rotatedBox.EncryptString(gotOld)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ctNew, "v1:k2:") || rotatedBox.NeedsReencrypt(ctNew) {
		t.Fatalf("re-encrypted ciphertext = %q, NeedsReencrypt=%v", ctNew, rotatedBox.NeedsReencrypt(ctNew))
	}

	// 5. Tampering with key ID or ciphertext fails authentication.
	tamperedKeyID := strings.Replace(ct1, "v1:k1:", "v1:k2:", 1)
	if _, err := rotatedBox.DecryptString(tamperedKeyID); !errors.Is(err, utility.ErrInvalidCiphertext) {
		t.Fatalf("tampered key ID err = %v, want ErrInvalidCiphertext", err)
	}
	unknownKeyID := strings.Replace(ct1, "v1:k1:", "v1:k99:", 1)
	if _, err := rotatedBox.DecryptString(unknownKeyID); !errors.Is(err, utility.ErrUnknownKeyID) {
		t.Fatalf("unknown key ID err = %v, want ErrUnknownKeyID", err)
	}
}
