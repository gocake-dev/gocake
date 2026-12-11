package utility

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"fmt"
)

// AES256CBC is the default Engine (CakePHP's Crypto\OpenSsl): AES-256 in
// CBC mode with PKCS#7 padding and a random IV written before the
// ciphertext, so its output is what openssl_encrypt with "aes-256-cbc" and
// OPENSSL_RAW_DATA writes. Like OpenSSL, it pads a key shorter than 32
// bytes with zero bytes and ignores bytes past the 32nd.
//
// CBC alone does not detect tampering: Encrypt and Decrypt add the HMAC.
type AES256CBC struct{}

func aesKey(key []byte) []byte {
	k := make([]byte, 32)
	copy(k, key)
	return k
}

// Encrypt returns a random IV followed by plain encrypted with key.
func (AES256CBC) Encrypt(plain, key []byte) ([]byte, error) {
	block, err := aes.NewCipher(aesKey(key))
	if err != nil {
		return nil, fmt.Errorf("aes-256-cbc: %w", err)
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	out := make([]byte, aes.BlockSize+len(plain)+pad)
	iv := out[:aes.BlockSize]
	_, _ = rand.Read(iv) // crypto/rand.Read never fails; it crashes the program instead
	body := out[aes.BlockSize:]
	copy(body, plain)
	for i := len(plain); i < len(body); i++ {
		body[i] = byte(pad)
	}
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(body, body) //nolint:gosec // iv is filled by crypto/rand.Read above, not a fixed buffer
	return out, nil
}

// Decrypt reverses Encrypt. Data that is not an IV followed by whole
// blocks, or whose padding is wrong (as with a wrong key, usually), gives an
// error wrapping ErrDecrypt.
func (AES256CBC) Decrypt(data, key []byte) ([]byte, error) {
	if len(data) < 2*aes.BlockSize || len(data)%aes.BlockSize != 0 {
		return nil, ErrDecrypt
	}
	block, err := aes.NewCipher(aesKey(key))
	if err != nil {
		return nil, fmt.Errorf("aes-256-cbc: %w", err)
	}
	body := make([]byte, len(data)-aes.BlockSize)
	cipher.NewCBCDecrypter(block, data[:aes.BlockSize]).CryptBlocks(body, data[aes.BlockSize:])
	pad := int(body[len(body)-1])
	if pad == 0 || pad > aes.BlockSize {
		return nil, ErrDecrypt
	}
	for _, b := range body[len(body)-pad:] {
		if int(b) != pad {
			return nil, ErrDecrypt
		}
	}
	return body[:len(body)-pad], nil
}
