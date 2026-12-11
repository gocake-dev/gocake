// Package secrets is the sample of the documentation's utility page: a
// value kept encrypted with utility.Encrypt, cookies kept encrypted by
// middleware, CSRF protection, and a token compared in constant time.
package secrets

import (
	"encoding/base64"
	"errors"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
)

// Seal encrypts a value for storage outside the application, such as a
// cookie or a column, as base64 text. The key must be at least 32 bytes;
// the HMAC salt is the application's (nil means utility.Salt).
func Seal(value string, key []byte) (string, error) {
	sealed, err := utility.Encrypt([]byte(value), key, nil)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Open reverses Seal. A value that was changed, or sealed with another key
// or salt, gives ok == false; other errors are the application's.
func Open(sealed string, key []byte) (value string, ok bool, err error) {
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil || len(raw) == 0 {
		return "", false, nil
	}
	plain, err := utility.Decrypt(raw, key, nil)
	if errors.Is(err, utility.ErrDecrypt) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(plain), true, nil
}

// EncryptedCookies keeps the "remember" and "cart" cookies encrypted: the
// application sets and reads them in clear text, while the browser holds
// only what it can neither read nor change. Each value is bound to its
// cookie's name, so a cart copied into "remember" reads as "". Add it to
// the middleware queue before anything that reads those cookies.
func EncryptedCookies(key []byte) (*cakehttp.EncryptedCookieMiddleware, error) {
	return cakehttp.NewEncryptedCookieMiddleware([]string{"remember", "cart"}, key, cakehttp.WithBindNames())
}

// CsrfProtection checks the CSRF token of every request that changes
// something. With HostPrefix the token cookie is __Host-csrfToken, which
// browsers accept only from this host over HTTPS, so a subdomain or a
// plain-HTTP response cannot plant a token the attacker knows.
func CsrfProtection() *cakehttp.CsrfProtectionMiddleware {
	return cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{HTTPOnly: true, HostPrefix: true})
}

// TokenMatches compares the token a client sent with the one expected, in
// a time that does not tell an attacker how many leading bytes were right.
func TokenMatches(sent, expected string) bool {
	return utility.ConstantEquals(sent, expected)
}
