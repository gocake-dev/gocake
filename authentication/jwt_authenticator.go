package authentication

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
	"github.com/golang-jwt/jwt/v5"
)

// ErrMissingJWTSecret is returned by NewJwtAuthenticator when neither
// SecretKey, JWKS, nor utility.Salt() is configured.
var ErrMissingJWTSecret = errors.New("authentication: you must set SecretKey or JWKS for JWT authentication")

// JwtAuthenticatorConfig configures a JwtAuthenticator.
// The zero value uses Authorization header with "bearer" prefix, "token" query
// param, "HS256" algorithm, "sub" subject key, and returns the decoded payload
// directly (matching CakePHP's returnPayload => true).
type JwtAuthenticatorConfig struct {
	// Header is the HTTP header carrying the JWT; "Authorization" when empty.
	Header string
	// QueryParam is the query parameter carrying the JWT; "token" when empty
	// unless DisableQueryParam is true.
	QueryParam string
	// DisableQueryParam leaves QueryParam empty so query strings are never
	// inspected for JWTs.
	DisableQueryParam bool
	// TokenPrefix is stripped case-insensitively from the token; "bearer" when empty.
	TokenPrefix string
	// RequirePrefix requires Header values (when TokenPrefix is non-empty) to
	// start case-insensitively with TokenPrefix followed by ASCII whitespace
	// (' ' or '\t') and carry a non-empty trimmed token after it.
	RequirePrefix bool
	// Algorithm is the single allowed JWT signing algorithm when not using JWKS;
	// "HS256" when empty.
	Algorithm string
	// UseIdentifier disables CakePHP's returnPayload (returnPayload => false):
	// instead of returning the JWT payload map, Authenticate asks the identifier
	// with {SubjectKey: payload[SubjectKey]}.
	UseIdentifier bool
	// SecretKey is the verification key: string or []byte for HMAC, or a public
	// key (*rsa.PublicKey, *ecdsa.PublicKey, ed25519.PublicKey) or PEM string/bytes
	// for asymmetric algorithms. Falls back to utility.Salt() when nil and JWKS is empty.
	SecretKey any
	// SubjectKey is the claim name holding the subject identifier; "sub" when empty.
	SubjectKey string
	// JWKS is a JSON Web Key Set (raw JSON bytes or decoded map[string]any with a
	// "keys" entry) used to verify tokens by their "kid" header.
	JWKS any
	// TokenVersionClaim is the optional JWT claim name carrying the user's
	// token version (for example "ver"). When UseIdentifier is true and both
	// TokenVersionClaim and TokenVersionField are non-empty, Authenticate
	// rejects any JWT whose claim does not match the loaded user's field.
	TokenVersionClaim string
	// TokenVersionField is the optional user entity/map field name holding the
	// current token version (for example "token_version").
	TokenVersionField string
}

// JwtAuthenticator authenticates requests using JSON Web Tokens (JWT) passed in
// an HTTP header or query parameter, CakePHP's JwtAuthenticator. It remembers
// the decoded payload of the request, so build one per request in a ServiceProvider.
type JwtAuthenticator struct {
	identifier Identifier
	config     JwtAuthenticatorConfig
	jwkKeys    map[string]jwkEntry
	payload    map[string]any
	claimed    atomic.Bool
}

type jwkEntry struct {
	key any
	alg string
}

func (j *JwtAuthenticator) claim() bool {
	return j == nil || j.claimed.CompareAndSwap(false, true)
}

// NewJwtAuthenticator validates config and returns a JwtAuthenticator.
// An identifier is required when UseIdentifier is true (panics if nil).
func NewJwtAuthenticator(identifier Identifier, config JwtAuthenticatorConfig) (*JwtAuthenticator, error) {
	if config.UseIdentifier && identifier == nil {
		panic("authentication: a JwtAuthenticator with UseIdentifier needs an identifier")
	}
	if config.Header == "" {
		config.Header = "Authorization"
	}
	if config.DisableQueryParam {
		config.QueryParam = ""
	} else if config.QueryParam == "" {
		config.QueryParam = "token"
	}
	if config.TokenPrefix == "" {
		config.TokenPrefix = "bearer"
	}
	if config.Algorithm == "" {
		config.Algorithm = "HS256"
	}
	if config.SubjectKey == "" {
		config.SubjectKey = CredentialJWTSubject
	}
	var jwkKeys map[string]jwkEntry
	if config.JWKS != nil {
		parsed, err := parseJWKS(config.JWKS)
		if err != nil {
			return nil, fmt.Errorf("authentication: invalid JWKS: %w", err)
		}
		jwkKeys = parsed
	} else if isEmptyKey(config.SecretKey) {
		salt, err := utility.Salt()
		if err != nil || salt == "" {
			return nil, ErrMissingJWTSecret
		}
		config.SecretKey = salt
	}
	return &JwtAuthenticator{
		identifier: identifier,
		config:     config,
		jwkKeys:    jwkKeys,
	}, nil
}

// Identifier returns the identifier.
func (j *JwtAuthenticator) Identifier() Identifier { return j.identifier }

// SetIdentifier replaces the identifier.
func (j *JwtAuthenticator) SetIdentifier(id Identifier) { j.identifier = id }

// UnauthorizedChallenge is a no-op for JwtAuthenticator, matching CakePHP.
func (j *JwtAuthenticator) UnauthorizedChallenge(_ *cakehttp.ServerRequest) error { return nil }

// Payload returns the last decoded JWT payload when called with no request, or
// extracts and decodes the JWT from req, caching and returning the claims map.
func (j *JwtAuthenticator) Payload(req ...*cakehttp.ServerRequest) (map[string]any, error) {
	if len(req) == 0 || req[0] == nil {
		if j.payload == nil {
			return nil, nil
		}
		return maps.Clone(j.payload), nil
	}
	token, ok := extractToken(req[0], j.config.Header, j.config.QueryParam, j.config.TokenPrefix, j.config.RequirePrefix)
	if !ok {
		j.payload = nil
		return nil, nil
	}
	claims, err := j.decodeToken(token)
	if err != nil {
		j.payload = nil
		return nil, err
	}
	j.payload = claims
	return maps.Clone(claims), nil
}

// Authenticate decodes the request's JWT and returns either the claims payload
// directly (default) or the identity resolved via the identifier when
// UseIdentifier is true.
func (j *JwtAuthenticator) Authenticate(req *cakehttp.ServerRequest) (*Result, error) {
	payload, err := j.Payload(req)
	if err != nil {
		return NewResult(nil, StatusFailureCredentialsInvalid, err.Error()), nil
	}
	if payload == nil {
		return NewResult(nil, StatusFailureCredentialsInvalid), nil
	}
	sub, exists := payload[j.config.SubjectKey]
	if !exists || isEmpty(sub) {
		return NewResult(nil, StatusFailureCredentialsMissing), nil
	}
	if !j.config.UseIdentifier {
		return NewResult(payload, StatusSuccess), nil
	}
	user, err := j.identifier.Identify(req.Context(), map[string]string{
		j.config.SubjectKey: credential(sub),
	})
	if err != nil {
		return nil, err
	}
	if isEmpty(user) {
		return NewResult(nil, StatusFailureIdentityNotFound, j.identifier.Errors()...), nil
	}
	if j.config.TokenVersionClaim != "" && j.config.TokenVersionField != "" {
		claimVer, hasClaim := payload[j.config.TokenVersionClaim]
		userVer, hasField := lookupUserField(user, j.config.TokenVersionField)
		if !hasClaim || !hasField || !tokenVersionsEqual(claimVer, userVer) {
			return NewResult(nil, StatusFailureCredentialsInvalid, "token version mismatch"), nil
		}
	}
	return NewResult(user, StatusSuccess), nil
}

func lookupUserField(user any, field string) (any, bool) {
	if user == nil || field == "" {
		return nil, false
	}
	switch u := user.(type) {
	case map[string]any:
		v, ok := u[field]
		return v, ok
	case map[string]string:
		v, ok := u[field]
		return v, ok
	case interface{ Get(string) any }:
		v := u.Get(field)
		return v, v != nil
	}
	rv := reflect.ValueOf(user)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, false
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return nil, false
	}
	rt := rv.Type()
	camel := utility.Camelize(field, "_")
	for i := range rt.NumField() {
		f := rt.Field(i)
		if !f.IsExported() {
			continue
		}
		if tag := f.Tag.Get("orm"); tag != "" {
			name, _, _ := strings.Cut(tag, ",")
			if name == field {
				return rv.Field(i).Interface(), true
			}
		}
		if tag := f.Tag.Get("json"); tag != "" {
			name, _, _ := strings.Cut(tag, ",")
			if name == field {
				return rv.Field(i).Interface(), true
			}
		}
		if strings.EqualFold(f.Name, field) || strings.EqualFold(f.Name, camel) {
			return rv.Field(i).Interface(), true
		}
	}
	return nil, false
}

func tokenVersionsEqual(a, b any) bool {
	na, oka := normalizeTokenVersion(a)
	nb, okb := normalizeTokenVersion(b)
	return oka && okb && na == nb
}

func normalizeTokenVersion(v any) (string, bool) {
	if v == nil {
		return "", false
	}
	switch x := v.(type) {
	case int:
		return strconv.Itoa(x), true
	case int8:
		return strconv.FormatInt(int64(x), 10), true
	case int16:
		return strconv.FormatInt(int64(x), 10), true
	case int32:
		return strconv.FormatInt(int64(x), 10), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case uint:
		return strconv.FormatUint(uint64(x), 10), true
	case uint8:
		return strconv.FormatUint(uint64(x), 10), true
	case uint16:
		return strconv.FormatUint(uint64(x), 10), true
	case uint32:
		return strconv.FormatUint(uint64(x), 10), true
	case uint64:
		return strconv.FormatUint(x, 10), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x {
			return "", false
		}
		return strconv.FormatInt(int64(x), 10), true
	case json.Number:
		s := strings.TrimSpace(x.String())
		return s, s != ""
	case string:
		s := strings.TrimSpace(x)
		return s, s != ""
	default:
		return "", false
	}
}

func (j *JwtAuthenticator) decodeToken(tokenStr string) (map[string]any, error) {
	claims := jwt.MapClaims{}
	var opts []jwt.ParserOption
	var keyFunc jwt.Keyfunc

	if len(j.jwkKeys) > 0 {
		keyFunc = func(tok *jwt.Token) (any, error) {
			kid, _ := tok.Header["kid"].(string)
			entry, ok := j.jwkKeys[kid]
			if !ok {
				return nil, fmt.Errorf("unknown JWK kid %q", kid)
			}
			alg := entry.alg
			if alg == "" {
				alg = j.config.Algorithm
			}
			if tok.Method.Alg() != alg {
				return nil, fmt.Errorf("unexpected signing method %q, expected %q", tok.Method.Alg(), alg)
			}
			return entry.key, nil
		}
	} else {
		opts = append(opts, jwt.WithValidMethods([]string{j.config.Algorithm}))
		key, err := resolveVerifyKey(j.config.SecretKey, j.config.Algorithm)
		if err != nil {
			return nil, err
		}
		keyFunc = func(_ *jwt.Token) (any, error) {
			return key, nil
		}
	}

	parsed, err := jwt.ParseWithClaims(tokenStr, claims, keyFunc, opts...)
	if err != nil {
		return nil, err
	}
	if !parsed.Valid {
		return nil, errors.New("token is not valid")
	}
	out := make(map[string]any, len(claims))
	for k, v := range claims {
		out[k] = v
	}
	return out, nil
}

func isEmptyKey(k any) bool {
	if k == nil {
		return true
	}
	switch v := k.(type) {
	case string:
		return v == ""
	case []byte:
		return len(v) == 0
	}
	return false
}

func resolveVerifyKey(key any, alg string) (any, error) {
	switch k := key.(type) {
	case string:
		if strings.HasPrefix(alg, "HS") {
			return []byte(k), nil
		}
		return parsePEMPublicKey([]byte(k), alg)
	case []byte:
		if strings.HasPrefix(alg, "HS") {
			return k, nil
		}
		return parsePEMPublicKey(k, alg)
	default:
		return key, nil
	}
}

func parsePEMPublicKey(pemBytes []byte, alg string) (any, error) {
	switch {
	case strings.HasPrefix(alg, "RS"), strings.HasPrefix(alg, "PS"):
		return jwt.ParseRSAPublicKeyFromPEM(pemBytes)
	case strings.HasPrefix(alg, "ES"):
		return jwt.ParseECPublicKeyFromPEM(pemBytes)
	case alg == "EdDSA":
		return jwt.ParseEdPublicKeyFromPEM(pemBytes)
	default:
		return pemBytes, nil
	}
}

type jwkSet struct {
	Keys []jwkRaw `json:"keys"`
}

type jwkRaw struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func parseJWKS(raw any) (map[string]jwkEntry, error) {
	var data []byte
	switch v := raw.(type) {
	case []byte:
		data = v
	case string:
		data = []byte(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		data = b
	}
	var set jwkSet
	if err := json.Unmarshal(data, &set); err != nil {
		return nil, err
	}
	if len(set.Keys) == 0 {
		return nil, errors.New("JWKS contains no keys")
	}
	out := make(map[string]jwkEntry, len(set.Keys))
	for _, k := range set.Keys {
		pub, err := k.publicKey()
		if err != nil {
			return nil, err
		}
		out[k.Kid] = jwkEntry{key: pub, alg: k.Alg}
	}
	return out, nil
}

func (k jwkRaw) publicKey() (any, error) {
	switch k.Kty {
	case "RSA":
		nb, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			return nil, err
		}
		eb, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil {
			return nil, err
		}
		n := new(big.Int).SetBytes(nb)
		e := int(new(big.Int).SetBytes(eb).Int64())
		if e <= 0 {
			return nil, errors.New("invalid RSA exponent in JWK")
		}
		return &rsa.PublicKey{N: n, E: e}, nil
	case "EC":
		var curve elliptic.Curve
		switch k.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve = elliptic.P384()
		case "P-521":
			curve = elliptic.P521()
		default:
			return nil, fmt.Errorf("unsupported EC curve %q", k.Crv)
		}
		xb, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil {
			return nil, err
		}
		yb, err := base64.RawURLEncoding.DecodeString(k.Y)
		if err != nil {
			return nil, err
		}
		byteLen := (curve.Params().BitSize + 7) / 8
		if len(xb) > byteLen || len(yb) > byteLen {
			return nil, errors.New("invalid EC JWK coordinate length")
		}
		uncompressed := make([]byte, 1+2*byteLen)
		uncompressed[0] = 0x04
		copy(uncompressed[1+byteLen-len(xb):1+byteLen], xb)
		copy(uncompressed[1+2*byteLen-len(yb):], yb)
		return ecdsa.ParseUncompressedPublicKey(curve, uncompressed)
	default:
		return nil, fmt.Errorf("unsupported JWK key type %q", k.Kty)
	}
}
