package client_test

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/cakehttp/client"
	"github.com/gocake-dev/gocake/event"
)

// Ports: Http/ClientTest::testConstructConfig
// Ports: Http/ClientTest::testBuildUrl
func TestClientConfigAndBuildURL(t *testing.T) {
	t.Run("construct config", func(t *testing.T) {
		c := client.New(map[string]any{
			"scheme":   "http",
			"host":     "example.org",
			"basePath": "/api/v1",
		})
		cfg := c.Config().(map[string]any)
		if cfg["scheme"] != "http" || cfg["host"] != "example.org" || cfg["basePath"] != "/api/v1" {
			t.Fatalf("unexpected config: %#v", cfg)
		}

		ret := c.SetConfig(map[string]any{
			"auth": map[string]any{"username": "mark", "password": "secret"},
		})
		if ret != c {
			t.Fatal("SetConfig should return receiver")
		}
		cfg = c.Config().(map[string]any)
		if cfg["protocolVersion"] != "1.1" || !reflect.DeepEqual(cfg["auth"], map[string]any{"username": "mark", "password": "secret"}) {
			t.Fatalf("unexpected updated config: %#v", cfg)
		}
	})

	t.Run("buildUrl", func(t *testing.T) {
		c := client.New()
		cases := []struct {
			name  string
			want  string
			url   string
			query any
			opts  map[string]any
		}{
			{"nil opts", "http://example.com/test.html", "http://example.com/test.html", nil, nil},
			{"empty opts", "http://example.com/test.html", "http://example.com/test.html", nil, map[string]any{}},
			{"host opt", "http://example.com/test.html", "/test.html", nil, map[string]any{"host": "example.com"}},
			{"https", "https://example.com/test.html", "/test.html", nil, map[string]any{"host": "example.com", "scheme": "https"}},
			{"basePath", "https://example.com/api/v1/foo/test.html", "/foo/test.html", nil, map[string]any{"host": "example.com", "scheme": "https", "basePath": "/api/v1"}},
			{"basePath trailing slash", "https://example.com/api/v1/foo/test.html", "/foo/test.html", nil, map[string]any{"host": "example.com", "scheme": "https", "basePath": "/api/v1/"}},
			{"basePath no leading slash", "https://example.com/api/v1/foo/test.html", "/foo/test.html", nil, map[string]any{"host": "example.com", "scheme": "https", "basePath": "api/v1/"}},
			{"non-standard port", "http://example.com:8080/test.html", "/test.html", nil, map[string]any{"host": "example.com", "port": "8080"}},
			{"standard port 80 omitted", "http://example.com/test.html", "/test.html", nil, map[string]any{"host": "example.com", "port": "80"}},
			{"standard port 443 omitted", "https://example.com/test.html", "/test.html", nil, map[string]any{"host": "example.com", "scheme": "https", "port": "443"}},
			{"full url ignores opts", "http://example.com/test.html", "http://example.com/test.html", nil, map[string]any{"host": "example.com", "scheme": "https"}},
			{"query data RFC3986", "http://example.com/search?q=hi%20there&cat%5Bid%5D%5B0%5D=2&cat%5Bid%5D%5B1%5D=3", "http://example.com/search", []client.Field{{Name: "q", Value: "hi there"}, {Name: "cat", Value: map[string]any{"id": []int{2, 3}}}}, nil},
			{"existing query", "http://example.com/search?q=hi+there&id=12", "http://example.com/search?q=hi+there", map[string]any{"id": "12"}, nil},
			{"double slash not protocol relative", "http://example.com/test.html", "//test.html", nil, map[string]any{"scheme": "http", "host": "example.com", "protocolRelative": false}},
			{"protocol relative", "http://example.com/test.html", "//example.com/test.html", nil, map[string]any{"scheme": "http", "protocolRelative": true}},
			{"RFC 3986 special key", "https://example.com/operations?%24filter=operation_id%20eq%2012", "https://example.com/operations", map[string]any{"$filter": "operation_id eq 12"}, nil},
		}
		for _, tc := range cases {
			if got := c.BuildURL(tc.url, tc.query, tc.opts); got != tc.want {
				t.Fatalf("%s: got %q, want %q", tc.name, got, tc.want)
			}
		}
	})
}

// Ports: Http/ClientTest::testCreateFromUrlSetsScheme
// Ports: Http/ClientTest::testCreateFromUrlSetsHost
// Ports: Http/ClientTest::testCreateFromUrlSetsBasePath
// Ports: Http/ClientTest::testCreateFromUrlSetsPort
// Ports: Http/ClientTest::testCreateFromUrlOnlySetSchemePortHostBasePath
func TestClientCreateFromURL(t *testing.T) {
	c, err := client.CreateFromURL("https://example.co/")
	if err != nil {
		t.Fatal(err)
	}
	if c.Config("scheme") != "https" || c.Config("host") != "example.co" {
		t.Fatalf("scheme=%v host=%v", c.Config("scheme"), c.Config("host"))
	}

	c2, err := client.CreateFromURL("https://example.co/api/v1")
	if err != nil {
		t.Fatal(err)
	}
	if c2.Config("basePath") != "/api/v1" {
		t.Fatalf("basePath=%v", c2.Config("basePath"))
	}

	c3, err := client.CreateFromURL("https://example.co:8765/")
	if err != nil {
		t.Fatal(err)
	}
	if c3.Config("port") != 8765 {
		t.Fatalf("port=%v", c3.Config("port"))
	}

	c4, err := client.CreateFromURL("http://example.co:80/some/uri/?foo=bar")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"auth":                 nil,
		"adapter":              nil,
		"host":                 "example.co",
		"port":                 80,
		"scheme":               "http",
		"basePath":             "/some/uri/",
		"timeout":              30,
		"ssl_verify_peer":      true,
		"ssl_verify_peer_name": true,
		"ssl_verify_depth":     5,
		"ssl_verify_host":      true,
		"redirect":             false,
		"protocolVersion":      "1.1",
	}
	if !reflect.DeepEqual(c4.Config(), want) {
		t.Fatalf("got:\n%#v\nwant:\n%#v", c4.Config(), want)
	}
}

// Ports: Http/ClientTest::testCreateFromUrlThrowsInvalidExceptionWhenUrlCannotBeParsed
// Ports: Http/ClientTest::testCreateFromUrlThrowsInvalidArgumentExceptionWhenNoSchemeProvided
// Ports: Http/ClientTest::testCreateFromUrlThrowsInvalidArgumentExceptionWhenNoDomainProvided
func TestClientCreateFromURLErrors(t *testing.T) {
	_, err := client.CreateFromURL("htps://")
	if !errors.Is(err, client.ErrInvalidURL) || !strings.Contains(err.Error(), "String `htps://` did not parse") {
		t.Fatalf("got %v", err)
	}

	_, err = client.CreateFromURL("example.co")
	if !errors.Is(err, client.ErrInvalidURL) || !strings.Contains(err.Error(), "The URL was parsed but did not contain a scheme or host") {
		t.Fatalf("got %v", err)
	}

	_, err = client.CreateFromURL("/api/v1")
	if !errors.Is(err, client.ErrInvalidURL) || !strings.Contains(err.Error(), "The URL was parsed but did not contain a scheme or host") {
		t.Fatalf("got %v", err)
	}
}

// Ports: Http/ClientTest::testGetSimpleWithHeadersAndCookies
// Ports: Http/ClientTest::testGetSimpleWithHeadersStripNewlines
// Ports: Http/ClientTest::testGetNoData
// Ports: Http/ClientTest::testGetQuerystring
// Ports: Http/ClientTest::testGetQuerystringString
// Ports: Http/ClientTest::testGetWithContent
func TestClientGetRequests(t *testing.T) {
	t.Run("simple with headers and cookies", func(t *testing.T) {
		wantResp := client.MustResponse(nil, "")
		headers := map[string]string{
			"User-Agent":   "Cake",
			"Connection":   "close",
			"Content-Type": "application/x-www-form-urlencoded",
		}
		c := client.New(map[string]any{
			"protocolVersion": "2",
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				if req.Method() != client.MethodGet || req.ProtocolVersion() != "2" || req.URIString() != "http://cakephp.org/test.html" {
					t.Fatalf("unexpected req: %s %s %s", req.Method(), req.ProtocolVersion(), req.URIString())
				}
				if req.HeaderLine("Cookie") != "split=value" || req.HeaderLine("content-type") != headers["Content-Type"] || req.HeaderLine("connection") != "close" {
					t.Fatalf("unexpected headers: %v", req.Headers())
				}
				return []*client.Response{wantResp}, nil
			}),
		})
		resp, err := c.Get("http://cakephp.org/test.html", nil, client.Options{
			Headers: headers,
			Cookies: map[string]string{"split": "value"},
		})
		if err != nil || resp != wantResp {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
	})

	t.Run("strip newlines from headers", func(t *testing.T) {
		cases := []struct{ in, want string }{
			{"one\ntwo\n", "onetwo"},
			{"one\rtwo\r", "onetwo"},
			{"one\r\ntwo\r\n", "onetwo"},
			{"one\r two\r\n three", "one two three"},
		}
		for _, tc := range cases {
			wantResp := client.MustResponse(nil, "")
			c := client.New(map[string]any{
				"protocolVersion": "2",
				"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
					if got := req.HeaderLine("X-inject"); got != tc.want {
						t.Fatalf("got %q, want %q", got, tc.want)
					}
					return []*client.Response{wantResp}, nil
				}),
			})
			if _, err := c.Get("http://cakephp.org/test.html", nil, client.Options{
				Headers: map[string]string{"X-inject": tc.in},
			}); err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("get no data", func(t *testing.T) {
		wantResp := client.MustResponse(nil, "")
		c := client.New(map[string]any{
			"host": "cakephp.org",
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				if req.HeaderLine("Content-Type") != "" || req.URIString() != "http://cakephp.org/search" {
					t.Fatalf("ct=%q uri=%q", req.HeaderLine("Content-Type"), req.URIString())
				}
				return []*client.Response{wantResp}, nil
			}),
		})
		resp, err := c.Get("/search", nil)
		if err != nil || resp != wantResp {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
	})

	t.Run("get querystring", func(t *testing.T) {
		wantResp := client.MustResponse(nil, "")
		c := client.New(map[string]any{
			"host": "cakephp.org",
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				want := "http://cakephp.org/search?q=hi%20there&Category%5Bid%5D%5B0%5D=2&Category%5Bid%5D%5B1%5D=3"
				if req.URIString() != want {
					t.Fatalf("got %q, want %q", req.URIString(), want)
				}
				return []*client.Response{wantResp}, nil
			}),
		})
		_, err := c.Get("/search", []client.Field{
			{Name: "q", Value: "hi there"},
			{Name: "Category", Value: map[string]any{"id": []int{2, 3}}},
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("get querystring string", func(t *testing.T) {
		wantResp := client.MustResponse(nil, "")
		qs := "q=hi+there&Category%5Bid%5D%5B0%5D=2&Category%5Bid%5D%5B1%5D=3"
		c := client.New(map[string]any{
			"host": "cakephp.org",
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				if req.URIString() != "http://cakephp.org/search?"+qs {
					t.Fatalf("got %q", req.URIString())
				}
				return []*client.Response{wantResp}, nil
			}),
		})
		_, err := c.Get("/search", qs)
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("get with _content body", func(t *testing.T) {
		wantResp := client.MustResponse(nil, "")
		c := client.New(map[string]any{
			"host": "cakephp.org",
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				if req.Method() != client.MethodGet || req.URIString() != "http://cakephp.org/search" || req.StringBody() != "some data" {
					t.Fatalf("method=%s uri=%q body=%q", req.Method(), req.URIString(), req.StringBody())
				}
				return []*client.Response{wantResp}, nil
			}),
		})
		_, err := c.Get("/search", map[string]any{"_content": "some data"})
		if err != nil {
			t.Fatal(err)
		}
	})
}

// Ports: Http/ClientTest::testInvalidAuthenticationType
// Ports: Http/ClientTest::testGetWithAuthenticationAndProxy
// Ports: Http/ClientTest::testMethodsSimple
// Ports: Http/ClientTest::testHeadQuerystring
// Ports: Http/ClientTest::testSendRequest
func TestClientAuthAndMethods(t *testing.T) {
	t.Run("invalid auth type", func(t *testing.T) {
		called := false
		c := client.New(map[string]any{
			"host": "cakephp.org",
			"adapter": client.AdapterFunc(func(_ context.Context, _ *client.Request, _ map[string]any) ([]*client.Response, error) {
				called = true
				return nil, nil
			}),
		})
		_, err := c.Get("/", nil, client.Options{Auth: map[string]any{"type": "horribly broken"}})
		if !errors.Is(err, client.ErrInvalidAuth) || called {
			t.Fatalf("err=%v called=%v", err, called)
		}
	})

	t.Run("basic auth and proxy auth", func(t *testing.T) {
		wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("mark:secret"))
		wantProxy := "Basic " + base64.StdEncoding.EncodeToString([]byte("mark:pass"))
		c := client.New(map[string]any{
			"host": "cakephp.org",
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				if req.HeaderLine("Authorization") != wantAuth || req.HeaderLine("Proxy-Authorization") != wantProxy {
					t.Fatalf("auth=%q proxy=%q", req.HeaderLine("Authorization"), req.HeaderLine("Proxy-Authorization"))
				}
				return []*client.Response{client.MustResponse(nil, "")}, nil
			}),
		})
		if _, err := c.Get("/", nil, client.Options{
			Auth:  map[string]any{"username": "mark", "password": "secret"},
			Proxy: map[string]any{"username": "mark", "password": "pass"},
		}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("methods simple", func(t *testing.T) {
		invokers := []struct {
			method string
			call   func(*client.Client) (*client.Response, error)
		}{
			{client.MethodGet, func(c *client.Client) (*client.Response, error) { return c.Get("/projects/add", nil) }},
			{client.MethodPost, func(c *client.Client) (*client.Response, error) { return c.Post("/projects/add", nil) }},
			{client.MethodPut, func(c *client.Client) (*client.Response, error) { return c.Put("/projects/add", nil) }},
			{client.MethodDelete, func(c *client.Client) (*client.Response, error) { return c.Delete("/projects/add", nil) }},
			{client.MethodPatch, func(c *client.Client) (*client.Response, error) { return c.Patch("/projects/add", nil) }},
			{client.MethodOptions, func(c *client.Client) (*client.Response, error) { return c.Options("/projects/add", nil) }},
			{client.MethodTrace, func(c *client.Client) (*client.Response, error) { return c.Trace("/projects/add", nil) }},
		}
		for _, inv := range invokers {
			wantResp := client.MustResponse(nil, "")
			c := client.New(map[string]any{
				"host": "cakephp.org",
				"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
					if req.Method() != inv.method || req.URIString() != "http://cakephp.org/projects/add" {
						t.Fatalf("got %s %s", req.Method(), req.URIString())
					}
					return []*client.Response{wantResp}, nil
				}),
			})
			resp, err := inv.call(c)
			if err != nil || resp != wantResp {
				t.Fatalf("%s: resp=%v err=%v", inv.method, resp, err)
			}
		}
	})

	t.Run("head querystring", func(t *testing.T) {
		wantResp := client.MustResponse(nil, "")
		c := client.New(map[string]any{
			"host": "cakephp.org",
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				if req.Method() != client.MethodHead || req.URIString() != "http://cakephp.org/search?q=hi%20there" {
					t.Fatalf("got %s %s", req.Method(), req.URIString())
				}
				return []*client.Response{wantResp}, nil
			}),
		})
		resp, err := c.Head("/search", map[string]any{"q": "hi there"})
		if err != nil || resp != wantResp {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
	})

	t.Run("sendRequest", func(t *testing.T) {
		wantResp := client.MustResponse(nil, "")
		headers := map[string]string{
			"User-Agent":   "Cake",
			"Connection":   "close",
			"Content-Type": "application/x-www-form-urlencoded",
		}
		c := client.New(map[string]any{
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				if req.Method() != client.MethodGet || req.URIString() != "http://cakephp.org/test.html" ||
					req.HeaderLine("content-type") != headers["Content-Type"] || req.HeaderLine("connection") != "close" {
					t.Fatalf("unexpected req %+v", req)
				}
				return []*client.Response{wantResp}, nil
			}),
		})
		req := client.MustRequest("http://cakephp.org/test.html", client.MethodGet, headers, nil)
		resp, err := c.SendRequest(req)
		if err != nil || resp != wantResp {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
	})
}

// Ports: Http/ClientTest::testPostWithTypeKey
// Ports: Http/ClientTest::testPostWithContentType
// Ports: Http/ClientTest::testPostWithZero
// Ports: Http/ClientTest::testPostWithStringDataDefaultsToFormEncoding
// Ports: Http/ClientTest::testExceptionOnUnknownType
func TestClientPostAndContentTypes(t *testing.T) {
	t.Run("type key", func(t *testing.T) {
		for _, tc := range []struct{ typ, mime string }{
			{"application/json", "application/json"},
			{"json", "application/json"},
			{"xml", "application/xml"},
			{"application/xml", "application/xml"},
		} {
			c := client.New(map[string]any{
				"host": "cakephp.org",
				"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
					if req.HeaderLine("Content-Type") != tc.mime || req.HeaderLine("Accept") != tc.mime {
						t.Fatalf("type %s: ct=%q accept=%q", tc.typ, req.HeaderLine("Content-Type"), req.HeaderLine("Accept"))
					}
					return []*client.Response{client.MustResponse(nil, "")}, nil
				}),
			})
			if _, err := c.Post("/projects/add", "some data", client.Options{Type: tc.typ}); err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("post with content-type and empty map", func(t *testing.T) {
		c := client.New(map[string]any{
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				if req.HeaderLine("Content-Type") != "application/octet-stream" || req.StringBody() != "" {
					t.Fatalf("ct=%q body=%q", req.HeaderLine("Content-Type"), req.StringBody())
				}
				return []*client.Response{client.MustResponse(nil, "")}, nil
			}),
		})
		if _, err := c.Post("https://example.org/2/files/upload", map[string]any{}, client.Options{
			Headers: map[string]string{"Content-Type": "application/octet-stream"},
		}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("post with zero string", func(t *testing.T) {
		c := client.New(map[string]any{
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				if req.HeaderLine("Content-Type") != "application/octet-stream" || req.StringBody() != "0" {
					t.Fatalf("ct=%q body=%q", req.HeaderLine("Content-Type"), req.StringBody())
				}
				return []*client.Response{client.MustResponse(nil, "")}, nil
			}),
		})
		if _, err := c.Post("https://example.org/2/files/upload", "0", client.Options{
			Headers: map[string]string{"Content-Type": "application/octet-stream"},
		}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("string data defaults to form encoding", func(t *testing.T) {
		calls := 0
		data := "some=value&more=data"
		c := client.New(map[string]any{
			"host": "cakephp.org",
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				calls++
				if req.StringBody() != data || req.HeaderLine("content-type") != "application/x-www-form-urlencoded" {
					t.Fatalf("body=%q ct=%q", req.StringBody(), req.HeaderLine("content-type"))
				}
				return []*client.Response{client.MustResponse(nil, "")}, nil
			}),
		})
		_, _ = c.Post("/projects/add", data)
		_, _ = c.Put("/projects/add", data)
		_, _ = c.Delete("/projects/add", data)
		if calls != 3 {
			t.Fatalf("got %d calls, want 3", calls)
		}
	})

	t.Run("unknown type alias errors", func(t *testing.T) {
		called := false
		c := client.New(map[string]any{
			"host": "cakephp.org",
			"adapter": client.AdapterFunc(func(_ context.Context, _ *client.Request, _ map[string]any) ([]*client.Response, error) {
				called = true
				return nil, nil
			}),
		})
		_, err := c.Post("/projects/add", "it works", client.Options{Type: "invalid"})
		if !errors.Is(err, client.ErrInvalidType) || called {
			t.Fatalf("err=%v called=%v", err, called)
		}
	})
}

// Ports: Http/ClientTest::testCookieStorage
// Ports: Http/ClientTest::testCookieJar
// Ports: Http/ClientTest::testAddCookie
// Ports: Http/ClientTest::testAddCookieWithoutDomain
// Ports: Http/ClientTest::testAddCookieWithoutPath
func TestClientCookies(t *testing.T) {
	t.Run("cookie storage drops expired", func(t *testing.T) {
		resp := client.MustResponse([]string{
			"HTTP/1.0 200 Ok",
			"Set-Cookie: first=1",
			"Set-Cookie: expiring=now; Expires=Wed, 09-Jun-1999 10:18:14 GMT",
		}, "")
		c := client.New(map[string]any{
			"host": "cakephp.org",
			"adapter": client.AdapterFunc(func(_ context.Context, _ *client.Request, _ map[string]any) ([]*client.Response, error) {
				return []*client.Response{resp}, nil
			}),
		})
		if _, err := c.Get("/projects", nil); err != nil {
			t.Fatal(err)
		}
		if c.Cookies().Count() != 1 || !c.Cookies().Has("first") || c.Cookies().Has("expiring") {
			t.Fatalf("unexpected jar: count=%d", c.Cookies().Count())
		}
	})

	t.Run("cookieJar option", func(t *testing.T) {
		jar := cakehttp.NewCookieCollection()
		c := client.New(map[string]any{"cookieJar": jar})
		if c.Cookies() != jar {
			t.Fatal("expected exact jar reference")
		}
	})

	t.Run("addCookie requires domain and path", func(t *testing.T) {
		c := client.New()
		dom := "example.com"
		path := "/"
		empty := ""

		valid, err := cakehttp.CreateCookie("foo", "", cakehttp.CookieOptions{Path: &path, Domain: &dom})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.AddCookie(valid); err != nil || !c.Cookies().Has("foo") {
			t.Fatalf("addCookie failed: %v", err)
		}

		cNoDom := client.New()
		noDom, _ := cakehttp.CreateCookie("foo", "", cakehttp.CookieOptions{Path: &path, Domain: &empty})
		err = cNoDom.AddCookie(noDom)
		if !errors.Is(err, client.ErrInvalidCookie) || cNoDom.Cookies().Has("foo") {
			t.Fatalf("expected ErrInvalidCookie for empty domain, got %v", err)
		}

		cNoPath := client.New()
		noPath, _ := cakehttp.CreateCookie("foo", "", cakehttp.CookieOptions{Path: &empty, Domain: &dom})
		err = cNoPath.AddCookie(noPath)
		if !errors.Is(err, client.ErrInvalidCookie) || cNoPath.Cookies().Has("foo") {
			t.Fatalf("expected ErrInvalidCookie for empty path, got %v", err)
		}
	})
}

// Ports: Http/ClientTest::testRedirects
// Ports: Http/ClientTest::testRedirectsAcrossDomainsRemoveAuthorizationAndCookie
// Ports: Http/ClientTest::testRedirectsAcrossSchemeRemoveAuthorization
// Ports: Http/ClientTest::testRedirectDifferentSubDomains
func TestClientRedirects(t *testing.T) {
	t.Run("multi-hop redirects and cookies", func(t *testing.T) {
		step := 0
		c := client.New(map[string]any{
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, opts map[string]any) ([]*client.Response, error) {
				if _, hasRedirect := opts["redirect"]; hasRedirect {
					t.Fatal("adapter options must not contain redirect key")
				}
				step++
				switch step {
				case 1:
					if req.URIString() != "http://cakephp.org" {
						t.Fatalf("step 1 uri=%q", req.URIString())
					}
					return []*client.Response{client.MustResponse([]string{
						"HTTP/1.0 301",
						"Location: http://cakephp.org/redirect1?foo=bar",
						"Set-Cookie: redirect1=true;path=/",
					}, "")}, nil
				case 2:
					if req.URIString() != "http://cakephp.org/redirect1?foo=bar" {
						t.Fatalf("step 2 uri=%q", req.URIString())
					}
					return []*client.Response{client.MustResponse([]string{
						"HTTP/1.0 301",
						"Location: /redirect2#foo",
						"Set-Cookie: redirect2=true;path=/",
					}, "")}, nil
				default:
					if req.URIString() != "http://cakephp.org/redirect2#foo" || len(opts) != 0 {
						t.Fatalf("step 3 uri=%q opts=%v", req.URIString(), opts)
					}
					return []*client.Response{client.MustResponse([]string{"HTTP/1.0 200"}, "")}, nil
				}
			}),
		})
		resp, err := c.Send(client.MustRequest("http://cakephp.org", client.MethodGet, nil, nil), map[string]any{"redirect": 10})
		if err != nil || !resp.IsOk() || step != 3 {
			t.Fatalf("resp=%v err=%v step=%d", resp, err, step)
		}
		if !c.Cookies().Has("redirect1") || !c.Cookies().Has("redirect2") {
			t.Fatal("missing redirect cookies")
		}
	})

	t.Run("cross-domain strips Authorization and swaps cookies", func(t *testing.T) {
		step := 0
		c := client.New(map[string]any{
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				step++
				if step == 1 {
					if req.HeaderLine("Authorization") != "Bearer abc123" {
						t.Fatalf("missing auth on step 1")
					}
					ck := req.HeaderLine("Cookie")
					if !strings.Contains(ck, "match-cake") || !strings.Contains(ck, "sessionid") || strings.Contains(ck, "second-domain") {
						t.Fatalf("unexpected step 1 cookies: %q", ck)
					}
					return []*client.Response{client.MustResponse([]string{
						"HTTP/1.0 301",
						"Location: http://notcakephp.org/redirect1?foo=bar",
						"Set-Cookie: redirect1=true;path=/",
					}, "")}, nil
				}
				if req.HasHeader("Authorization") {
					t.Fatal("cross-domain redirect must strip Authorization")
				}
				ck := req.HeaderLine("Cookie")
				if !strings.Contains(ck, "second-domain") || strings.Contains(ck, "match-cake") || strings.Contains(ck, "sessionid") {
					t.Fatalf("unexpected step 2 cookies: %q", ck)
				}
				return []*client.Response{client.MustResponse([]string{
					"HTTP/1.0 200",
					"Set-Cookie: target=true; path=/",
				}, "")}, nil
			}),
		})
		d1, d2, p := "notcakephp.org", "cakephp.org", "/"
		ck1, _ := cakehttp.CreateCookie("second-domain", "not-cake", cakehttp.CookieOptions{Domain: &d1, Path: &p})
		ck2, _ := cakehttp.CreateCookie("match-cake", "1", cakehttp.CookieOptions{Domain: &d2, Path: &p})
		_ = c.AddCookie(ck1)
		_ = c.AddCookie(ck2)

		resp, err := c.Get("http://cakephp.org", nil, client.Options{
			Headers:  map[string]string{"Authorization": "Bearer abc123"},
			Cookies:  map[string]string{"sessionid": "cakephp-session"},
			Redirect: 2,
		})
		if err != nil || !resp.IsOk() || !c.Cookies().Has("target") {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
	})

	t.Run("cross-scheme strips Authorization and secure cookies", func(t *testing.T) {
		step := 0
		c := client.New(map[string]any{
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				step++
				if step == 1 {
					ck := req.HeaderLine("Cookie")
					if req.HeaderLine("Authorization") != "Bearer abc123" || !strings.Contains(ck, "secure") || !strings.Contains(ck, "match-cake") {
						t.Fatalf("step 1 unexpected auth/cookies: %q", ck)
					}
					return []*client.Response{client.MustResponse([]string{
						"HTTP/1.0 301",
						"Location: http://cakephp.org/redirect1?foo=bar",
					}, "")}, nil
				}
				if req.HasHeader("Authorization") {
					t.Fatal("cross-scheme redirect must strip Authorization")
				}
				ck := req.HeaderLine("Cookie")
				if strings.Contains(ck, "secure") || strings.Contains(ck, "sessionid") || !strings.Contains(ck, "match-cake") {
					t.Fatalf("step 2 unexpected cookies: %q", ck)
				}
				return []*client.Response{client.MustResponse([]string{
					"HTTP/1.0 200",
					"Set-Cookie: target=true; path=/",
				}, "")}, nil
			}),
		})
		dom, p, sec := "cakephp.org", "/", true
		ckSec, _ := cakehttp.CreateCookie("secure", "secure-cake", cakehttp.CookieOptions{Domain: &dom, Path: &p, Secure: &sec})
		ckPlain, _ := cakehttp.CreateCookie("match-cake", "1", cakehttp.CookieOptions{Domain: &dom, Path: &p})
		_ = c.AddCookie(ckSec)
		_ = c.AddCookie(ckPlain)

		resp, err := c.Get("https://cakephp.org", nil, client.Options{
			Headers:  map[string]string{"Authorization": "Bearer abc123"},
			Cookies:  map[string]string{"sessionid": "cakephp-session"},
			Redirect: 2,
		})
		if err != nil || !resp.IsOk() || !c.Cookies().Has("target") {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
	})

	t.Run("different subdomains", func(t *testing.T) {
		step := 0
		finalResp := client.MustResponse([]string{"HTTP/1.0 200"}, "")
		c := client.New(map[string]any{
			"adapter": client.AdapterFunc(func(_ context.Context, req *client.Request, _ map[string]any) ([]*client.Response, error) {
				step++
				if step == 1 {
					return []*client.Response{client.MustResponse([]string{
						"HTTP/1.0 301",
						"Location: http://backstage.example.org",
					}, "")}, nil
				}
				if req.URIString() != "http://backstage.example.org" || req.HeaderLine("Cookie") != "session=backend" {
					t.Fatalf("step 2 uri=%q cookie=%q", req.URIString(), req.HeaderLine("Cookie"))
				}
				return []*client.Response{finalResp}, nil
			}),
		})
		d1, d2, p := "backstage.example.org", "auth.example.org", "/"
		ck1, _ := cakehttp.CreateCookie("session", "backend", cakehttp.CookieOptions{Domain: &d1, Path: &p})
		ck2, _ := cakehttp.CreateCookie("session", "authz", cakehttp.CookieOptions{Domain: &d2, Path: &p})
		_ = c.AddCookie(ck1)
		_ = c.AddCookie(ck2)

		resp, err := c.Send(client.MustRequest("http://auth.example.org", client.MethodGet, nil, nil), map[string]any{"redirect": 10})
		if err != nil || resp != finalResp {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
	})
}

// Ports: Http/ClientTest::testBeforeSend
// Ports: Http/ClientTest::testBeforeSendModifyRequest
// Ports: Http/ClientTest::testBeforeSendReturnResponse
// Ports: Http/ClientTest::testAfterSendModifyResponse
func TestClientEvents(t *testing.T) {
	t.Run("beforeSend triggered", func(t *testing.T) {
		client.RegisterMockCleanup(t)
		triggered := false
		c := client.New()
		c.EventManager().On(client.EventBeforeSend, event.Func(func(_ context.Context, _ *event.Event) error {
			triggered = true
			return nil
		}))
		client.AddMockResponse(client.MethodGet, "http://foo.test", client.MustResponse(nil, "test"))
		resp, err := c.Get("http://foo.test", nil, client.Options{Extra: map[string]any{"some": "thing"}})
		if err != nil || resp.StringBody() != "test" || !triggered {
			t.Fatalf("resp=%v err=%v triggered=%v", resp, err, triggered)
		}
		client.ClearMockResponses()
	})

	t.Run("beforeSend modify request and adapterOptions", func(t *testing.T) {
		client.RegisterMockCleanup(t)
		c := client.New()
		c.EventManager().On(client.EventBeforeSend, event.Func(func(_ context.Context, ev *event.Event) error {
			ev.SetData("request", client.MustRequest("http://bar.test", client.MethodGet, nil, nil))
			ev.SetData("adapterOptions", map[string]any{"some": "value"})
			return nil
		}))
		client.AddMockResponse(client.MethodGet, "http://bar.test", client.MustResponse(nil, "other"), client.MockOptions{
			Match: func(_ *client.Request, opts map[string]any) bool {
				return reflect.DeepEqual(opts, map[string]any{"some": "value"})
			},
		})
		resp, err := c.Get("http://foo.test", nil)
		if err != nil || resp.StringBody() != "other" {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
		client.ClearMockResponses()
	})

	t.Run("beforeSend short-circuit returns response", func(t *testing.T) {
		c := client.New()
		sawRequestSent := true
		c.EventManager().On(client.EventBeforeSend, event.Func(func(_ context.Context, ev *event.Event) error {
			ev.SetResult(client.MustResponse(nil, "short circuit"))
			return nil
		}))
		c.EventManager().On(client.EventAfterSend, event.Func(func(_ context.Context, ev *event.Event) error {
			sawRequestSent, _ = ev.Data("requestSent").(bool)
			return nil
		}))
		resp, err := c.Get("http://foo.test", nil)
		if err != nil || resp.StringBody() != "short circuit" || sawRequestSent {
			t.Fatalf("resp=%v err=%v sawRequestSent=%v", resp, err, sawRequestSent)
		}
	})

	t.Run("afterSend modifies response", func(t *testing.T) {
		client.RegisterMockCleanup(t)
		c := client.New()
		c.EventManager().On(client.EventAfterSend, event.Func(func(_ context.Context, ev *event.Event) error {
			ev.SetResult(client.MustResponse(nil, "modified response"))
			return nil
		}))
		client.AddMockResponse(client.MethodGet, "http://foo.test", client.MustResponse(nil, "response text"))
		resp, err := c.Get("http://foo.test", nil)
		if err != nil || resp.StringBody() != "modified response" {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
		client.ClearMockResponses()
	})
}

// Ports: Http/ClientTest::testAddMockResponseSimpleMatch
// Ports: Http/ClientTest::testAddMockResponseMultipleMatches
// Ports: Http/ClientTest::testAddMockResponseMultipleMatchesCustom
// Ports: Http/ClientTest::testAddMockResponseMethodMatchFailure
// Ports: Http/ClientTest::testAddMockResponseGlobMatch
// Ports: Http/ClientTest::testAddMockResponseCustomMatch
func TestClientMockResponses(t *testing.T) {
	t.Run("simple match", func(t *testing.T) {
		defer client.ClearMockResponses()
		stub := client.MustResponse([]string{"HTTP/1.0 200"}, "hello world")
		client.AddMockResponse(client.MethodPost, "http://example.com/path", stub)

		resp, err := client.New().Post("http://example.com/path", nil)
		if err != nil || resp != stub {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
	})

	t.Run("multiple matches cycle", func(t *testing.T) {
		defer client.ClearMockResponses()
		one := client.MustResponse([]string{"HTTP/1.0 200"}, "one")
		two := client.MustResponse([]string{"HTTP/1.0 200"}, "two")
		client.AddMockResponse(client.MethodGet, "http://example.com/info", one)
		client.AddMockResponse(client.MethodGet, "http://example.com/info", two)

		c := client.New()
		r1, _ := c.Get("http://example.com/info", nil)
		r2, _ := c.Get("http://example.com/info", nil)
		r3, _ := c.Get("http://example.com/info", nil)
		if r1 != one || r2 != two || r3 != one {
			t.Fatalf("expected cycle one, two, one; got %q, %q, %q", r1.StringBody(), r2.StringBody(), r3.StringBody())
		}
	})

	t.Run("multiple matches with custom matcher", func(t *testing.T) {
		defer client.ClearMockResponses()
		one := client.MustResponse([]string{"HTTP/1.0 200"}, "one")
		two := client.MustResponse([]string{"HTTP/1.0 200"}, "two")
		client.AddMockResponse(client.MethodGet, "http://example.com/info", one, client.MockOptions{
			Match: func(_ *client.Request, _ map[string]any) bool { return false },
		})
		client.AddMockResponse(client.MethodGet, "http://example.com/info", two)

		c := client.New()
		r1, _ := c.Get("http://example.com/info", nil)
		r2, _ := c.Get("http://example.com/info", nil)
		if r1 != two || r2 != two {
			t.Fatalf("expected two twice")
		}
	})

	t.Run("method mismatch returns MissingResponseError", func(t *testing.T) {
		defer client.ClearMockResponses()
		stub := client.MustResponse([]string{"HTTP/1.0 200"}, "hello world")
		client.AddMockResponse(client.MethodPost, "http://example.com/path", stub)

		_, err := client.New().Get("http://example.com/path", nil)
		var miss *client.MissingResponseError
		if !errors.As(err, &miss) || !strings.Contains(err.Error(), "Unable to find a mock") {
			t.Fatalf("expected MissingResponseError, got %v", err)
		}
	})

	t.Run("glob match", func(t *testing.T) {
		defer client.ClearMockResponses()
		stub := client.MustResponse([]string{"HTTP/1.0 200"}, "hello world")
		client.AddMockResponse(client.MethodPost, "http://example.com/path/*", stub)

		r1, err := client.New().Post("http://example.com/path/more/thing", nil)
		if err != nil || r1 != stub {
			t.Fatalf("r1=%v err=%v", r1, err)
		}
		r2, err := client.New().Post("http://example.com/path/?query=value", nil)
		if err != nil || r2 != stub {
			t.Fatalf("r2=%v err=%v", r2, err)
		}
	})

	t.Run("custom match receives request", func(t *testing.T) {
		defer client.ClearMockResponses()
		stub := client.MustResponse([]string{"HTTP/1.0 200"}, "hello world")
		client.AddMockResponse(client.MethodPost, "http://example.com/path", stub, client.MockOptions{
			Match: func(req *client.Request, _ map[string]any) bool {
				u := req.URI()
				return u.Path == "/path" && u.Hostname() == "example.com"
			},
		})
		resp, err := client.New().Post("http://example.com/path", nil)
		if err != nil || resp != stub {
			t.Fatalf("resp=%v err=%v", resp, err)
		}
	})
}

// Ports: Http/ClientTest::testAddMockResponseCustomNoMatch
// Ports: Http/TestSuite/HttpClientTraitTest::testRequestMethods
func TestClientMockNoMatchAndTrait(t *testing.T) {
	t.Run("custom no match", func(t *testing.T) {
		defer client.ClearMockResponses()
		stub := client.MustResponse([]string{"HTTP/1.0 200"}, "hello world")
		client.AddMockResponse(client.MethodPost, "http://example.com/path", stub, client.MockOptions{
			Match: func(_ *client.Request, _ map[string]any) bool { return false },
		})
		_, err := client.New().Post("http://example.com/path", nil)
		if !errors.Is(err, client.ErrMissingResponse) || !strings.Contains(err.Error(), "Unable to find a mock") {
			t.Fatalf("expected ErrMissingResponse, got %v", err)
		}
	})

	t.Run("HttpClientTrait request methods", func(t *testing.T) {
		client.RegisterMockCleanup(t)
		methods := []struct {
			name string
			mock func(string, *client.Response, ...client.MockOptions)
			call func(*client.Client, string) (*client.Response, error)
		}{
			{"GET", client.MockClientGet, func(c *client.Client, u string) (*client.Response, error) { return c.Get(u, nil) }},
			{"POST", client.MockClientPost, func(c *client.Client, u string) (*client.Response, error) { return c.Post(u, nil) }},
			{"PUT", client.MockClientPut, func(c *client.Client, u string) (*client.Response, error) { return c.Put(u, nil) }},
			{"PATCH", client.MockClientPatch, func(c *client.Client, u string) (*client.Response, error) { return c.Patch(u, nil) }},
			{"DELETE", client.MockClientDelete, func(c *client.Client, u string) (*client.Response, error) { return c.Delete(u, nil) }},
		}
		for _, m := range methods {
			resp := client.NewClientResponse(200, []string{"Content-Type: application/json"}, `{"ok":true}`)
			m.mock("http://example.com", resp)
			got, err := m.call(client.New(), "http://example.com")
			if err != nil || got != resp {
				t.Fatalf("%s: got=%v err=%v", m.name, got, err)
			}
			client.CleanupMockResponses()
		}
	})
}
