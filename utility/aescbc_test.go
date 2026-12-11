package utility

import (
	"encoding/hex"
	"errors"
	"testing"
)

// Ports: Utility/Crypto/OpenSslTest::testEncryptDecrypt, Utility/Crypto/OpenSslTest::testDecryptKeyFailure
// The engine round-trips with a fresh IV each time, and a different key
// does not give the text back.
func TestAES256CBC(t *testing.T) {
	var e AES256CBC
	txt := []byte("The quick brown fox")
	key := []byte("This key is enough bytes")
	result, err := e.Encrypt(txt, key)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := e.Encrypt(txt, key)
	if string(result) == string(txt) || string(result) == string(again) {
		t.Errorf("not encrypted with a fresh IV")
	}
	if got, err := e.Decrypt(result, key); err != nil || string(got) != string(txt) {
		t.Errorf("Decrypt = %q, %v", got, err)
	}
	if got, err := e.Decrypt(result, []byte("Not the same key.")); err == nil && string(got) == string(txt) {
		t.Errorf("another key decrypted the text")
	}
}

// The engine must read what openssl_encrypt("aes-256-cbc", OPENSSL_RAW_DATA)
// writes, short key zero-padded, or data encrypted by a CakePHP application
// cannot be read. The vector was made with the openssl command line.
func TestAES256CBCReadsOpenSSL(t *testing.T) {
	data, _ := hex.DecodeString("000102030405060708090a0b0c0d0e0f" +
		"91081655085b7793a4e77ee6b30516519b771cf28f92968265b5cb199d9c2790")
	got, err := AES256CBC{}.Decrypt(data, []byte("This key is enough bytes"))
	if err != nil || string(got) != "The quick brown fox" {
		t.Errorf("Decrypt = %q, %v", got, err)
	}
	for _, bad := range [][]byte{data[:16], data[:40], data[:31]} {
		if _, err := (AES256CBC{}).Decrypt(bad, []byte("k")); !errors.Is(err, ErrDecrypt) {
			t.Errorf("Decrypt(%d bytes): err = %v", len(bad), err)
		}
	}
}
