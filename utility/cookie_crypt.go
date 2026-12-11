package utility

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// CookiePrefix starts every value EncryptCookie writes: "Cake" in base64
// and a dot, as CookieCryptTrait writes it, so that cookies CakePHP
// encrypted decrypt here and the other way round.
const CookiePrefix = "Q2FrZQ==."

// EncryptCookie encrypts value for a cookie (CookieCryptTrait::_encrypt
// with the "aes" cipher): CookiePrefix followed by the base64 of
// Encrypt(value, key, the application's salt). key must be at least 32
// bytes long, and the salt must be set (SetSalt).
func EncryptCookie(value string, key []byte) (string, error) {
	cipher, err := Encrypt([]byte(value), key, nil)
	if err != nil {
		return "", err
	}
	return CookiePrefix + base64.StdEncoding.EncodeToString(cipher), nil
}

// DecryptCookie reverses EncryptCookie (CookieCryptTrait::_decode without
// its _explode step; see ExplodeCookieValue). A value a client changed or
// made up, one without CookiePrefix, one that is not base64 as PHP's
// strict base64_decode reads it, or one encrypted under another key or
// salt decrypts to "" with no error: a forged cookie is an absent one. The
// error is for what the application got wrong: a key shorter than 32
// bytes, or no salt.
func DecryptCookie(value string, key []byte) (string, error) {
	rest, ok := strings.CutPrefix(value, CookiePrefix)
	if !ok {
		return "", nil
	}
	cipher, ok := Base64Decode(rest)
	if !ok || len(cipher) == 0 {
		return "", nil
	}
	plain, err := Decrypt(cipher, key, nil)
	if errors.Is(err, ErrDecrypt) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// ImplodeCookieValue is CookieCryptTrait::_implode: a string is kept as it
// is, anything else is written as JSON (with "<", ">" and "&" unescaped).
// PHP's json_encode escapes "/" and non-ASCII characters where Go's
// encoding/json does not; both read back the same value.
func ImplodeCookieValue(value any) (string, error) {
	if s, ok := value.(string); ok {
		return s, nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// ExplodeCookieValue is CookieCryptTrait::_explode, which reads what
// ImplodeCookieValue wrote and the "key|value,key|value" format of
// CakePHP 1.x. A value starting with "{" or "[" is decoded as JSON
// (numbers as json.Number) and is kept as the string when it is not valid
// JSON. Otherwise it is split on ",": while every part has a "|", the
// result is a map[string]string of the text before the first "|" to the
// text up to the next one (a later key wins); the first part without a
// "|" is returned on its own, so "a,b" reads as "a", as in CakePHP.
func ExplodeCookieValue(s string) any {
	if strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") {
		dec := json.NewDecoder(strings.NewReader(s))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return s
		}
		if _, err := dec.Token(); !errors.Is(err, io.EOF) {
			return s // data after the JSON value: json_decode fails
		}
		return v
	}
	out := map[string]string{}
	for pair := range strings.SplitSeq(s, ",") {
		parts := strings.SplitN(pair, "|", 3)
		if len(parts) < 2 {
			return parts[0]
		}
		out[parts[0]] = parts[1]
	}
	return out
}
