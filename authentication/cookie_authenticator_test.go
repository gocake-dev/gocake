package authentication_test

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
	"golang.org/x/crypto/bcrypt"
)

const testCookieSalt = "cookie-test-salt-value-1234567890"
const marianoHash = "$2y$10$u05j8FjsvLBNdfhBhc21LOuVMpzpabVXQ9OpC2wO3pSO0q6t7HHMO"

func cookieIdentifier() *authentication.IdentifierCollection {
	return basicPasswordIdentifier(map[string]any{
		"mariano": map[string]any{
			"id":       1,
			"username": "mariano",
			"password": marianoHash,
		},
	})
}

func makeCookieV2Token(username, passwordHash string, expires int64, key string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(username + passwordHash + strconv.FormatInt(expires, 10)))
	b, _ := json.Marshal([]any{username, expires, hex.EncodeToString(mac.Sum(nil))})
	return string(b)
}

func makeCookieLegacyToken(t *testing.T, username, passwordHash string, withSalt bool, salt string) string {
	t.Helper()
	value := username + passwordHash
	plain := value
	if withSalt {
		mac := hmac.New(sha1.New, []byte(salt))
		_, _ = mac.Write([]byte(value))
		plain = value + hex.EncodeToString(mac.Sum(nil))
	}
	// Note: bcrypt has a 72-byte limit; in CakePHP PHP's bcrypt truncates to 72
	// bytes, while gocake's DefaultPasswordHasher refuses >72 bytes. Use a short
	// password hash or DefaultPasswordHasher directly on <=72 bytes, or check
	// how legacy tokens behave with a custom cost.
	hash, err := bcrypt.GenerateFromPassword([]byte(plain[:min(len(plain), 72)]), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal([]any{username, string(hash)})
	return string(b)
}

func reqWithCookie(target, name, val string) *cakehttp.ServerRequest {
	return request("GET", target, nil).WithCookies(map[string]string{name: val})
}

// Ports: Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateInvalidTokenMissingUsername, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateSuccess, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateExpandedCookie, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateNoSalt, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateInvalidSalt, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateUnknownUser
func TestCookieAuthenticateCore(t *testing.T) {
	withTestSalt(t, testCookieSalt)
	ids := cookieIdentifier()
	expires := time.Now().Add(24 * time.Hour).Unix()
	validTok := makeCookieV2Token("mariano", marianoHash, expires, testCookieSalt)

	// Missing username (single-element array)
	auth := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{})
	res, err := auth.Authenticate(reqWithCookie("/testpath", "CookieAuth", `["$2y$10$O5VgLDfIqszzr0Q47Ygkc.LkoLIwlIjc/OzoGp6yJasQlxcHU4.ES"]`))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsInvalid {
		t.Errorf("missing username = %v %v", res, err)
	}

	// Valid v2 token
	res, err = auth.Authenticate(reqWithCookie("/testpath", "CookieAuth", validTok))
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("valid token = %v %v", res, err)
	}

	// Expanded indexed cookie
	mac := hmac.New(sha256.New, []byte(testCookieSalt))
	_, _ = mac.Write([]byte("mariano" + marianoHash + strconv.FormatInt(expires, 10)))
	expandedReq := request("GET", "/testpath", nil).WithCookies(map[string]string{
		"CookieAuth[0]": "mariano",
		"CookieAuth[1]": strconv.FormatInt(expires, 10),
		"CookieAuth[2]": hex.EncodeToString(mac.Sum(nil)),
	})
	res, err = auth.Authenticate(expandedReq)
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("expanded cookie = %v %v", res, err)
	}

	// DisableLegacySalt (salt => false) still uses application salt for v2 tokens
	authNoSalt := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{
		DisableLegacySalt: true,
	})
	res, err = authNoSalt.Authenticate(reqWithCookie("/testpath", "CookieAuth", validTok))
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("noSalt v2 = %v %v", res, err)
	}

	// Explicit empty salt returns ErrInvalidSalt
	authBadSalt := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{}).SetSalt("")
	if _, err := authBadSalt.Authenticate(reqWithCookie("/testpath", "CookieAuth", validTok)); !errors.Is(err, authentication.ErrInvalidSalt) {
		t.Errorf("empty salt err = %v, want ErrInvalidSalt", err)
	}

	// Unknown user
	unknownTok, _ := json.Marshal([]any{"robert", expires, strings.Repeat("a", 64)})
	res, err = auth.Authenticate(reqWithCookie("/testpath", "CookieAuth", string(unknownTok)))
	if err != nil || res.Status() != authentication.StatusFailureIdentityNotFound {
		t.Errorf("unknown user = %v %v", res, err)
	}
}

// Ports: Authentication/Authenticator/CookieAuthenticatorTest::testCredentialsNotPresent, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateInvalidToken, Authentication/Authenticator/CookieAuthenticatorTest::testDESBypassRejected, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateExpiredToken, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateExpireModificationFailure, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateHashModificationFailure
func TestCookieAuthenticateTamperingAndExpiry(t *testing.T) {
	withTestSalt(t, testCookieSalt)
	ids := cookieIdentifier()
	auth := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{})

	// Credentials not present
	res, err := auth.Authenticate(request("GET", "/testpath", nil))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsMissing {
		t.Errorf("missing = %v %v", res, err)
	}

	// Wrong HMAC
	expires := time.Now().Add(24 * time.Hour).Unix()
	wrongHMAC, _ := json.Marshal([]any{"mariano", expires, strings.Repeat("0", 64)})
	res, err = auth.Authenticate(reqWithCookie("/testpath", "CookieAuth", string(wrongHMAC)))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsInvalid {
		t.Errorf("wrong hmac = %v %v", res, err)
	}

	// DES-crypt bypass rejected in both modes
	desTok, _ := json.Marshal([]any{"mariano", "xx9J1Q5B8tF12"})
	res, err = auth.Authenticate(reqWithCookie("/testpath", "CookieAuth", string(desTok)))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsInvalid {
		t.Errorf("DES grace period = %v %v", res, err)
	}
	authNoLegacy := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{DisableLegacyTokens: true})
	res, err = authNoLegacy.Authenticate(reqWithCookie("/testpath", "CookieAuth", string(desTok)))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsInvalid {
		t.Errorf("DES no legacy = %v %v", res, err)
	}

	// Expired token
	expiredTok := makeCookieV2Token("mariano", marianoHash, time.Now().Add(-time.Second).Unix(), testCookieSalt)
	res, err = auth.Authenticate(reqWithCookie("/testpath", "CookieAuth", expiredTok))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsInvalid {
		t.Errorf("expired = %v %v", res, err)
	}

	// Modified expiry timestamp
	mac := hmac.New(sha256.New, []byte(testCookieSalt))
	_, _ = mac.Write([]byte("mariano" + marianoHash + strconv.FormatInt(expires, 10)))
	origHash := hex.EncodeToString(mac.Sum(nil))
	modExp, _ := json.Marshal([]any{"mariano", expires + 1, origHash})
	res, err = auth.Authenticate(reqWithCookie("/testpath", "CookieAuth", string(modExp)))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsInvalid {
		t.Errorf("modified expiry = %v %v", res, err)
	}

	// Modified hash
	modHash, _ := json.Marshal([]any{"mariano", expires, origHash + "a"})
	res, err = auth.Authenticate(reqWithCookie("/testpath", "CookieAuth", string(modHash)))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsInvalid {
		t.Errorf("modified hash = %v %v", res, err)
	}
}

// Ports: Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateLegacyTokenSuccess, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateLegacyTokenNoSaltSuccess, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateLegacyTokenRejectedWhenDisabled, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateLegacyTokenUnknownUser, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateLegacyTokenExcessiveCostRejected, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateLegacyHashLimitsConfigurable
func TestCookieAuthenticateLegacy(t *testing.T) {
	withTestSalt(t, testCookieSalt)
	// Use a short stored password so username+password(+hmac) stays within bcrypt's 72-byte limit.
	shortPass := "short-pass"
	ids := basicPasswordIdentifier(map[string]any{
		"mariano": map[string]any{"id": 1, "username": "mariano", "password": shortPass},
	})

	legacySalted := makeCookieLegacyToken(t, "mariano", shortPass, true, testCookieSalt)
	auth := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{})

	// Legacy token success
	res, err := auth.Authenticate(reqWithCookie("/testpath", "CookieAuth", legacySalted))
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("legacy success = %v %v errs=%v", res, err, res.Errors())
	}

	// Legacy token without salt success
	legacyUnsalted := makeCookieLegacyToken(t, "mariano", shortPass, false, testCookieSalt)
	authUnsalted := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{DisableLegacySalt: true})
	res, err = authUnsalted.Authenticate(reqWithCookie("/testpath", "CookieAuth", legacyUnsalted))
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("legacy unsalted = %v %v", res, err)
	}

	// Legacy token rejected when disabled
	authDisabled := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{DisableLegacyTokens: true})
	res, err = authDisabled.Authenticate(reqWithCookie("/testpath", "CookieAuth", legacySalted))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsInvalid {
		t.Errorf("legacy disabled = %v %v", res, err)
	}

	// Legacy token unknown user
	res, err = auth.Authenticate(reqWithCookie("/testpath", "CookieAuth", `["robert","$2y$10$1bE1SgasKoz9WmEvUfuZLeYa6pQgxUIJ5LAoS/KGmC1hNuWkUG7ES"]`))
	if err != nil || res.Status() != authentication.StatusFailureIdentityNotFound {
		t.Errorf("legacy unknown = %v %v", res, err)
	}

	// Excessive bcrypt cost rejected at work-factor gate before password check
	abusiveHash := "$2y$20$" + strings.Repeat("a", 53)
	abusiveTok, _ := json.Marshal([]any{"mariano", abusiveHash})
	res, err = auth.Authenticate(reqWithCookie("/testpath", "CookieAuth", string(abusiveTok)))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsInvalid || !slices.Contains(res.Errors(), "Cookie token is invalid.") {
		t.Errorf("excessive cost = %v %v errs=%v", res, err, res.Errors())
	}

	// Configurable legacy cost ceiling
	authLowCap := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{
		LegacyMaxBcryptCost: 4,
	})
	res, err = authLowCap.Authenticate(reqWithCookie("/testpath", "CookieAuth", legacySalted))
	if err != nil || res.Status() != authentication.StatusFailureCredentialsInvalid {
		t.Errorf("low cost ceiling = %v %v", res, err)
	}
}

// Ports: Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateMalformedCookie, Authentication/Authenticator/CookieAuthenticatorTest::testAuthenticateDefaultConfigRoundtrip, Authentication/Authenticator/CookieAuthenticatorTest::testLegacyUpgradeAtLogin, Authentication/Authenticator/CookieAuthenticatorTest::testPersistIdentity
func TestCookieMalformedRoundtripAndPersist(t *testing.T) {
	withTestSalt(t, testCookieSalt)
	ids := cookieIdentifier()
	auth := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{})

	// Malformed cookies never panic and always return StatusFailureCredentialsInvalid
	for _, bad := range []string{
		`notjson`,
		`"abc"`,
		`123`,
		`{"a":"x","b":"y","c":"z"}`,
		`["a","b","c","d"]`,
		`["mariano",99999999999,123]`,
		`["mariano","soon","abc"]`,
		`[1,99999999999,"abc"]`,
	} {
		res, err := auth.Authenticate(reqWithCookie("/testpath", "CookieAuth", bad))
		if err != nil || res.Status() != authentication.StatusFailureCredentialsInvalid {
			t.Errorf("malformed %q = %v %v", bad, res, err)
		}
	}

	// Default config roundtrip
	req := request("POST", "/testpath", map[string]any{"remember_me": 1})
	resp := cakehttp.NewResponse()
	identity := map[string]any{"username": "mariano", "password": marianoHash}
	_, resp, err := auth.PersistIdentity(req, resp, identity)
	if err != nil {
		t.Fatal(err)
	}
	c := resp.Cookie("CookieAuth")
	if c == nil {
		t.Fatal("expected CookieAuth to be set")
	}
	res, err := auth.Authenticate(reqWithCookie("/testpath", "CookieAuth", c.Value))
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Errorf("default roundtrip = %v %v", res, err)
	}

	// Legacy upgrade at login produces a 3-part v2 cookie
	shortPass := "short-pass"
	shortIDs := basicPasswordIdentifier(map[string]any{
		"mariano": map[string]any{"id": 1, "username": "mariano", "password": shortPass},
	})
	authShort := authentication.NewCookieAuthenticator(shortIDs, authentication.CookieAuthenticatorConfig{})
	legacyTok := makeCookieLegacyToken(t, "mariano", shortPass, true, testCookieSalt)
	res, err = authShort.Authenticate(reqWithCookie("/testpath", "CookieAuth", legacyTok))
	if err != nil || res.Status() != authentication.StatusSuccess {
		t.Fatalf("legacy auth = %v %v", res, err)
	}
	_, resp2, err := authShort.PersistIdentity(req, cakehttp.NewResponse(), map[string]any{"username": "mariano", "password": shortPass})
	if err != nil {
		t.Fatal(err)
	}
	var decoded []any
	if err := json.Unmarshal([]byte(resp2.Cookie("CookieAuth").Value), &decoded); err != nil || len(decoded) != 3 {
		t.Errorf("upgraded cookie = %v (%v)", decoded, err)
	}

	// PersistIdentity with string, time.Time, and unix timestamp expires + SameSite
	targetTime := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, exp := range []any{"2030-01-01 00:00:00", targetTime, targetTime.Unix()} {
		a := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{
			Cookie: authentication.CookieConfig{
				Expires:  exp,
				SameSite: http.SameSiteNoneMode,
			},
		})
		_, r, err := a.PersistIdentity(req, cakehttp.NewResponse(), identity)
		if err != nil {
			t.Fatalf("expires %v: %v", exp, err)
		}
		ck := r.Cookie("CookieAuth")
		if ck == nil || ck.SameSite != http.SameSiteNoneMode || !ck.Expires.Equal(targetTime) {
			t.Fatalf("expires %v cookie = %#v", exp, ck)
		}
		var parts []any
		_ = json.Unmarshal([]byte(ck.Value), &parts)
		salt, _ := utility.Salt()
		mac := hmac.New(sha256.New, []byte(salt))
		_, _ = mac.Write([]byte("mariano" + marianoHash + strconv.FormatInt(targetTime.Unix(), 10)))
		wantHash := hex.EncodeToString(mac.Sum(nil))
		if len(parts) != 3 || parts[0] != "mariano" || int64(parts[1].(float64)) != targetTime.Unix() || parts[2] != wantHash {
			t.Errorf("parts = %v", parts)
		}
	}
}

// Ports: Authentication/Authenticator/CookieAuthenticatorTest::testPersistIdentityNoField, Authentication/Authenticator/CookieAuthenticatorTest::testPersistIdentityOtherField, Authentication/Authenticator/CookieAuthenticatorTest::testPersistIdentityInvalidExpiryTime, Authentication/Authenticator/CookieAuthenticatorTest::testPersistIdentityLoginUrlMismatch, Authentication/Authenticator/CookieAuthenticatorTest::testPersistIdentityInvalidConfig, Authentication/Authenticator/CookieAuthenticatorTest::testClearIdentity
func TestCookiePersistEdgeCasesAndClear(t *testing.T) {
	withTestSalt(t, testCookieSalt)
	ids := cookieIdentifier()
	identity := map[string]any{"username": "mariano", "password": marianoHash}

	// No remember_me field -> no cookie written
	auth := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{})
	_, resp, err := auth.PersistIdentity(request("POST", "/testpath", map[string]any{}), cakehttp.NewResponse(), identity)
	if err != nil || resp.Cookie("CookieAuth") != nil {
		t.Errorf("no field: cookie=%v err=%v", resp.Cookie("CookieAuth"), err)
	}

	// Custom rememberMeField
	authOther := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{RememberMeField: "other_field"})
	_, resp, err = authOther.PersistIdentity(request("POST", "/testpath", map[string]any{"other_field": 1}), cakehttp.NewResponse(), identity)
	if err != nil || resp.Cookie("CookieAuth") == nil {
		t.Errorf("other field: cookie=%v err=%v", resp.Cookie("CookieAuth"), err)
	}

	// Invalid expiry time
	authBadExp := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{
		Cookie: authentication.CookieConfig{Expires: "nope"},
	})
	if _, _, err := authBadExp.PersistIdentity(request("POST", "/testpath", map[string]any{"remember_me": 1}), cakehttp.NewResponse(), identity); !errors.Is(err, authentication.ErrInvalidCookieExpiry) {
		t.Errorf("invalid expiry err = %v, want ErrInvalidCookieExpiry", err)
	}

	// LoginUrl mismatch
	authLoginURL := authentication.NewCookieAuthenticator(ids, authentication.CookieAuthenticatorConfig{
		LoginURL: []string{"/users/login"},
	})
	_, resp, err = authLoginURL.PersistIdentity(request("POST", "/testpath", map[string]any{"remember_me": 1}), cakehttp.NewResponse(), identity)
	if err != nil || resp.Cookie("CookieAuth") != nil {
		t.Errorf("loginUrl mismatch: cookie=%v err=%v", resp.Cookie("CookieAuth"), err)
	}

	// Missing username field in identity
	badIdentity := map[string]any{"username": nil, "password": marianoHash}
	if _, _, err := authLoginURL.PersistIdentity(request("POST", "/users/login", map[string]any{"remember_me": 1}), cakehttp.NewResponse(), badIdentity); !errors.Is(err, authentication.ErrMissingIdentityFields) {
		t.Errorf("invalid identity err = %v, want ErrMissingIdentityFields", err)
	}

	// ClearIdentity sets expired empty cookie on path /
	_, resp, err = auth.ClearIdentity(request("GET", "/testpath", nil), cakehttp.NewResponse())
	if err != nil {
		t.Fatal(err)
	}
	ck := resp.Cookie("CookieAuth")
	if ck == nil || ck.Value != "" || ck.Path != "/" || !ck.Expires.Equal(time.Unix(1, 0).UTC()) {
		t.Errorf("cleared cookie = %#v", ck)
	}
}
