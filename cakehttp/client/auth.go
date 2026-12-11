package client

import (
	"bufio"
	"context"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/des" //nolint:gosec // RFC 1423 legacy encrypted PEM support for DES-EDE3-CBC private keys
	"crypto/hmac"
	"crypto/md5" //nolint:gosec // RFC 2617/7616 Digest MD5 and OpenSSL EVP_BytesToKey
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // RFC 5849 OAuth 1.0a HMAC-SHA1 and RSA-SHA1
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"hash"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
)

// AuthStrategy applies authentication headers to a Request.
type AuthStrategy interface {
	Authentication(ctx context.Context, req *Request, credentials map[string]any) (*Request, error)
}

// ProxyAuthStrategy applies Proxy-Authorization headers to a Request.
type ProxyAuthStrategy interface {
	ProxyAuthentication(ctx context.Context, req *Request, credentials map[string]any) (*Request, error)
}

// BasicAuth implements HTTP Basic authentication and proxy authentication,
// porting Cake\Http\Client\Auth\Basic.
type BasicAuth struct{}

// Authentication adds an Authorization header when username and password are present.
func (b *BasicAuth) Authentication(_ context.Context, req *Request, credentials map[string]any) (*Request, error) {
	user, okUser := credString(credentials, "username")
	pass, okPass := credString(credentials, "password")
	if !okUser || !okPass {
		return req, nil
	}
	return req.WithHeader("Authorization", basicHeader(user, pass)), nil
}

// ProxyAuthentication adds a Proxy-Authorization header when username and password are present.
func (b *BasicAuth) ProxyAuthentication(_ context.Context, req *Request, credentials map[string]any) (*Request, error) {
	user, okUser := credString(credentials, "username")
	pass, okPass := credString(credentials, "password")
	if !okUser || !okPass {
		return req, nil
	}
	return req.WithHeader("Proxy-Authorization", basicHeader(user, pass)), nil
}

func basicHeader(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

// Digest authentication constants matching Cake\Http\Client\Auth\Digest.
const (
	AlgoMD5           = "MD5"
	AlgoSHA256        = "SHA-256"
	AlgoSHA512256     = "SHA-512-256"
	AlgoMD5Sess       = "MD5-sess"
	AlgoSHA256Sess    = "SHA-256-sess"
	AlgoSHA512256Sess = "SHA-512-256-sess"

	QOPAuth    = "auth"
	QOPAuthInt = "auth-int"
)

var digestAlgoOrder = []string{
	AlgoMD5,
	AlgoSHA256,
	AlgoSHA512256,
	AlgoMD5Sess,
	AlgoSHA256Sess,
	AlgoSHA512256Sess,
}

// DigestAuth implements HTTP Digest authentication (RFC 2617 / RFC 7616),
// porting Cake\Http\Client\Auth\Digest.
type DigestAuth struct {
	client         *Client
	GenerateCnonce func() string
}

// NewDigestAuth creates a DigestAuth strategy using client to fetch challenge
// parameters when realm is not pre-supplied.
func NewDigestAuth(client *Client) *DigestAuth {
	return &DigestAuth{client: client}
}

func (d *DigestAuth) cnonce() string {
	if d.GenerateCnonce != nil {
		return d.GenerateCnonce()
	}
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}

// Authentication attaches a Digest Authorization header to req.
func (d *DigestAuth) Authentication(ctx context.Context, req *Request, credentials map[string]any) (*Request, error) {
	user, okUser := credString(credentials, "username")
	pass, okPass := credString(credentials, "password")
	if !okUser || !okPass {
		return req, nil
	}

	creds := make(map[string]any, len(credentials))
	for k, v := range credentials {
		creds[k] = v
	}
	if _, hasRealm := credString(creds, "realm"); !hasRealm {
		var err error
		creds, err = d.getServerInfo(ctx, req, creds)
		if err != nil {
			return nil, err
		}
	}
	realm, hasRealm := credString(creds, "realm")
	if !hasRealm || realm == "" {
		return req, nil
	}

	algo := AlgoMD5
	if a, ok := credString(creds, "algorithm"); ok && a != "" {
		algo = a
	}
	hashFn, isSess, ok := digestHashFunc(algo)
	if !ok {
		return nil, fmt.Errorf("%w: Invalid Algorithm. Valid ones are: %s", ErrInvalidAlgo, strings.Join(digestAlgoOrder, ","))
	}

	qop, _ := credString(creds, "qop")
	if qop != "" && qop != QOPAuth && qop != QOPAuthInt {
		return nil, fmt.Errorf("%w: Invalid QOP parameter. Valid types are: %s,%s", ErrInvalidQOP, QOPAuth, QOPAuthInt)
	}

	nonce, _ := credString(creds, "nonce")
	opaque, _ := credString(creds, "opaque")
	path := req.RequestTarget()

	ncNum := 1
	if rawNC, exists := creds["nc"]; exists {
		switch n := rawNC.(type) {
		case int:
			if n > 0 {
				ncNum = n
			}
		case string:
			if parsed, err := strconv.Atoi(n); err == nil && parsed > 0 {
				ncNum = parsed
			}
		}
	}
	nc := fmt.Sprintf("%08x", ncNum)

	cnonceVal, _ := credString(creds, "cnonce")
	var a1 string
	if isSess {
		cnonceVal = d.cnonce()
		a1 = digestHash(hashFn, user+":"+realm+":"+pass) + ":" + nonce + ":" + cnonceVal
	} else {
		a1 = user + ":" + realm + ":" + pass
	}
	ha1 := digestHash(hashFn, a1)

	a2 := req.Method() + ":" + path
	var responseHash string
	if qop == "" {
		ha2 := digestHash(hashFn, a2)
		responseHash = digestHash(hashFn, ha1+":"+nonce+":"+ha2)
	} else {
		if qop == QOPAuthInt {
			a2 = req.Method() + ":" + path + ":" + digestHash(hashFn, req.StringBody())
		}
		if cnonceVal == "" {
			cnonceVal = d.cnonce()
		}
		ha2 := digestHash(hashFn, a2)
		responseHash = digestHash(hashFn, ha1+":"+nonce+":"+nc+":"+cnonceVal+":"+qop+":"+ha2)
	}

	escapedUser := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(user)
	var b strings.Builder
	b.WriteString("Digest ")
	b.WriteString(`username="` + escapedUser + `", `)
	b.WriteString(`realm="` + realm + `", `)
	b.WriteString(`nonce="` + nonce + `", `)
	b.WriteString(`uri="` + path + `", `)
	b.WriteString(`algorithm="` + algo + `"`)
	if qop != "" {
		b.WriteString(", qop=" + qop)
	}
	if isSess || qop != "" {
		b.WriteString(", nc=" + nc + `, cnonce="` + cnonceVal + `"`)
	}
	b.WriteString(`, response="` + responseHash + `"`)
	if opaque != "" {
		b.WriteString(`, opaque="` + opaque + `"`)
	}
	return req.WithHeader("Authorization", b.String()), nil
}

func (d *DigestAuth) getServerInfo(ctx context.Context, req *Request, creds map[string]any) (map[string]any, error) {
	if d.client == nil {
		return map[string]any{}, nil
	}
	resp, err := d.client.GetContext(ctx, req.URIString(), nil, Options{
		NoAuth: true,
	})
	if err != nil {
		return nil, err
	}
	headers := resp.Header("WWW-Authenticate")
	if len(headers) == 0 {
		return map[string]any{}, nil
	}
	parsed := cakehttp.ParseWwwAuthenticate(headers[0])
	for k, v := range parsed {
		creds[k] = v
	}
	if _, hasNC := creds["nc"]; !hasNC {
		algo, _ := credString(creds, "algorithm")
		qop, _ := credString(creds, "qop")
		if strings.Contains(algo, "-sess") || qop != "" {
			creds["nc"] = 1
		}
	}
	return creds, nil
}

func digestHashFunc(algo string) (func() hash.Hash, bool, bool) {
	switch algo {
	case AlgoMD5:
		return md5.New, false, true
	case AlgoMD5Sess:
		return md5.New, true, true
	case AlgoSHA256:
		return sha256.New, false, true
	case AlgoSHA256Sess:
		return sha256.New, true, true
	case AlgoSHA512256:
		return sha512.New512_256, false, true
	case AlgoSHA512256Sess:
		return sha512.New512_256, true, true
	default:
		return nil, false, false
	}
}

func digestHash(fn func() hash.Hash, s string) string {
	h := fn()
	_, _ = h.Write([]byte(s))
	return hex.EncodeToString(h.Sum(nil))
}

// OAuth implements OAuth 1.0a request signing (PLAINTEXT, HMAC-SHA1, RSA-SHA1),
// porting Cake\Http\Client\Auth\Oauth.
type OAuth struct{}

// Authentication signs req according to the OAuth 1.0a credentials map.
func (o *OAuth) Authentication(_ context.Context, req *Request, credentials map[string]any) (*Request, error) {
	consumerKey, ok := credString(credentials, "consumerKey")
	if !ok || consumerKey == "" {
		return req, nil
	}
	method, _ := credString(credentials, "method")
	if method == "" {
		method = "HMAC-SHA1"
	}
	method = strings.ToUpper(method)

	var (
		authVal string
		err     error
	)
	switch method {
	case "HMAC-SHA1":
		_, okCS := credString(credentials, "consumerSecret")
		_, okTok := credString(credentials, "token")
		_, okTS := credString(credentials, "tokenSecret")
		if !okCS || !okTok || !okTS {
			return req, nil
		}
		authVal = o.hmacSHA1(req, credentials)
	case "RSA-SHA1":
		if credentials["privateKey"] == nil {
			return req, nil
		}
		authVal, err = o.rsaSHA1(req, credentials)
		if err != nil {
			return nil, err
		}
	case "PLAINTEXT":
		_, okCS := credString(credentials, "consumerSecret")
		_, okTok := credString(credentials, "token")
		_, okTS := credString(credentials, "tokenSecret")
		if !okCS || !okTok || !okTS {
			return req, nil
		}
		authVal = o.plaintext(credentials)
	default:
		return nil, fmt.Errorf("%w: unknown Oauth signature method `%s`", ErrOAuth, method)
	}

	return req.WithHeader("Authorization", authVal), nil
}

func (o *OAuth) plaintext(credentials map[string]any) string {
	consumerKey, _ := credString(credentials, "consumerKey")
	consumerSecret, _ := credString(credentials, "consumerSecret")
	token, _ := credString(credentials, "token")
	tokenSecret, _ := credString(credentials, "tokenSecret")

	entries := []kvPair{
		{"oauth_version", "1.0"},
		{"oauth_nonce", randomHex(8)},
		{"oauth_timestamp", strconv.FormatInt(time.Now().Unix(), 10)},
		{"oauth_signature_method", "PLAINTEXT"},
		{"oauth_token", token},
		{"oauth_consumer_key", consumerKey},
	}
	if realm, ok := credString(credentials, "realm"); ok {
		entries = append(entries, kvPair{"oauth_realm", realm})
	}
	entries = append(entries, kvPair{"oauth_signature", consumerSecret + "&" + tokenSecret})
	return o.buildAuth(entries)
}

func (o *OAuth) hmacSHA1(req *Request, credentials map[string]any) string {
	consumerKey, _ := credString(credentials, "consumerKey")
	consumerSecret, _ := credString(credentials, "consumerSecret")
	token, _ := credString(credentials, "token")
	tokenSecret, _ := credString(credentials, "tokenSecret")
	nonce, ok := credString(credentials, "nonce")
	if !ok || nonce == "" {
		nonce = randomHex(8)
	}
	ts, ok := credString(credentials, "timestamp")
	if !ok || ts == "" {
		ts = strconv.FormatInt(time.Now().Unix(), 10)
	}

	baseValues := map[string]string{
		"oauth_version":          "1.0",
		"oauth_nonce":            nonce,
		"oauth_timestamp":        ts,
		"oauth_signature_method": "HMAC-SHA1",
		"oauth_token":            token,
		"oauth_consumer_key":     oauthEncode(consumerKey),
	}
	baseString := o.BaseString(req, baseValues)

	key := oauthEncode(consumerSecret) + "&" + oauthEncode(tokenSecret)
	mac := hmac.New(sha1.New, []byte(key))
	_, _ = mac.Write([]byte(baseString))
	sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	entries := []kvPair{
		{"oauth_version", "1.0"},
		{"oauth_nonce", nonce},
		{"oauth_timestamp", ts},
		{"oauth_signature_method", "HMAC-SHA1"},
		{"oauth_token", token},
		{"oauth_consumer_key", consumerKey},
	}
	if realm, ok := credString(credentials, "realm"); ok {
		entries = append(entries, kvPair{"oauth_realm", realm})
	}
	entries = append(entries, kvPair{"oauth_signature", sig})
	return o.buildAuth(entries)
}

func (o *OAuth) rsaSHA1(req *Request, credentials map[string]any) (string, error) {
	consumerKey, _ := credString(credentials, "consumerKey")
	nonce, ok := credString(credentials, "nonce")
	if !ok || nonce == "" {
		nonce = randomHex(16)
	}
	ts, ok := credString(credentials, "timestamp")
	if !ok || ts == "" {
		ts = strconv.FormatInt(time.Now().Unix(), 10)
	}

	baseValues := map[string]string{
		"oauth_version":          "1.0",
		"oauth_nonce":            nonce,
		"oauth_timestamp":        ts,
		"oauth_signature_method": "RSA-SHA1",
		"oauth_consumer_key":     consumerKey,
	}
	entries := []kvPair{
		{"oauth_version", "1.0"},
		{"oauth_nonce", nonce},
		{"oauth_timestamp", ts},
		{"oauth_signature_method", "RSA-SHA1"},
		{"oauth_consumer_key", consumerKey},
	}
	if cs, ok := credString(credentials, "consumerSecret"); ok {
		baseValues["oauth_consumer_secret"] = cs
		entries = append(entries, kvPair{"oauth_consumer_secret", cs})
	}
	if tok, ok := credString(credentials, "token"); ok {
		baseValues["oauth_token"] = tok
		entries = append(entries, kvPair{"oauth_token", tok})
	}
	if tsVal, ok := credString(credentials, "tokenSecret"); ok {
		baseValues["oauth_token_secret"] = tsVal
		entries = append(entries, kvPair{"oauth_token_secret", tsVal})
	}
	baseString := o.BaseString(req, baseValues)

	if realm, ok := credString(credentials, "realm"); ok {
		entries = append(entries, kvPair{"oauth_realm", realm})
	}

	keyBytes, err := readCredentialAll(credentials["privateKey"])
	if err != nil {
		return "", fmt.Errorf("%w: openssl error: %w", ErrOAuth, err)
	}
	passphrase, err := readCredentialLine(credentials["privateKeyPassphrase"])
	if err != nil {
		return "", fmt.Errorf("%w: openssl error: %w", ErrOAuth, err)
	}

	rsaKey, err := parseRSAPrivateKeyPEM(keyBytes, passphrase)
	if err != nil {
		return "", fmt.Errorf("%w: openssl error: %w", ErrOAuth, err)
	}

	digest := sha1.Sum([]byte(baseString)) //nolint:gosec // RFC 5849 OAuth 1.0a RSA-SHA1
	sig, err := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA1, digest[:])
	if err != nil {
		return "", fmt.Errorf("%w: openssl error: %w", ErrOAuth, err)
	}
	entries = append(entries, kvPair{"oauth_signature", base64.StdEncoding.EncodeToString(sig)})
	return o.buildAuth(entries), nil
}

// BaseString constructs the OAuth 1.0a signature base string per RFC 5849 section 3.4.1.
func (o *OAuth) BaseString(req *Request, oauthValues map[string]string) string {
	parts := []string{
		oauthEncode(req.Method()),
		oauthEncode(o.normalizedURL(req.URI())),
		oauthEncode(o.normalizedParams(req, oauthValues)),
	}
	return strings.Join(parts, "&")
}

func (o *OAuth) normalizedURL(u *url.URL) string {
	if u == nil {
		return "://"
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	out := scheme + "://" + host
	isDefaultPort := (scheme == "http" && port == "80") || (scheme == "https" && port == "443")
	if port != "" && !isDefaultPort {
		out += ":" + port
	}
	out += u.Path
	return out
}

func (o *OAuth) normalizedParams(req *Request, oauthValues map[string]string) string {
	merged := map[string]any{}
	if u := req.URI(); u != nil && u.RawQuery != "" {
		mergeFormString(merged, u.RawQuery)
	}
	for k, v := range oauthValues {
		merged[k] = v
	}
	ct := req.HeaderLine("Content-Type")
	if ct == "" || strings.EqualFold(ct, "application/x-www-form-urlencoded") {
		if body := req.StringBody(); body != "" {
			mergeFormString(merged, body)
		}
	}

	pairs := normalizeOAuthData(merged, "")
	lines := make([]string, 0, len(pairs))
	for _, p := range pairs {
		lines = append(lines, p.k+"="+p.v)
	}
	slices.Sort(lines)
	return strings.Join(lines, "&")
}

func mergeFormString(dst map[string]any, raw string) {
	parsed := cakehttp.ParseForm(raw, cakehttp.FormLimits{})
	for k, v := range parsed {
		dst[k] = v
	}
}

type kvPair struct {
	k, v string
}

func normalizeOAuthData(args any, path string) []kvPair {
	var out []kvPair
	switch m := args.(type) {
	case map[string]any:
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			nextKey := k
			if path != "" {
				if isNumericKey(k) {
					nextKey = path
				} else {
					nextKey = path + "[" + k + "]"
				}
			}
			out = append(out, normalizeOAuthData(m[k], nextKey)...)
		}
	case []any:
		for _, item := range m {
			out = append(out, normalizeOAuthData(item, path)...)
		}
	case []string:
		for _, item := range m {
			out = append(out, kvPair{path, item})
		}
	default:
		out = append(out, kvPair{path, formatScalar(args)})
	}
	return out
}

func isNumericKey(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (o *OAuth) buildAuth(entries []kvPair) string {
	params := make([]string, 0, len(entries))
	for _, e := range entries {
		params = append(params, e.k+`="`+oauthEncode(e.v)+`"`)
	}
	return "OAuth " + strings.Join(params, ",")
}

func oauthEncode(s string) string {
	return utility.RawURLEncode(s)
}

func credString(creds map[string]any, key string) (string, bool) {
	v, ok := creds[key]
	if !ok || v == nil {
		return "", false
	}
	return formatScalar(v), true
}

func randomHex(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func readCredentialAll(v any) ([]byte, error) {
	switch x := v.(type) {
	case string:
		return []byte(x), nil
	case []byte:
		return x, nil
	case io.ReadSeeker:
		data, err := io.ReadAll(x)
		_, _ = x.Seek(0, io.SeekStart)
		return data, err
	case io.Reader:
		return io.ReadAll(x)
	default:
		return nil, fmt.Errorf("unsupported private key type %T", v)
	}
}

func readCredentialLine(v any) (string, error) {
	if v == nil {
		return "", nil
	}
	switch x := v.(type) {
	case string:
		return x, nil
	case []byte:
		return string(x), nil
	case io.ReadSeeker:
		br := bufio.NewReader(x)
		line, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", err
		}
		_, _ = x.Seek(0, io.SeekStart)
		return strings.TrimRight(line, "\r\n"), nil
	case io.Reader:
		br := bufio.NewReader(x)
		line, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	default:
		return "", fmt.Errorf("unsupported passphrase type %T", v)
	}
}

func parseRSAPrivateKeyPEM(pemBytes []byte, passphrase string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, fmt.Errorf("invalid PEM private key")
	}
	der := block.Bytes
	if strings.Contains(block.Headers["Proc-Type"], "ENCRYPTED") {
		if passphrase == "" {
			return nil, fmt.Errorf("encrypted private key requires passphrase")
		}
		var err error
		der, err = decryptRFC1423PEM(block, []byte(passphrase))
		if err != nil {
			return nil, err
		}
	}
	if key, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, err
	}
	rsaKey, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("private key is not RSA")
	}
	return rsaKey, nil
}

// decryptRFC1423PEM decrypts OpenSSL legacy encrypted PEM blocks
// (Proc-Type: 4,ENCRYPTED / DEK-Info: <CIPHER>,<IV-HEX>) without calling
// deprecated x509.DecryptPEMBlock.
func decryptRFC1423PEM(block *pem.Block, password []byte) ([]byte, error) {
	dekInfo := block.Headers["DEK-Info"]
	cipherName, ivHex, ok := strings.Cut(dekInfo, ",")
	if !ok {
		return nil, fmt.Errorf("malformed DEK-Info header")
	}
	iv, err := hex.DecodeString(strings.TrimSpace(ivHex))
	if err != nil || len(iv) < 8 {
		return nil, fmt.Errorf("invalid PEM IV")
	}

	var (
		keyLen int
		newBlk func([]byte) (cipher.Block, error)
	)
	switch strings.ToUpper(strings.TrimSpace(cipherName)) {
	case "AES-128-CBC":
		keyLen, newBlk = 16, aes.NewCipher
	case "AES-192-CBC":
		keyLen, newBlk = 24, aes.NewCipher
	case "AES-256-CBC":
		keyLen, newBlk = 32, aes.NewCipher
	case "DES-EDE3-CBC":
		keyLen, newBlk = 24, des.NewTripleDESCipher
	default:
		return nil, fmt.Errorf("unsupported PEM cipher %s", cipherName)
	}

	key := evpBytesToKeyMD5(password, iv[:8], keyLen)
	blk, err := newBlk(key)
	if err != nil {
		return nil, err
	}
	if len(iv) != blk.BlockSize() || len(block.Bytes) == 0 || len(block.Bytes)%blk.BlockSize() != 0 {
		return nil, fmt.Errorf("invalid encrypted PEM block length")
	}

	plain := make([]byte, len(block.Bytes))
	cipher.NewCBCDecrypter(blk, iv).CryptBlocks(plain, block.Bytes)

	pad := int(plain[len(plain)-1])
	if pad == 0 || pad > blk.BlockSize() || pad > len(plain) {
		return nil, fmt.Errorf("bad decrypt: invalid padding")
	}
	for _, b := range plain[len(plain)-pad:] {
		if int(b) != pad {
			return nil, fmt.Errorf("bad decrypt: invalid padding")
		}
	}
	return plain[:len(plain)-pad], nil
}

func evpBytesToKeyMD5(password, salt []byte, keyLen int) []byte {
	var derived []byte
	var prev []byte
	for len(derived) < keyLen {
		h := md5.New() //nolint:gosec // OpenSSL RFC 1423 EVP_BytesToKey KDF
		_, _ = h.Write(prev)
		_, _ = h.Write(password)
		_, _ = h.Write(salt)
		prev = h.Sum(nil)
		derived = append(derived, prev...)
	}
	return derived[:keyLen]
}
