package client_test

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp/client"
)

func newDigestTestPair(challengeHeaders []string) (*client.Client, *client.DigestAuth) {
	c := client.New(map[string]any{
		"adapter": client.AdapterFunc(func(_ context.Context, _ *client.Request, _ map[string]any) ([]*client.Response, error) {
			return []*client.Response{client.MustResponse(challengeHeaders, "")}, nil
		}),
	})
	d := client.NewDigestAuth(c)
	d.GenerateCnonce = func() string { return "cnonce" }
	return c, d
}

// Ports: Http/Client/Auth/DigestTest::testRealmAndNonceFromExtraRequest
// Ports: Http/Client/Auth/DigestTest::testQopAuth
// Ports: Http/Client/Auth/DigestTest::testQopAuthInt
// Ports: Http/Client/Auth/DigestTest::testQopFailure
// Ports: Http/Client/Auth/DigestTest::testOpaque
func TestDigestAuthentication(t *testing.T) {
	ctx := context.Background()
	creds := map[string]any{"username": "admin", "password": "1234"}

	t.Run("realm and nonce from extra request", func(t *testing.T) {
		_, d := newDigestTestPair([]string{
			`WWW-Authenticate: Digest realm="The batcave",nonce="4cded326c6c51"`,
		})
		req := client.MustRequest("http://example.com/some/path", client.MethodGet, nil, nil)
		out, err := d.Authentication(ctx, req, creds)
		if err != nil {
			t.Fatal(err)
		}
		h := out.HeaderLine("Authorization")
		for _, want := range []string{
			"Digest",
			`realm="The batcave"`,
			`nonce="4cded326c6c51"`,
			`response="a21a874c0b29165929f5d24d1aad2c47"`,
			`uri="/some/path"`,
		} {
			if !strings.Contains(h, want) {
				t.Fatalf("missing %q in %q", want, h)
			}
		}
		if strings.Contains(h, "qop=") || strings.Contains(h, "nc=") {
			t.Fatalf("unexpected qop/nc in %q", h)
		}
	})

	t.Run("qop auth", func(t *testing.T) {
		_, d := newDigestTestPair([]string{
			`WWW-Authenticate: Digest realm="The batcave",nonce="4cded326c6c51",qop="auth"`,
		})
		req := client.MustRequest("http://example.com/some/path", client.MethodGet, nil, nil)
		out, err := d.Authentication(ctx, req, creds)
		if err != nil {
			t.Fatal(err)
		}
		h := out.HeaderLine("Authorization")
		if !strings.Contains(h, "qop=auth") || !strings.Contains(h, "nc=00000001") ||
			!regexp.MustCompile(`cnonce="[a-z0-9]+"`).MatchString(h) {
			t.Fatalf("unexpected header %q", h)
		}
	})

	t.Run("qop auth-int", func(t *testing.T) {
		_, d := newDigestTestPair([]string{
			`WWW-Authenticate: Digest realm="The batcave",nonce="4cded326c6c51",qop="auth-int"`,
		})
		req := client.MustRequest("http://example.com/some/path", client.MethodGet, nil, nil)
		out, err := d.Authentication(ctx, req, creds)
		if err != nil {
			t.Fatal(err)
		}
		h := out.HeaderLine("Authorization")
		if !strings.Contains(h, "qop=auth-int") || !strings.Contains(h, "nc=00000001") ||
			!regexp.MustCompile(`cnonce="[a-z0-9]+"`).MatchString(h) {
			t.Fatalf("unexpected header %q", h)
		}
	})

	t.Run("qop failure", func(t *testing.T) {
		_, d := newDigestTestPair([]string{
			`WWW-Authenticate: Digest realm="The batcave",nonce="4cded326c6c51",qop="wrong"`,
		})
		req := client.MustRequest("http://example.com/some/path", client.MethodGet, nil, nil)
		_, err := d.Authentication(ctx, req, creds)
		if !errors.Is(err, client.ErrInvalidQOP) {
			t.Fatalf("expected ErrInvalidQOP, got %v", err)
		}
		if !strings.Contains(err.Error(), "Invalid QOP parameter. Valid types are: auth,auth-int") {
			t.Fatalf("unexpected message: %q", err.Error())
		}
	})

	t.Run("opaque", func(t *testing.T) {
		_, d := newDigestTestPair([]string{
			`WWW-Authenticate: Digest realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		})
		req := client.MustRequest("http://example.com/some/path", client.MethodGet, nil, nil)
		out, err := d.Authentication(ctx, req, creds)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.HeaderLine("Authorization"), `opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`) {
			t.Fatalf("missing opaque in %q", out.HeaderLine("Authorization"))
		}
	})
}

// Ports: Http/Client/Auth/DigestTest::testAlgorithms
// Ports: Http/Client/Auth/DigestTest::testAlgorithmException
func TestDigestAlgorithmsAndError(t *testing.T) {
	ctx := context.Background()
	creds := map[string]any{"username": "admin", "password": "1234"}

	cases := []struct {
		name      string
		challenge string
		method    string
		data      any
		want      string
	}{
		{
			"MD5 none",
			`WWW-Authenticate: Digest algorithm="MD5", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
			client.MethodGet, nil,
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="MD5", response="a21a874c0b29165929f5d24d1aad2c47", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"MD5-sess none",
			`WWW-Authenticate: Digest algorithm="MD5-sess", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
			client.MethodGet, nil,
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="MD5-sess", nc=00000001, cnonce="cnonce", response="6807a3326271bd172439d17c2d03d295", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"SHA-256 none",
			`WWW-Authenticate: Digest algorithm="SHA-256", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
			client.MethodGet, nil,
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="SHA-256", response="65d00137c82412c7421ec9c8c08dccbbac667a1dedbae7db9cd888980e7af112", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"SHA-256-sess none",
			`WWW-Authenticate: Digest algorithm="SHA-256-sess", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
			client.MethodGet, nil,
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="SHA-256-sess", nc=00000001, cnonce="cnonce", response="a954ffbe615b56aa16e9a7f62ea34f4a4833bb75b670f73863e2209862d0fedf", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"SHA-512-256 none",
			`WWW-Authenticate: Digest algorithm="SHA-512-256", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
			client.MethodGet, nil,
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="SHA-512-256", response="112b7ab122e7be8b9b5e7f32b8e4d9d4f651a53a783f1a1f267434b51f54e3cd", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"SHA-512-256-sess none",
			`WWW-Authenticate: Digest algorithm="SHA-512-256-sess", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
			client.MethodGet, nil,
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="SHA-512-256-sess", nc=00000001, cnonce="cnonce", response="d0a3b5b3d10b585911a9f5fd4ec4bbe691124e5920d371e699203906ba65376f", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"MD5 auth",
			`WWW-Authenticate: Digest algorithm="MD5", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c",qop="auth"`,
			client.MethodGet, nil,
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="MD5", qop=auth, nc=00000001, cnonce="cnonce", response="716e45bf26c8abfa957d6799a34cc60f", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"MD5-sess auth",
			`WWW-Authenticate: Digest algorithm="MD5-sess", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c",qop="auth"`,
			client.MethodGet, nil,
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="MD5-sess", qop=auth, nc=00000001, cnonce="cnonce", response="1dfe066896bfab45282f088a390abe35", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"SHA-256 auth",
			`WWW-Authenticate: Digest algorithm="SHA-256", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c",qop="auth"`,
			client.MethodGet, nil,
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="SHA-256", qop=auth, nc=00000001, cnonce="cnonce", response="f2bf2df206fd8b244d20540a5b294e5af7c7839615230acce240e3954bae781a", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"SHA-256-sess auth",
			`WWW-Authenticate: Digest algorithm="SHA-256-sess", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c",qop="auth"`,
			client.MethodGet, nil,
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="SHA-256-sess", qop=auth, nc=00000001, cnonce="cnonce", response="9e912a2d25b9ed4d3f66bdc5f011d8be04d8971a18993adc845a0f4e5c486546", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"SHA-512-256 auth",
			`WWW-Authenticate: Digest algorithm="SHA-512-256", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c",qop="auth"`,
			client.MethodGet, nil,
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="SHA-512-256", qop=auth, nc=00000001, cnonce="cnonce", response="7569d573a117016388393fd682cbeb49a0a1af62366511a4e0d29b753ccf5e83", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"SHA-512-256-sess auth",
			`WWW-Authenticate: Digest algorithm="SHA-512-256-sess", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c",qop="auth"`,
			client.MethodGet, nil,
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="SHA-512-256-sess", qop=auth, nc=00000001, cnonce="cnonce", response="e100bc5a33a1c24943d5876bc2cf37cc45e1cde06069ed8b33a75fe032351e01", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"MD5 auth-int",
			`WWW-Authenticate: Digest algorithm="MD5", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c",qop="auth-int"`,
			client.MethodPost, map[string]any{"test": "test"},
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="MD5", qop=auth-int, nc=00000001, cnonce="cnonce", response="476738bf56cf2f24173902adfa55d236", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"MD5-sess auth-int",
			`WWW-Authenticate: Digest algorithm="MD5-sess", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c",qop="auth-int"`,
			client.MethodPost, map[string]any{"test": "test"},
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="MD5-sess", qop=auth-int, nc=00000001, cnonce="cnonce", response="beee6427899606fb6b3e09bb71b57c79", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"SHA-256 auth-int",
			`WWW-Authenticate: Digest algorithm="SHA-256", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c",qop="auth-int"`,
			client.MethodPost, map[string]any{"test": "test"},
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="SHA-256", qop=auth-int, nc=00000001, cnonce="cnonce", response="ca8f61f4d637343befeeb6282dc0302ebfc20ff974ff92b11c7e88836422f230", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"SHA-256-sess auth-int",
			`WWW-Authenticate: Digest algorithm="SHA-256-sess", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c",qop="auth-int"`,
			client.MethodPost, map[string]any{"test": "test"},
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="SHA-256-sess", qop=auth-int, nc=00000001, cnonce="cnonce", response="a2340619cd74256bc058bf2ea0c9fd62a27f9bf62fc295b8b3e94eab441a73d1", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"SHA-512-256 auth-int",
			`WWW-Authenticate: Digest algorithm="SHA-512-256", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c",qop="auth-int"`,
			client.MethodPost, map[string]any{"test": "test"},
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="SHA-512-256", qop=auth-int, nc=00000001, cnonce="cnonce", response="055498e5d59601bea5c735a084fa74a0d33ebde3b5788057ce8380f892e99cec", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
		{
			"SHA-512-256-sess auth-int",
			`WWW-Authenticate: Digest algorithm="SHA-512-256-sess", realm="The batcave",nonce="4cded326c6c51",opaque="d8ea7aa61a1693024c4cc3a516f49b3c",qop="auth-int"`,
			client.MethodPost, map[string]any{"test": "test"},
			`Digest username="admin", realm="The batcave", nonce="4cded326c6c51", uri="/some/path", algorithm="SHA-512-256-sess", qop=auth-int, nc=00000001, cnonce="cnonce", response="9dbc89190bfe55eec14b1d444e1922d016d20dad461a1e9d25121c0db0024d3d", opaque="d8ea7aa61a1693024c4cc3a516f49b3c"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, d := newDigestTestPair([]string{tc.challenge})
			req := client.MustRequest("http://example.com/some/path", tc.method, nil, tc.data)
			out, err := d.Authentication(ctx, req, creds)
			if err != nil {
				t.Fatal(err)
			}
			if got := out.HeaderLine("Authorization"); got != tc.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}

	t.Run("invalid algorithm", func(t *testing.T) {
		_, d := newDigestTestPair([]string{
			`WWW-Authenticate: Digest algorithm="WRONG",realm="The batcave",nonce="4cded326c6c51"`,
		})
		req := client.MustRequest("http://example.com/some/path", client.MethodGet, nil, nil)
		_, err := d.Authentication(ctx, req, creds)
		if !errors.Is(err, client.ErrInvalidAlgo) {
			t.Fatalf("expected ErrInvalidAlgo, got %v", err)
		}
		if !strings.Contains(err.Error(), "Invalid Algorithm. Valid ones are: MD5,SHA-256,SHA-512-256,MD5-sess,SHA-256-sess,SHA-512-256-sess") {
			t.Fatalf("unexpected error: %q", err.Error())
		}
	})
}

func assertOAuthSignatureFormat(t *testing.T, header string) {
	t.Helper()
	decoded, err := url.QueryUnescape(header)
	if err != nil {
		t.Fatalf("unescape failed: %v", err)
	}
	if !regexp.MustCompile(`oauth_signature="[a-zA-Z0-9/=+]+"`).MatchString(decoded) {
		t.Fatalf("signature format mismatch in %q", decoded)
	}
}

func generateTestRSAFixtures(t *testing.T, passphrase string) (plainPEM, encPEM, plainFile, encFile, passFile string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der := x509.MarshalPKCS1PrivateKey(key)
	plainBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: der,
	})

	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(iv); err != nil {
		t.Fatal(err)
	}
	aesKey := deriveTestEVPKey([]byte(passphrase), iv[:8], 16)
	blk, err := aes.NewCipher(aesKey)
	if err != nil {
		t.Fatal(err)
	}
	padLen := aes.BlockSize - (len(der) % aes.BlockSize)
	padded := make([]byte, len(der)+padLen)
	copy(padded, der)
	for i := len(der); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	ciphertext := make([]byte, len(padded))
	cipher.NewCBCEncrypter(blk, iv).CryptBlocks(ciphertext, padded)
	encBytes := pem.EncodeToMemory(&pem.Block{
		Type: "RSA PRIVATE KEY",
		Headers: map[string]string{
			"Proc-Type": "4,ENCRYPTED",
			"DEK-Info":  "AES-128-CBC," + strings.ToUpper(hex.EncodeToString(iv)),
		},
		Bytes: ciphertext,
	})

	dir := t.TempDir()
	plainFile = filepath.Join(dir, "key.pem")
	encFile = filepath.Join(dir, "key_with_passphrase.pem")
	passFile = filepath.Join(dir, "key_passphrase_lf")
	if err := os.WriteFile(plainFile, plainBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(encFile, encBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(passFile, []byte(passphrase+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return string(plainBytes), string(encBytes), plainFile, encFile, passFile
}

func deriveTestEVPKey(password, salt []byte, keyLen int) []byte {
	var out, prev []byte
	for len(out) < keyLen {
		h := md5.New()
		_, _ = h.Write(prev)
		_, _ = h.Write(password)
		_, _ = h.Write(salt)
		prev = h.Sum(nil)
		out = append(out, prev...)
	}
	return out[:keyLen]
}

// Ports: Http/Client/Auth/OauthTest::testBaseStringNormalizeUrl
// Ports: Http/Client/Auth/OauthTest::testBaseStringWithQueryString
// Ports: Http/Client/Auth/OauthTest::testBaseStringWithPostDataNestedArrays
// Ports: Http/Client/Auth/OauthTest::testBaseStringWithPostData
// Ports: Http/Client/Auth/OauthTest::testBaseStringWithXmlPostData
func TestOAuthBaseString(t *testing.T) {
	auth := &client.OAuth{}

	t.Run("normalize url", func(t *testing.T) {
		req := client.MustRequest("HTTP://exAmple.com:80/parts/foo", client.MethodGet, nil, nil)
		got := auth.BaseString(req, nil)
		if !strings.Contains(got, "GET&") || !strings.Contains(got, "http%3A%2F%2Fexample.com%2Fparts%2Ffoo") {
			t.Fatalf("unexpected base string %q", got)
		}
	})

	values := map[string]string{
		"oauth_version":          "1.0",
		"oauth_nonce":            "nonce123",
		"oauth_timestamp":        "1700000000",
		"oauth_signature_method": "HMAC-SHA1",
		"oauth_token":            "token",
		"oauth_consumer_key":     "consumer-key",
	}

	t.Run("with query string", func(t *testing.T) {
		req := client.MustRequest("http://example.com/search?q=pogo&cat=2", client.MethodGet, nil, nil)
		got := auth.BaseString(req, values)
		wantParams := "cat%3D2%26oauth_consumer_key%3Dconsumer-key%26oauth_nonce%3Dnonce123" +
			"%26oauth_signature_method%3DHMAC-SHA1%26oauth_timestamp%3D1700000000" +
			"%26oauth_token%3Dtoken%26oauth_version%3D1.0%26q%3Dpogo"
		if !strings.Contains(got, "GET&") || !strings.Contains(got, "http%3A%2F%2Fexample.com%2Fsearch&") || !strings.Contains(got, wantParams) {
			t.Fatalf("unexpected base string %q", got)
		}
	})

	t.Run("with nested post arrays", func(t *testing.T) {
		req := client.MustRequest("http://example.com/search?q=pogo", client.MethodPost, nil, map[string]any{
			"search": map[string]any{
				"filters": map[string]any{
					"field": "date",
					"value": "one two",
				},
			},
		})
		got := auth.BaseString(req, values)
		wantParams := "&oauth_consumer_key%3Dconsumer-key%26oauth_nonce%3Dnonce123" +
			"%26oauth_signature_method%3DHMAC-SHA1%26oauth_timestamp%3D1700000000" +
			"%26oauth_token%3Dtoken%26oauth_version%3D1.0%26q%3Dpogo" +
			"%26search%5Bfilters%5D%5Bfield%5D%3Ddate%26search%5Bfilters%5D%5Bvalue%5D%3Done%20two"
		if !strings.Contains(got, "POST&") || !strings.Contains(got, wantParams) {
			t.Fatalf("unexpected base string %q", got)
		}
	})

	t.Run("with post data and indexed array", func(t *testing.T) {
		req := client.MustRequest("http://example.com/search?q=pogo", client.MethodPost, nil, map[string]any{
			"address": "post",
			"zed":     "last",
			"tags":    []string{"oauth", "cake"},
		})
		got := auth.BaseString(req, values)
		wantParams := "&address%3Dpost%26oauth_consumer_key%3Dconsumer-key%26oauth_nonce%3Dnonce123" +
			"%26oauth_signature_method%3DHMAC-SHA1%26oauth_timestamp%3D1700000000" +
			"%26oauth_token%3Dtoken%26oauth_version%3D1.0%26q%3Dpogo" +
			"%26tags%3Dcake%26tags%3Doauth%26zed%3Dlast"
		if !strings.Contains(got, "POST&") || !strings.Contains(got, wantParams) {
			t.Fatalf("unexpected base string %q", got)
		}
	})

	t.Run("with xml post data excluded", func(t *testing.T) {
		req := client.MustRequest("http://example.com/search?q=pogo", client.MethodPost, map[string]string{
			"Content-Type": "application/xml",
		}, "<xml>stuff</xml>")
		got := auth.BaseString(req, values)
		wantParams := "oauth_consumer_key%3Dconsumer-key%26oauth_nonce%3Dnonce123" +
			"%26oauth_signature_method%3DHMAC-SHA1%26oauth_timestamp%3D1700000000" +
			"%26oauth_token%3Dtoken%26oauth_version%3D1.0%26q%3Dpogo"
		if !strings.Contains(got, "POST&") || !strings.Contains(got, wantParams) || strings.Contains(got, "xml") {
			t.Fatalf("unexpected base string %q", got)
		}
	})
}

// Ports: Http/Client/Auth/OauthTest::testExceptionUnknownSigningMethod
// Ports: Http/Client/Auth/OauthTest::testPlainTextSigning
// Ports: Http/Client/Auth/OauthTest::testHmacSigning
// Ports: Http/Client/Auth/OauthTest::testHmacBase64Signing
func TestOAuthPlaintextAndHMAC(t *testing.T) {
	ctx := context.Background()
	auth := &client.OAuth{}

	t.Run("unknown signing method", func(t *testing.T) {
		_, err := auth.Authentication(ctx, client.MustRequest("", "", nil, nil), map[string]any{
			"consumerSecret": "it is secret",
			"consumerKey":    "a key",
			"token":          "a token value",
			"tokenSecret":    "also secret",
			"method":         "silly goose",
		})
		if !errors.Is(err, client.ErrOAuth) {
			t.Fatalf("expected ErrOAuth, got %v", err)
		}
	})

	t.Run("plaintext signing", func(t *testing.T) {
		out, err := auth.Authentication(ctx, client.MustRequest("", "", nil, nil), map[string]any{
			"consumerSecret": "it is secret",
			"consumerKey":    "a key",
			"token":          "a token value",
			"tokenSecret":    "also secret",
			"method":         "plaintext",
		})
		if err != nil {
			t.Fatal(err)
		}
		h := out.HeaderLine("Authorization")
		for _, want := range []string{
			"OAuth",
			`oauth_version="1.0"`,
			`oauth_token="a%20token%20value"`,
			`oauth_consumer_key="a%20key"`,
			`oauth_signature_method="PLAINTEXT"`,
			`oauth_signature="it%20is%20secret%26also%20secret"`,
			"oauth_timestamp=",
			"oauth_nonce=",
		} {
			if !strings.Contains(h, want) {
				t.Fatalf("missing %q in %q", want, h)
			}
		}
	})

	t.Run("hmac signing", func(t *testing.T) {
		req := client.MustRequest("http://photos.example.net/photos", client.MethodGet, nil, map[string]any{
			"file": "vacation.jpg",
			"size": "original",
		})
		out, err := auth.Authentication(ctx, req, map[string]any{
			"consumerKey":    "dpf43f3p2l4k3l03",
			"consumerSecret": "kd94hf93k423kf44",
			"tokenSecret":    "pfkkdhi9sl3r4s00",
			"token":          "nnch734d00sl2jdk",
			"nonce":          "kllo9940pd9333jh",
			"timestamp":      "1191242096",
		})
		if err != nil {
			t.Fatal(err)
		}
		assertOAuthSignatureFormat(t, out.HeaderLine("Authorization"))
	})

	t.Run("hmac base64 consumerKey", func(t *testing.T) {
		req := client.MustRequest("http://photos.example.net/photos", client.MethodGet, nil, nil)
		out, err := auth.Authentication(ctx, req, map[string]any{
			"consumerKey":    "ZHBmNDNmM3AybDRrM2wwMw==",
			"consumerSecret": "kd94hf93k423kf44",
			"tokenSecret":    "pfkkdhi9sl3r4s00",
			"token":          "nnch734d00sl2jdk",
			"nonce":          "kllo9940pd9333jh",
			"timestamp":      "1191242096",
		})
		if err != nil {
			t.Fatal(err)
		}
		assertOAuthSignatureFormat(t, out.HeaderLine("Authorization"))
	})
}

// Ports: Http/Client/Auth/OauthTest::testRsaSigningString
// Ports: Http/Client/Auth/OauthTest::testRsaSigningFile
// Ports: Http/Client/Auth/OauthTest::testRsaSigningInvalidKey
// Ports: Http/Client/Auth/OauthTest::testRsaSigningIgnoresEarlierOpenSslErrors
func TestOAuthRSASigning(t *testing.T) {
	ctx := context.Background()
	auth := &client.OAuth{}
	plainPEM, _, plainFile, _, _ := generateTestRSAFixtures(t, "fancy-cakephp-passphrase")

	t.Run("rsa string", func(t *testing.T) {
		req := client.MustRequest("http://photos.example.net/photos", client.MethodGet, nil, map[string]any{
			"file": "vacation.jpg", "size": "original",
		})
		out, err := auth.Authentication(ctx, req, map[string]any{
			"method":      "RSA-SHA1",
			"consumerKey": "dpf43f3p2l4k3l03",
			"nonce":       "13917289812797014437",
			"timestamp":   "1196666512",
			"privateKey":  plainPEM,
		})
		if err != nil {
			t.Fatal(err)
		}
		assertOAuthSignatureFormat(t, out.HeaderLine("Authorization"))
	})

	t.Run("rsa file", func(t *testing.T) {
		f, err := os.Open(plainFile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		req := client.MustRequest("http://photos.example.net/photos", client.MethodGet, nil, map[string]any{
			"file": "vacation.jpg", "size": "original",
		})
		out, err := auth.Authentication(ctx, req, map[string]any{
			"method":      "RSA-SHA1",
			"consumerKey": "dpf43f3p2l4k3l03",
			"nonce":       "13917289812797014437",
			"timestamp":   "1196666512",
			"privateKey":  f,
		})
		if err != nil {
			t.Fatal(err)
		}
		assertOAuthSignatureFormat(t, out.HeaderLine("Authorization"))
	})

	t.Run("rsa invalid key", func(t *testing.T) {
		req := client.MustRequest("http://photos.example.net/photos", client.MethodGet, nil, nil)
		_, err := auth.Authentication(ctx, req, map[string]any{
			"method":      "RSA-SHA1",
			"consumerKey": "dpf43f3p2l4k3l03",
			"nonce":       "13917289812797014437",
			"timestamp":   "1196666512",
			"privateKey":  "not a private key",
		})
		if !errors.Is(err, client.ErrOAuth) || !strings.Contains(err.Error(), "openssl error") {
			t.Fatalf("expected openssl error, got %v", err)
		}
	})

	t.Run("rsa ignores earlier ssl errors", func(t *testing.T) {
		req := client.MustRequest("http://photos.example.net/photos", client.MethodGet, nil, nil)
		// Trigger an earlier invalid key error first and verify subsequent signing succeeds cleanly.
		_, err := auth.Authentication(ctx, req, map[string]any{
			"method":      "RSA-SHA1",
			"consumerKey": "dpf43f3p2l4k3l03",
			"privateKey":  "not a key",
		})
		if err == nil {
			t.Fatal("precondition: invalid key should error")
		}
		out, err := auth.Authentication(ctx, req, map[string]any{
			"method":      "RSA-SHA1",
			"consumerKey": "dpf43f3p2l4k3l03",
			"nonce":       "13917289812797014437",
			"timestamp":   "1196666512",
			"privateKey":  plainPEM,
		})
		if err != nil {
			t.Fatal(err)
		}
		assertOAuthSignatureFormat(t, out.HeaderLine("Authorization"))
	})
}

// Ports: Http/Client/Auth/OauthTest::testRsaSigningWithPassphraseString
// Ports: Http/Client/Auth/OauthTest::testRsaSigningStringWithPassphraseString
// Ports: Http/Client/Auth/OauthTest::testRsaSigningWithPassphraseFile
// Ports: Http/Client/Auth/OauthTest::testRsaSigningStringWithPassphraseFile
func TestOAuthRSAPassphrase(t *testing.T) {
	ctx := context.Background()
	auth := &client.OAuth{}
	const passphrase = "fancy-cakephp-passphrase"
	_, encPEM, _, encFile, passFile := generateTestRSAFixtures(t, passphrase)

	baseReq := func() *client.Request {
		return client.MustRequest("http://photos.example.net/photos", client.MethodGet, nil, map[string]any{
			"file": "vacation.jpg", "size": "original",
		})
	}

	t.Run("key file + passphrase string", func(t *testing.T) {
		kf, err := os.Open(encFile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = kf.Close() }()
		out, err := auth.Authentication(ctx, baseReq(), map[string]any{
			"method":               "RSA-SHA1",
			"consumerKey":          "dpf43f3p2l4k3l03",
			"nonce":                "13917289812797014437",
			"timestamp":            "1196666512",
			"privateKey":           kf,
			"privateKeyPassphrase": passphrase,
		})
		if err != nil {
			t.Fatal(err)
		}
		assertOAuthSignatureFormat(t, out.HeaderLine("Authorization"))
	})

	t.Run("key string + passphrase string", func(t *testing.T) {
		out, err := auth.Authentication(ctx, baseReq(), map[string]any{
			"method":               "RSA-SHA1",
			"consumerKey":          "dpf43f3p2l4k3l03",
			"nonce":                "13917289812797014437",
			"timestamp":            "1196666512",
			"privateKey":           encPEM,
			"privateKeyPassphrase": passphrase,
		})
		if err != nil {
			t.Fatal(err)
		}
		assertOAuthSignatureFormat(t, out.HeaderLine("Authorization"))
	})

	t.Run("key file + passphrase file rewound", func(t *testing.T) {
		kf, err := os.Open(encFile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = kf.Close() }()
		pf, err := os.Open(passFile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = pf.Close() }()

		out, err := auth.Authentication(ctx, baseReq(), map[string]any{
			"method":               "RSA-SHA1",
			"consumerKey":          "dpf43f3p2l4k3l03",
			"nonce":                "13917289812797014437",
			"timestamp":            "1196666512",
			"privateKey":           kf,
			"privateKeyPassphrase": pf,
		})
		if err != nil {
			t.Fatal(err)
		}
		assertOAuthSignatureFormat(t, out.HeaderLine("Authorization"))
		if pos, err := pf.Seek(0, io.SeekCurrent); err != nil || pos != 0 {
			t.Fatalf("passphrase file not rewound: pos=%d err=%v", pos, err)
		}
	})

	t.Run("key string + passphrase file rewound", func(t *testing.T) {
		pf, err := os.Open(passFile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = pf.Close() }()

		out, err := auth.Authentication(ctx, baseReq(), map[string]any{
			"method":               "RSA-SHA1",
			"consumerKey":          "dpf43f3p2l4k3l03",
			"nonce":                "13917289812797014437",
			"timestamp":            "1196666512",
			"privateKey":           encPEM,
			"privateKeyPassphrase": pf,
		})
		if err != nil {
			t.Fatal(err)
		}
		assertOAuthSignatureFormat(t, out.HeaderLine("Authorization"))
		if pos, err := pf.Seek(0, io.SeekCurrent); err != nil || pos != 0 {
			t.Fatalf("passphrase file not rewound: pos=%d err=%v", pos, err)
		}
	})
}
