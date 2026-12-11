package client_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp/client"
)

// Ports: Http/Client/RequestTest::testConstructorStringData
// Ports: Http/Client/RequestTest::testConstructorStripNewlines
// Ports: Http/Client/RequestTest::testConstructorRejectInvalidKey
// Ports: Http/Client/RequestTest::testMethods
// Ports: Http/Client/RequestTest::testDefaultHeaders
func TestRequestConstructionAndHeaders(t *testing.T) {
	t.Run("constructor string data", func(t *testing.T) {
		headers := map[string]string{
			"Content-Type":  "application/json",
			"Authorization": "Bearer valid-token",
		}
		encoded, _ := json.Marshal(map[string]string{"a": "b", "c": "d"})
		req, err := client.NewRequest("http://example.com", "POST", headers, string(encoded))
		if err != nil {
			t.Fatal(err)
		}
		if req.URIString() != "http://example.com" {
			t.Fatalf("got uri %q", req.URIString())
		}
		if req.Method() != "POST" {
			t.Fatalf("got method %q", req.Method())
		}
		if req.HeaderLine("Content-Type") != "application/json" {
			t.Fatalf("got content-type %q", req.HeaderLine("Content-Type"))
		}
		if req.StringBody() != string(encoded) {
			t.Fatalf("got body %q", req.StringBody())
		}
	})

	t.Run("strip newlines from header values", func(t *testing.T) {
		cases := []struct {
			in, want string
		}{
			{"one\ntwo\n", "onetwo"},
			{"one\rtwo\r", "onetwo"},
			{"one\r\ntwo\r\n", "onetwo"},
			{"one\r two\r\n three", "one two three"},
		}
		for _, tc := range cases {
			req, err := client.NewRequest("http://example.com", "POST", map[string]string{
				"Content-Type": "application/json",
				"X-inject":     tc.in,
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := req.HeaderLine("X-inject"); got != tc.want {
				t.Fatalf("for %q got %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("reject invalid header keys", func(t *testing.T) {
		badKeys := []string{"part-\ntwo", "part-\rtwo", "part-\r\ntwo", "part-\ttwo", "part two"}
		for _, key := range badKeys {
			_, err := client.NewRequest("http://example.com", "POST", map[string]string{
				"Content-Type": "application/json",
				key:            "value",
			}, nil)
			if !errors.Is(err, client.ErrInvalidHeader) {
				t.Fatalf("key %q: expected ErrInvalidHeader, got %v", key, err)
			}
			if !strings.Contains(err.Error(), key+"` is not a valid header key") {
				t.Fatalf("key %q: unexpected error %q", key, err.Error())
			}
		}
	})

	t.Run("methods with JSON data", func(t *testing.T) {
		headers := map[string]string{
			"Content-Type":  "application/json",
			"Authorization": "Bearer valid-token",
		}
		data := map[string]string{"a": "b", "c": "d"}
		wantJSON, _ := json.Marshal(data)
		for _, method := range []string{client.MethodPost, client.MethodGet, client.MethodPut, client.MethodDelete} {
			req, err := client.NewRequest("http://example.com", method, headers, data)
			if err != nil {
				t.Fatal(err)
			}
			if req.Method() != method {
				t.Fatalf("got method %q, want %q", req.Method(), method)
			}
			if req.HeaderLine("Content-Type") != "application/json" {
				t.Fatalf("got content-type %q", req.HeaderLine("Content-Type"))
			}
			if req.StringBody() != string(wantJSON) {
				t.Fatalf("got body %q, want %q", req.StringBody(), string(wantJSON))
			}
		}
	})

	t.Run("default headers", func(t *testing.T) {
		req, err := client.NewRequest("", "", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if req.HeaderLine("User-Agent") != "CakePHP" {
			t.Fatalf("got User-Agent %q", req.HeaderLine("User-Agent"))
		}
		if req.HeaderLine("Connection") != "close" {
			t.Fatalf("got Connection %q", req.HeaderLine("Connection"))
		}
	})
}

// Ports: Http/Client/RequestTest::testConstructorArrayData
// Ports: Http/Client/RequestTest::testConstructorArrayNestedData
// Ports: Http/Client/RequestTest::testBody
// Ports: Http/Client/RequestTest::testBodyArray
// Ports: Http/Client/RequestTest::testBodyInteroperability
func TestRequestBodies(t *testing.T) {
	t.Run("array data form and xml", func(t *testing.T) {
		req, err := client.NewRequest("http://example.com", "POST", map[string]string{
			"Authorization": "Bearer valid-token",
		}, map[string]any{"a": "b", "c": "d"})
		if err != nil {
			t.Fatal(err)
		}
		if req.HeaderLine("Content-Type") != "application/x-www-form-urlencoded" {
			t.Fatalf("got %q", req.HeaderLine("Content-Type"))
		}
		if req.StringBody() != "a=b&c=d" {
			t.Fatalf("got %q", req.StringBody())
		}

		xmlReq, err := client.NewRequest("http://example.com", "POST", map[string]string{
			"Content-Type": "application/xml",
		}, map[string]any{"tag": "value"})
		if err != nil {
			t.Fatal(err)
		}
		if xmlReq.HeaderLine("Content-Type") != "application/xml" {
			t.Fatalf("got %q", xmlReq.HeaderLine("Content-Type"))
		}
		if !strings.Contains(xmlReq.StringBody(), "<tag>value</tag>") {
			t.Fatalf("expected XML body containing <tag>value</tag>, got %q", xmlReq.StringBody())
		}
	})

	t.Run("nested array data", func(t *testing.T) {
		req, err := client.NewRequest("http://example.com", "POST", map[string]string{
			"Authorization": "Bearer valid-token",
		}, map[string]any{"a": "b", "c": []string{"foo", "bar"}})
		if err != nil {
			t.Fatal(err)
		}
		if req.HeaderLine("Content-Type") != "application/x-www-form-urlencoded" {
			t.Fatalf("got %q", req.HeaderLine("Content-Type"))
		}
		if req.StringBody() != "a=b&c%5B0%5D=foo&c%5B1%5D=bar" {
			t.Fatalf("got %q", req.StringBody())
		}
	})

	t.Run("body string", func(t *testing.T) {
		data := `{"json":"data"}`
		req := client.MustRequest("", client.MethodGet, nil, data)
		if req.StringBody() != data {
			t.Fatalf("got %q", req.StringBody())
		}
	})

	t.Run("body array", func(t *testing.T) {
		data := map[string]any{
			"a": "b",
			"c": "d",
			"e": []string{"f", "g"},
		}
		req := client.MustRequest("", client.MethodGet, nil, data)
		if req.HeaderLine("content-type") != "application/x-www-form-urlencoded" {
			t.Fatalf("got %q", req.HeaderLine("content-type"))
		}
		if req.StringBody() != "a=b&c=d&e%5B0%5D=f&e%5B1%5D=g" {
			t.Fatalf("got %q", req.StringBody())
		}
	})

	t.Run("body interoperability", func(t *testing.T) {
		empty := client.MustRequest("", "", nil, nil)
		if empty.Body().String() != "" {
			t.Fatalf("expected empty body, got %q", empty.Body().String())
		}
		data := `{"json":"data"}`
		req := client.MustRequest("", client.MethodGet, nil, data)
		if req.Body().String() != data {
			t.Fatalf("got %q", req.Body().String())
		}
	})
}

// Ports: Http/Client/ResponseTest::testGetReasonPhraseWithoutStatusLine
// Ports: Http/Client/ResponseTest::testHeaderParsingPsr7
// Ports: Http/Client/ResponseTest::testHeaderParsing
// Ports: Http/Client/ResponseTest::testGetStatusCode
// Ports: Http/Client/ResponseTest::testGetEncoding
func TestResponseHeadersAndStatus(t *testing.T) {
	t.Run("reason phrase without status line", func(t *testing.T) {
		resp := client.MustResponse(nil, "Okay body.")
		if resp.ReasonPhrase() != "" {
			t.Fatalf("got %q, want empty", resp.ReasonPhrase())
		}
	})

	t.Run("header parsing psr7", func(t *testing.T) {
		headers := []string{
			"HTTP/1.0 200 OK",
			`Content-Type : text/html;charset="UTF-8"`,
			"date: Tue, 25 Dec 2012 04:43:47 GMT",
		}
		resp := client.MustResponse(headers, "winner!")
		if resp.ProtocolVersion() != "1.0" || resp.StatusCode() != 200 || resp.ReasonPhrase() != "OK" {
			t.Fatalf("status=%d proto=%s reason=%s", resp.StatusCode(), resp.ProtocolVersion(), resp.ReasonPhrase())
		}
		if resp.HeaderLine("content-type") != `text/html;charset="UTF-8"` {
			t.Fatalf("got %q", resp.HeaderLine("content-type"))
		}
		if resp.HeaderLine("Date") != "Tue, 25 Dec 2012 04:43:47 GMT" {
			t.Fatalf("got %q", resp.HeaderLine("Date"))
		}
		if resp.Body().String() != "winner!" {
			t.Fatalf("got %q", resp.Body().String())
		}
	})

	t.Run("header parsing without reason", func(t *testing.T) {
		resp := client.MustResponse([]string{"HTTP/1.0 200"}, "ok")
		if resp.ProtocolVersion() != "1.0" || resp.StatusCode() != 200 {
			t.Fatalf("proto=%s code=%d", resp.ProtocolVersion(), resp.StatusCode())
		}
	})

	t.Run("status code", func(t *testing.T) {
		resp := client.MustResponse([]string{"HTTP/1.0 404 Not Found", "Content-Type: text/html"}, "")
		if resp.StatusCode() != 404 {
			t.Fatalf("got %d, want 404", resp.StatusCode())
		}
	})

	t.Run("encoding", func(t *testing.T) {
		cases := []struct {
			headers []string
			want    string
		}{
			{[]string{"HTTP/1.0 200 Ok"}, ""},
			{[]string{"HTTP/1.0 200 Ok", "Content-Type: text/html"}, ""},
			{[]string{"HTTP/1.0 200 Ok", `Content-Type: text/html; charset="UTF-8"`}, "UTF-8"},
			{[]string{"HTTP/1.0 200 Ok", `Content-Type: text/html; charset='ISO-8859-1'`}, "ISO-8859-1"},
		}
		for _, tc := range cases {
			resp := client.MustResponse(tc.headers, "")
			if got := resp.Encoding(); got != tc.want {
				t.Fatalf("headers %v: got %q, want %q", tc.headers, got, tc.want)
			}
		}
	})
}

// Ports: Http/Client/ResponseTest::testIsOk
// Ports: Http/Client/ResponseTest::testIsSuccess
// Ports: Http/Client/ResponseTest::testIsRedirect
func TestResponsePredicates(t *testing.T) {
	okCases := []struct {
		status  string
		ok      bool
		success bool
	}{
		{"HTTP/1.1 200 OK", true, true},
		{"HTTP/1.1 201 Created", true, true},
		{"HTTP/1.1 202 Accepted", true, true},
		{"HTTP/1.1 203 Non-Authoritative Information", true, true},
		{"HTTP/1.1 204 No Content", true, true},
		{"HTTP/1.1 301 Moved Permanently", true, false},
		{"HTTP/1.0 404 Not Found", false, false},
	}
	for _, tc := range okCases {
		resp := client.MustResponse([]string{tc.status, "Content-Type: text/html"}, "")
		if resp.IsOk() != tc.ok {
			t.Fatalf("%s: IsOk=%v want %v", tc.status, resp.IsOk(), tc.ok)
		}
		if resp.IsSuccess() != tc.success {
			t.Fatalf("%s: IsSuccess=%v want %v", tc.status, resp.IsSuccess(), tc.success)
		}
	}

	if client.MustResponse([]string{"HTTP/1.1 200 OK"}, "ok").IsRedirect() {
		t.Fatal("200 should not be redirect")
	}
	if !client.MustResponse([]string{"HTTP/1.1 301 Moved Permanently", "Location: /"}, "").IsRedirect() {
		t.Fatal("301 with Location should be redirect")
	}
	if client.MustResponse([]string{"HTTP/1.0 404 Not Found"}, "").IsRedirect() {
		t.Fatal("404 should not be redirect")
	}
}

// Ports: Http/Client/ResponseTest::testBodyJson
// Ports: Http/Client/ResponseTest::testBodyJsonPsr7
// Ports: Http/Client/ResponseTest::testBodyXml
// Ports: Http/Client/ResponseTest::testGetCookies
// Ports: Http/Client/ResponseTest::testGetCookieCollection
// Ports: Http/Client/ResponseTest::testAutoDecodeGzipBody
func TestResponseBodiesAndCookies(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		resp := client.MustResponse(nil, `{"property":"value"}`)
		m, ok := resp.JSON().(map[string]any)
		if !ok || m["property"] != "value" {
			t.Fatalf("unexpected json %#v", resp.JSON())
		}
		if client.MustResponse(nil, "").JSON() != nil {
			t.Fatal("empty body should decode to nil")
		}
		arr, ok := client.MustResponse(nil, "[]").JSON().([]any)
		if !ok || len(arr) != 0 {
			t.Fatal("empty json array should decode to []any{}")
		}
		if client.MustResponse(nil, "null").JSON() != nil {
			t.Fatal("null should decode to nil")
		}
		if b, ok := client.MustResponse(nil, "false").JSON().(bool); !ok || b {
			t.Fatal("false should decode to false")
		}
		if s, ok := client.MustResponse(nil, `""`).JSON().(string); !ok || s != "" {
			t.Fatal("empty json string should decode to empty string")
		}
	})

	t.Run("json written to stream", func(t *testing.T) {
		resp := client.MustResponse(nil, "")
		_, _ = resp.Body().Write([]byte(`{"property":"value"}`))
		m, ok := resp.JSON().(map[string]any)
		if !ok || m["property"] != "value" {
			t.Fatalf("got %#v", resp.JSON())
		}
	})

	t.Run("xml", func(t *testing.T) {
		xmlStr := "<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<root>\n\t<test>Test</test>\n</root>"
		doc := client.MustResponse(nil, xmlStr).XML()
		if doc == nil {
			t.Fatal("expected parsed XML document")
		}
		root := doc.Root()
		if root == nil {
			t.Fatal("expected root element")
		}
		child := root.Child("test")
		if child == nil || child.Text() != "Test" {
			t.Fatalf("unexpected xml child %#v", child)
		}
		if client.MustResponse(nil, "").XML() != nil {
			t.Fatal("empty body should return nil xml")
		}
	})

	t.Run("cookies and cookie collection", func(t *testing.T) {
		headers := []string{
			"HTTP/1.0 200 Ok",
			"Set-Cookie: test=value",
			"Set-Cookie: session=123abc",
			"Set-Cookie: expiring=soon; Expires=Wed, 09-Jun-2021 10:18:14 GMT; Path=/; HttpOnly; Secure;",
		}
		resp := client.MustResponse(headers, "")

		if _, ok := resp.Cookie("undef"); ok {
			t.Fatal("undef should not exist")
		}
		if v, ok := resp.Cookie("test"); !ok || v != "value" {
			t.Fatalf("test cookie: %q %v", v, ok)
		}
		if v, ok := resp.Cookie("expiring"); !ok || v != "soon" {
			t.Fatalf("expiring cookie: %q %v", v, ok)
		}

		data := resp.CookieData("expiring")
		wantExp, _ := time.Parse(time.RFC1123, "Wed, 09 Jun 2021 10:18:14 GMT")
		if data["value"] != "soon" || data["httponly"] != true || data["secure"] != true ||
			data["path"] != "/" || data["expires"] != wantExp.Unix() {
			t.Fatalf("unexpected cookie data: %#v", data)
		}

		all := resp.Cookies()
		if len(all) != 3 {
			t.Fatalf("got %d cookies, want 3", len(all))
		}

		cc := resp.CookieCollection()
		if !cc.Has("test") || !cc.Has("session") || !cc.Has("expiring") {
			t.Fatal("missing cookie in collection")
		}
		sess, err := cc.Get("session")
		if err != nil || sess.ScalarValue() != "123abc" {
			t.Fatalf("session=%v err=%v", sess, err)
		}
	})

	t.Run("auto decode gzip body", func(t *testing.T) {
		raw, err := base64.StdEncoding.DecodeString("H4sIAAAAAAAAA/NIzcnJVyjPL8pJUQQAlRmFGwwAAAA=")
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.NewResponse([]string{
			"HTTP/1.0 200 OK",
			"Content-Encoding: gzip",
			"Content-Length: 32",
			"Content-Type: text/html; charset=UTF-8",
		}, string(raw))
		if err != nil {
			t.Fatal(err)
		}
		if got := resp.Body().Contents(); got != "Hello world!" {
			t.Fatalf("got %q, want Hello world!", got)
		}
	})
}
