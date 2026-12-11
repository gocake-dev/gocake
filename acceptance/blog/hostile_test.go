package acceptance

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"
)

// Hostile input: what a stranger on the internet can send. None of it may
// take the server down, be answered with a 5xx, or cost unbounded memory or
// time. The limits come from the server environment variables configured by the harness.

// raw sends a request with an arbitrary body and headers through the
// browser's cookie jar.
func (b *browser) raw(method, target, contentType string, body []byte, headers map[string]string) *page {
	b.t.Helper()
	req, err := http.NewRequest(method, baseURL+target, bytes.NewReader(body))
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, target, err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		if strings.EqualFold(k, "Host") {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatalf("%s %s: %v\n--- last server output ---\n%s", method, target, err, lastLines(serverLog.String(), 30))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	b.mu.Lock()
	b.seen = append(b.seen, resp.Cookies()...)
	b.mu.Unlock()
	return &page{b: b, method: method, url: req.URL, status: resp.StatusCode, header: resp.Header, body: string(data)}
}

func (p *page) mustNotBeServerError() *page {
	p.b.t.Helper()
	if p.status >= 500 {
		p.fail("hostile input must be refused with a 4xx (or handled), not answered with %d", p.status)
	}
	return p
}

const formType = "application/x-www-form-urlencoded"

// PHP stops at 64 levels of nesting. The showcase port had no limit and one
// request overflowed the stack and ended the process.
func TestDeeplyNestedFormFieldDoesNotCrash(t *testing.T) {
	b := newBrowser(t)
	token := b.csrfToken()
	body := "email=a%40example.com&password=x&deep" + strings.Repeat("[]", 20000) + "=1"
	b.raw(http.MethodPost, "/users/login", formType, []byte(body), map[string]string{"X-CSRF-Token": token}).mustNotBeServerError()
	body = "deep" + strings.Repeat("[k]", 20000) + "=1"
	b.raw(http.MethodPost, "/users/login", formType, []byte(body), map[string]string{"X-CSRF-Token": token}).mustNotBeServerError()
	b.raw(http.MethodGet, "/articles?deep"+strings.Repeat("[]", 2000)+"=1", "", nil, nil).mustNotBeServerError()
	mustBeAlive(t)
}

func TestDeeplyNestedJsonDoesNotCrash(t *testing.T) {
	b := newBrowser(t)
	token := b.csrfToken()
	for _, body := range []string{
		strings.Repeat("[", 100000) + strings.Repeat("]", 100000),
		strings.Repeat(`{"a":`, 100000) + "1" + strings.Repeat("}", 100000),
	} {
		p := b.raw(http.MethodPost, "/users/login", "application/json", []byte(body), map[string]string{"X-CSRF-Token": token})
		p.mustNotBeServerError()
	}
	mustBeAlive(t)
}

// PHP's max_input_vars: a body with a huge number of fields is cut off or
// refused, not parsed without bound.
func TestManyFormFieldsDoNotCrash(t *testing.T) {
	b := newBrowser(t)
	token := b.csrfToken()
	var sb strings.Builder
	for i := 0; i < 50000; i++ {
		fmt.Fprintf(&sb, "f%d=1&", i)
	}
	sb.WriteString("email=a%40example.com&password=x")
	b.raw(http.MethodPost, "/users/login", formType, []byte(sb.String()), map[string]string{"X-CSRF-Token": token}).mustNotBeServerError()
	mustBeAlive(t)
}

// MAX_REQUEST_BODY bounds every request body.
func TestOversizedBodyIsRefused(t *testing.T) {
	b := newBrowser(t)
	token := b.csrfToken()
	body := "email=a%40example.com&password=" + strings.Repeat("x", 2*maxBodyBytes)
	p := b.raw(http.MethodPost, "/users/login", formType, []byte(body), map[string]string{"X-CSRF-Token": token})
	p.mustStatus(http.StatusRequestEntityTooLarge)
	mustBeAlive(t)
}

// The same limit covers multipart uploads, which must not spill to disk
// without bound.
func TestOversizedUploadIsRefused(t *testing.T) {
	b := newBrowser(t)
	token := b.csrfToken()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("email", "a@example.com")
	part, err := w.CreateFormFile("upload", "big.bin")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(bytes.Repeat([]byte("u"), 2*maxBodyBytes))
	_ = w.Close()
	p := b.raw(http.MethodPost, "/users/login", w.FormDataContentType(), buf.Bytes(), map[string]string{"X-CSRF-Token": token})
	p.mustStatus(http.StatusRequestEntityTooLarge)
	mustBeAlive(t)
}

// serverCloses reports how long the server took to close a connection after
// the client wrote what it was given and then went silent.
func serverCloses(t *testing.T, write string, readFirst bool) time.Duration {
	t.Helper()
	conn, err := net.DialTimeout("tcp", strings.TrimPrefix(baseURL, "http://"), 5*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(write)); err != nil {
		t.Fatalf("write: %v", err)
	}
	start := time.Now()
	limit := readTimeout + idleTimeout + 6*time.Second
	_ = conn.SetReadDeadline(start.Add(limit))
	buf := make([]byte, 64<<10)
	gotResponse := false
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			gotResponse = true
		}
		if err == nil {
			continue
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			t.Fatalf("the server kept a silent connection open for more than %s", limit)
		}
		if readFirst && !gotResponse {
			t.Fatalf("the connection was closed before any response: %v", err)
		}
		return time.Since(start)
	}
}

// SERVER_READ_TIMEOUT: a client that never finishes its headers is cut off.
func TestSlowHeadersAreCutOff(t *testing.T) {
	serverCloses(t, "GET / HTTP/1.1\r\nHost: localhost\r\nX-Slow: ", false)
	mustBeAlive(t)
}

// SERVER_READ_TIMEOUT also covers a body that stops arriving.
func TestSlowBodyIsCutOff(t *testing.T) {
	serverCloses(t, "POST /users/login HTTP/1.1\r\nHost: localhost\r\nContent-Type: "+formType+"\r\nContent-Length: 5000\r\n\r\nemail=a", false)
	mustBeAlive(t)
}

// SERVER_IDLE_TIMEOUT: a keep-alive connection is not kept for ever.
func TestIdleConnectionIsClosed(t *testing.T) {
	serverCloses(t, "GET / HTTP/1.1\r\nHost: localhost\r\n\r\n", true)
}

// The server stops cleanly: a request in flight when SIGTERM arrives is the
// harness's business (stopServer allows five seconds), so here only the cheap
// half is checked: unknown methods and protocol garbage do not hurt.
func TestProtocolGarbageDoesNotCrash(t *testing.T) {
	for _, junk := range []string{
		"\x16\x03\x01\x02\x00\x01\x00\x01\xfc\x03\x03", // a TLS hello on the plain port
		"GET / HTTP/9.9\r\n\r\n",
		"BREW /coffee HTCPCP/1.0\r\n\r\n",
		"GET " + strings.Repeat("/a", 40000) + " HTTP/1.1\r\nHost: localhost\r\n\r\n",
		"GET / HTTP/1.1\r\nHost: localhost\r\n" + strings.Repeat("X-Pad: "+strings.Repeat("p", 4000)+"\r\n", 400) + "\r\n",
	} {
		conn, err := net.DialTimeout("tcp", strings.TrimPrefix(baseURL, "http://"), 5*time.Second)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		_, _ = conn.Write([]byte(junk))
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, _ = io.Copy(io.Discard, conn)
		conn.Close()
	}
	mustBeAlive(t)
}

// Requests a browser would never send, each of which reached a panic or an
// unchecked error in some earlier port.
func TestMalformedRequestsNeverCauseServerErrors(t *testing.T) {
	b, _ := signedIn(t)
	token := b.csrfToken()
	csrf := map[string]string{"X-CSRF-Token": token}
	long := strings.Repeat("a", 5000)
	for _, target := range []string{
		"/articles?page=abc", "/articles?page=-1", "/articles?page=0", "/articles?page=99999999999999999999999",
		"/articles?page[]=1", "/articles?limit=-5", "/articles?limit=100000000",
		"/articles?sort=title%3BDROP%20TABLE%20articles", "/articles?sort[]=title", "/articles?sort=", "/articles?direction=sideways",
		"/articles?sort=title&direction=" + long, "/articles?%zz=1", "/articles?a=%", "/articles?=&&&=",
		"/articles/view/" + long, "/articles/view/%00", "/articles/view/..%2f..%2fetc%2fpasswd", "/articles/view/%ff%fe",
		"/articles/edit/" + long, "/articles/tagged/" + long, "/articles/tagged/a/b/c/d/e/f/g/h",
		"/articles." + long, "/articles.json?page=abc", "/%2e%2e/%2e%2e/etc/passwd", "//articles//", "/articles/view",
	} {
		b.raw(http.MethodGet, target, "", nil, nil).mustNotBeServerError()
	}
	for _, h := range []map[string]string{
		{"Cookie": "=; ;;; =x; a; csrfToken"},
		{"Cookie": "csrfToken=" + long + long},
		{"Cookie": strings.Repeat("c=1; ", 3000)},
		{"Accept": long}, {"Accept": ";;;,,,q=x"}, {"Accept-Language": long},
		{"X-Forwarded-Proto": "gopher"}, {"X-Forwarded-For": long}, {"X-Forwarded-Host": "evil.example"},
		{"X-HTTP-Method-Override": "BREW"}, {"Content-Length": "0"}, {"Range": "bytes=9-1,5-,-" + long},
		{"If-Modified-Since": "not a date"}, {"Authorization": "Basic %%%"}, {"Authorization": "Bearer " + long},
	} {
		b.raw(http.MethodGet, "/articles", "", nil, h).mustNotBeServerError()
		b.raw(http.MethodGet, "/css/", "", nil, h).mustNotBeServerError()
	}
	for _, c := range []struct{ contentType, body string }{
		{"multipart/form-data", "no boundary"},
		{"multipart/form-data; boundary=", "x"},
		{"multipart/form-data; boundary=b", "--b\r\nContent-Disposition: form-data; name=\r\n\r\n"},
		{formType, "%zz=%&=&&a[=1&b]=2&c[[]]=3&[]=4"},
		{formType + "; charset=klingon", "title=x"},
		{"application/json", "{"}, {"application/json", "\xff\xfe"}, {"application/json", "null"}, {"application/json", `"just a string"`},
		{"application/json", `{"title":{"nested":["not","a","string"]},"body":7,"tag_string":[]}`},
		{"application/xml", "<a><b></a>"}, {"text/plain", long}, {";;;", "x"}, {"", "title=x"},
	} {
		b.raw(http.MethodPost, "/articles/add", c.contentType, []byte(c.body), csrf).mustNotBeServerError()
	}
	for _, method := range []string{"PUT", "PATCH", "DELETE", "OPTIONS", "HEAD", "TRACE", "PROPFIND", "BREW"} {
		b.raw(method, "/articles", "", nil, csrf).mustNotBeServerError()
		b.raw(method, "/users/login", "", nil, csrf).mustNotBeServerError()
	}
	mustBeAlive(t)
}

func median(d []time.Duration) time.Duration {
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return d[len(d)/2]
}

// A failed login must cost the same whether or not the account exists, or the
// response time tells an attacker which e-mail addresses are registered.
func TestLoginTimingDoesNotRevealAccounts(t *testing.T) {
	known := newAccount()
	newBrowser(t).register(known).mustRedirectTo("/users/login")
	b := newBrowser(t)
	token := b.csrfToken()
	attempt := func(email string) time.Duration {
		form := url.Values{"email": {email}, "password": {"definitely not the password"}}
		start := time.Now()
		p := b.do(http.MethodPost, "/users/login", form, map[string]string{"X-CSRF-Token": token})
		took := time.Since(start)
		p.mustStatus(200).mustSee("Invalid email or password")
		return took
	}
	var existing, unknown []time.Duration
	for i := 0; i < 7; i++ {
		existing = append(existing, attempt(known.email))
		unknown = append(unknown, attempt(uniq()+"@example.com"))
	}
	e, u := median(existing), median(unknown)
	if u < e/2 || e < u/2 {
		t.Fatalf("a failed login takes %s for an existing account and %s for an unknown one; the two must cost the same", e, u)
	}
}

// LOGIN_MAX_ATTEMPTS failed logins for one identifier are allowed; after that
// the answer is 429 with Retry-After, even for the right password.
func TestLoginIsRateLimited(t *testing.T) {
	a := newAccount()
	newBrowser(t).register(a).mustRedirectTo("/users/login")
	b := newBrowser(t)
	token := b.csrfToken()
	try := func(password string) *page {
		form := url.Values{"email": {a.email}, "password": {password}}
		return b.do(http.MethodPost, "/users/login", form, map[string]string{"X-CSRF-Token": token})
	}
	for i := 1; i <= loginMaxAttempts; i++ {
		try("wrong password").mustStatus(200).mustSee("Invalid email or password")
	}
	for _, password := range []string{"wrong password", a.password} {
		p := try(password).mustStatus(http.StatusTooManyRequests)
		if p.header.Get("Retry-After") == "" {
			p.fail("a 429 should say when to come back, in Retry-After")
		}
	}
	// Other accounts are not affected.
	signedIn(t)
}

// Absolute URLs come from APP_BASE_URL. A forged Host header must not end up
// in a redirect, where it would send a victim to the attacker's site.
func TestRedirectsIgnoreHostHeader(t *testing.T) {
	b := newBrowser(t)
	for _, h := range []map[string]string{{"Host": "evil.example"}, {"X-Forwarded-Host": "evil.example"}} {
		p := b.raw(http.MethodGet, "/articles/add", "", nil, h)
		if !p.isRedirect() {
			p.fail("a logged-out request for /articles/add should redirect to the login page")
		}
		loc := p.header.Get("Location")
		if strings.Contains(loc, "evil.example") {
			p.fail("the redirect %q was built from the request's Host header", loc)
		}
		if strings.Contains(loc, "://") && !strings.HasPrefix(loc, baseURL+"/") {
			p.fail("an absolute redirect must start with APP_BASE_URL (%s), got %q", baseURL, loc)
		}
		if strings.Contains(p.body, "evil.example") {
			p.fail("the forged host appears in the response body")
		}
	}
}

// Behind a proxy that terminates TLS (TRUST_PROXY, X-Forwarded-Proto: https)
// every cookie is marked Secure; over plain HTTP none is, or it would never
// come back.
func TestCookiesAreSecureBehindHttpsProxy(t *testing.T) {
	b := newBrowser(t)
	p := b.raw(http.MethodGet, "/users/login", "", nil, map[string]string{"X-Forwarded-Proto": "https"})
	p.mustStatus(200)
	if len(b.seen) == 0 {
		p.fail("the login page should set the csrfToken cookie")
	}
	for _, c := range b.seen {
		if !c.Secure {
			p.fail("cookie %q should be Secure when the request arrived over HTTPS at the proxy", c.Name)
		}
	}
	plain := newBrowser(t)
	plain.get("/users/login").mustStatus(200)
	for _, c := range plain.seen {
		if c.Secure {
			t.Fatalf("cookie %q is Secure on a plain HTTP request", c.Name)
		}
	}
}

// Every cookie states SameSite, so a cross-site request does not carry the
// session.
func TestCookiesHaveSameSite(t *testing.T) {
	b, _ := signedIn(t)
	if len(b.seen) < 2 {
		t.Fatalf("signing in should set a CSRF cookie and a session cookie, saw %d cookies", len(b.seen))
	}
	for _, c := range b.seen {
		if c.SameSite != http.SameSiteLaxMode && c.SameSite != http.SameSiteStrictMode {
			t.Fatalf("cookie %q should be SameSite=Lax or Strict", c.Name)
		}
	}
}

// Responses carry the headers that stop content sniffing and framing.
func TestSecurityHeaders(t *testing.T) {
	p := newBrowser(t).get("/articles").mustStatus(200)
	if got := p.header.Get("X-Content-Type-Options"); got != "nosniff" {
		p.fail("want X-Content-Type-Options: nosniff, got %q", got)
	}
	if p.header.Get("X-Frame-Options") == "" && !strings.Contains(p.header.Get("Content-Security-Policy"), "frame-ancestors") {
		p.fail("the page should forbid framing with X-Frame-Options or a frame-ancestors policy")
	}
}
