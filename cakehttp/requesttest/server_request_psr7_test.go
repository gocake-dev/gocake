package requesttest

import (
	"errors"
	"net/url"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// Ports: Http/ServerRequestTest::testConstructor, Http/ServerRequestTest::testConstructionQueryData, Http/ServerRequestTest::testConstructStringUrlIgnoreServer, Http/ServerRequestTest::testQueryStringAndNamedParams, Http/ServerRequestTest::testUrlInPath, Http/ServerRequestTest::testGetPath
func TestServerRequestConstructionAndPaths(t *testing.T) {
	r0 := mustReq(t, cakehttp.ServerRequestConfig{})
	if r0.GetAttribute("flash") == nil || r0.Flash() == nil || r0.Session() == nil {
		t.Fatal("default flash/session missing")
	}

	rQ := mustReq(t, cakehttp.ServerRequestConfig{
		Query: map[string]any{"one": "param", "two": "banana"},
		URL:   "some/path",
	})
	if rQ.GetQuery("one") != "param" || rQ.RequestTarget() != "/some/path" {
		t.Fatalf("ConstructionQueryData failed: %v %q", rQ.GetQuery("one"), rQ.RequestTarget())
	}

	rIgn := mustReq(t, cakehttp.ServerRequestConfig{
		URL:         "/articles/view/1",
		Environment: map[string]any{"REQUEST_URI": "/some/other/path"},
	})
	if rIgn.Path() != "/articles/view/1" {
		t.Fatalf("ConstructStringUrlIgnoreServer = %q", rIgn.Path())
	}

	rQS := mustReq(t, cakehttp.ServerRequestConfig{URL: "/posts/index/page:1?one=1&two=2"})
	if rQS.GetQuery("one") != "1" || rQS.GetQuery("two") != "2" || rQS.Path() != "/posts/index/page:1" {
		t.Fatalf("QueryStringAndNamedParams failed: path=%q q=%v", rQS.Path(), rQS.QueryParams())
	}

	rURLInPath := mustReq(t, cakehttp.ServerRequestConfig{URL: "/posts/go/http://example.com"})
	if rURLInPath.Path() != "/posts/go/http://example.com" {
		t.Fatalf("UrlInPath = %q", rURLInPath.Path())
	}

	rTarget := mustReq(t, cakehttp.ServerRequestConfig{URL: "/articles/view/1?a=1"}).WithRequestTarget("/custom/path?x=2")
	if rTarget.Path() != "/custom/path" {
		t.Fatalf("GetPath with requestTarget = %q", rTarget.Path())
	}
}

// Ports: Http/ServerRequestTest::testPostParsing, Http/ServerRequestTest::testFilesObject, Http/ServerRequestTest::testFilesWithEmptyList, Http/ServerRequestTest::testWithUploadedFiles, Http/ServerRequestTest::testGetUploadedFile, Http/ServerRequestTest::testWithUploadedFilesInvalidFile
func TestServerRequestPostAndFiles(t *testing.T) {
	rPost := mustReq(t, cakehttp.ServerRequestConfig{
		Post: map[string]any{"title": "Hello", "nested": map[string]any{"k": "v"}},
	})
	if rPost.Data("title") != "Hello" || rPost.Data("nested.k") != "v" {
		t.Fatalf("PostParsing failed")
	}

	uf := cakehttp.NewUploadedFile(cakehttp.NewStream("abc"), 3, cakehttp.UploadErrOK, "a.txt", "text/plain")
	rFiles := mustReq(t, cakehttp.ServerRequestConfig{
		Files: map[string]any{"avatar": uf},
	})
	if rFiles.UploadedFile("avatar") != uf {
		t.Fatal("FilesObject failed")
	}

	rEmpty := mustReq(t, cakehttp.ServerRequestConfig{Files: map[string]any{}})
	if len(rEmpty.UploadedFiles()) != 0 {
		t.Fatal("FilesWithEmptyList failed")
	}

	rWith, err := rEmpty.WithUploadedFiles(map[string]any{
		"single": uf,
		"nested": map[string]any{"doc": uf},
	})
	if err != nil || rWith.UploadedFile("single") != uf || rWith.UploadedFile("nested.doc") != uf || rWith.UploadedFile("missing") != nil {
		t.Fatalf("WithUploadedFiles/UploadedFile failed: %v", err)
	}

	if _, err := rEmpty.WithUploadedFiles(map[string]any{"bad": "not-a-file"}); !errors.Is(err, cakehttp.ErrInvalidUploadedFile) {
		t.Fatalf("expected ErrInvalidUploadedFile, got %v", err)
	}
}

// Ports: Http/ServerRequestTest::testWithUploadedFilesInvalidFileNested, Http/ServerRequestTest::testGetMethod, Http/ServerRequestTest::testWithMethod, Http/ServerRequestTest::testWithMethodInvalid, Http/ServerRequestTest::testGetProtocolVersion, Http/ServerRequestTest::testWithProtocolVersion
func TestServerRequestMethodAndProtocol(t *testing.T) {
	r0 := mustReq(t, cakehttp.ServerRequestConfig{})
	if _, err := r0.WithUploadedFiles(map[string]any{"nested": map[string]any{"bad": 123}}); !errors.Is(err, cakehttp.ErrInvalidUploadedFile) {
		t.Fatalf("expected ErrInvalidUploadedFile nested, got %v", err)
	}

	rDel := mustReq(t, cakehttp.ServerRequestConfig{Environment: map[string]any{"REQUEST_METHOD": "delete"}})
	if rDel.OriginalMethod() != "delete" || rDel.Method() != "DELETE" {
		t.Fatalf("GetMethod = %q / %q", rDel.Method(), rDel.OriginalMethod())
	}
	rPut, err := rDel.WithValidatedMethod("put")
	if err != nil || rPut == rDel || rDel.Method() != "DELETE" || rPut.Method() != "PUT" {
		t.Fatalf("WithMethod failed: %v", err)
	}
	if _, err := rDel.WithValidatedMethod("no good"); !errors.Is(err, cakehttp.ErrInvalidMethod) {
		t.Fatalf("expected ErrInvalidMethod, got %v", err)
	}

	if r0.ProtocolVersion() != "1.1" {
		t.Fatalf("default protocol = %q", r0.ProtocolVersion())
	}
	r10 := mustReq(t, cakehttp.ServerRequestConfig{Environment: map[string]any{"SERVER_PROTOCOL": "HTTP/1.0"}})
	if r10.ProtocolVersion() != "1.0" {
		t.Fatalf("SERVER_PROTOCOL = %q", r10.ProtocolVersion())
	}
	for _, v := range []string{"1.0", "1.1", "2", "3"} {
		nv, err := r0.WithProtocolVersion(v)
		if err != nil || nv == r0 || r0.ProtocolVersion() != "1.1" || nv.ProtocolVersion() != v {
			t.Fatalf("WithProtocolVersion(%q) failed: %v", v, err)
		}
	}
}

// Ports: Http/ServerRequestTest::testWithProtocolVersionInvalid, Http/ServerRequestTest::testHeader, Http/ServerRequestTest::testGetHeaders, Http/ServerRequestTest::testHasHeader, Http/ServerRequestTest::testGetHeader, Http/ServerRequestTest::testGetHeaderLine
func TestServerRequestHeaderReaders(t *testing.T) {
	r0 := mustReq(t, cakehttp.ServerRequestConfig{})
	if _, err := r0.WithProtocolVersion("no good"); !errors.Is(err, cakehttp.ErrInvalidProtocolVersion) {
		t.Fatalf("expected ErrInvalidProtocolVersion, got %v", err)
	}

	r := mustReq(t, cakehttp.ServerRequestConfig{
		Environment: map[string]any{
			"HTTP_CONTENT_TYPE": "application/json",
			"HTTP_X_CUSTOM":     "val1",
			"HTTP_HOST":         "example.com",
		},
	})
	if !r.HasHeader("X-Custom") || !r.HasHeader("x-custom") || r.HasHeader("X-Missing") {
		t.Fatal("HasHeader failed")
	}
	if !reflect.DeepEqual(r.Header("x-custom"), []string{"val1"}) || len(r.Header("x-missing")) != 0 {
		t.Fatalf("Header() = %#v", r.Header("x-custom"))
	}
	if r.HeaderLine("X-Custom") != "val1" || r.HeaderLine("X-Missing") != "" {
		t.Fatalf("HeaderLine = %q", r.HeaderLine("X-Custom"))
	}
	if r.Headers().Get("X-Custom") != "val1" {
		t.Fatalf("Headers() = %#v", r.Headers())
	}
}

// Ports: Http/ServerRequestTest::testWithHeader, Http/ServerRequestTest::testWithAddedHeader, Http/ServerRequestTest::testWithoutHeader, Http/ServerRequestTest::testContentType, Http/ServerRequestTest::testGetSession, Http/ServerRequestTest::testGetFlash
func TestServerRequestHeaderMutatorsAndServices(t *testing.T) {
	r := mustReq(t, cakehttp.ServerRequestConfig{})
	r1 := r.WithHeader("X-Test", "one")
	if r1 == r || r.HasHeader("X-Test") || r1.HeaderLine("X-Test") != "one" {
		t.Fatal("WithHeader failed")
	}
	r2 := r1.WithAddedHeader("X-Test", "two")
	if r2 == r1 || r1.HeaderLine("X-Test") != "one" || r2.HeaderLine("X-Test") != "one, two" {
		t.Fatalf("WithAddedHeader failed: %q", r2.HeaderLine("X-Test"))
	}
	r3 := r2.WithoutHeader("X-Test")
	if r3 == r2 || !r2.HasHeader("X-Test") || r3.HasHeader("X-Test") {
		t.Fatal("WithoutHeader failed")
	}

	rCT := r.WithEnv("CONTENT_TYPE", "application/json")
	if rCT.ContentType() != "application/json" {
		t.Fatalf("ContentType = %q", rCT.ContentType())
	}
	if r.Session() == nil || r.Flash() == nil {
		t.Fatal("Session/Flash nil")
	}
}

// Ports: Http/ServerRequestTest::testGetQuery, Http/ServerRequestTest::testGetQueryParams, Http/ServerRequestTest::testWithQueryParams, Http/ServerRequestTest::testGetFilteredQueryParams, Http/ServerRequestTest::testReadingParams, Http/ServerRequestTest::testGetParam
func TestServerRequestQueryAndParams(t *testing.T) {
	r := mustReq(t, cakehttp.ServerRequestConfig{
		Query: map[string]any{"a": "1", "b": "2", "nested": map[string]any{"x": "9"}},
	})
	if r.GetQuery("a") != "1" || r.GetQuery("nested.x") != "9" || r.GetQuery("missing", "def") != "def" {
		t.Fatal("GetQuery failed")
	}
	if len(r.QueryParams()) != 3 {
		t.Fatalf("QueryParams = %#v", r.QueryParams())
	}
	r2 := r.WithQueryParams(map[string]any{"k": "v"})
	if r2 == r || r.GetQuery("k") != nil || r2.GetQuery("k") != "v" {
		t.Fatal("WithQueryParams failed")
	}

	only, err := r.FilteredQueryParams([]string{"a"}, nil)
	if err != nil || !reflect.DeepEqual(only, map[string]any{"a": "1"}) {
		t.Fatalf("FilteredQueryParams only = %#v %v", only, err)
	}
	excl, err := r.FilteredQueryParams(nil, []string{"a", "nested"})
	if err != nil || !reflect.DeepEqual(excl, map[string]any{"b": "2"}) {
		t.Fatalf("FilteredQueryParams exclude = %#v %v", excl, err)
	}
	if _, err := r.FilteredQueryParams([]string{"a"}, []string{"b"}); !errors.Is(err, cakehttp.ErrInvalidFilterArgs) {
		t.Fatalf("expected ErrInvalidFilterArgs, got %v", err)
	}

	rP := mustReq(t, cakehttp.ServerRequestConfig{
		Params: map[string]any{"controller": "Articles", "action": "view", "pass": []any{"1"}},
	})
	if rP.Param("controller") != "Articles" || rP.Param("action") != "view" {
		t.Fatalf("Param read failed")
	}
}

// Ports: Http/ServerRequestTest::testGetParamDefault, Http/ServerRequestTest::testParamWriting, Http/ServerRequestTest::testWithParam, Http/ServerRequestTest::testDataWritingFalsey, Http/ServerRequestTest::testWithData, Http/ServerRequestTest::testWithDataFalseyValues
func TestServerRequestParamAndDataWriting(t *testing.T) {
	r := mustReq(t, cakehttp.ServerRequestConfig{})
	if r.Param("nope", "fallback") != "fallback" {
		t.Fatal("Param default failed")
	}
	rp := r.WithParam("controller", "Posts").WithParam("paging.Posts.page", 2)
	if rp == r || r.Param("controller") != nil || rp.Param("controller") != "Posts" || rp.Param("paging.Posts.page") != 2 {
		t.Fatalf("WithParam failed")
	}

	rData := mustReq(t, cakehttp.ServerRequestConfig{
		Post: map[string]any{"Model": map[string]any{"field": "value"}},
	})
	rd2 := rData.WithData("Model.new_value", "new value")
	if rd2 == rData || rData.Data("Model.new_value") != nil || rd2.Data("Model.new_value") != "new value" || rd2.Data("Model.field") != "value" {
		t.Fatalf("WithData nested failed")
	}

	rFalsey := mustReq(t, cakehttp.ServerRequestConfig{}).
		WithData("false", false).
		WithData("null", nil).
		WithData("empty_string", "").
		WithData("zero", 0).
		WithData("zero_string", "0")
	want := map[string]any{"false": false, "null": nil, "empty_string": "", "zero": 0, "zero_string": "0"}
	if !reflect.DeepEqual(rFalsey.ParsedBody(), want) {
		t.Fatalf("falsey data = %#v", rFalsey.ParsedBody())
	}
}

// Ports: Http/ServerRequestTest::testWithDataMissingIntermediaryKeys, Http/ServerRequestTest::testGetBody, Http/ServerRequestTest::testWithBody, Http/ServerRequestTest::testGetUri, Http/ServerRequestTest::testWithUri, Http/ServerRequestTest::testWithUriPreserveHost
func TestServerRequestBodyURIAndIntermediaryData(t *testing.T) {
	rData := mustReq(t, cakehttp.ServerRequestConfig{
		Post: map[string]any{"Model": map[string]any{"field": "value"}},
	})
	rd := rData.WithData("Model.field.new_value", "new value")
	if rd.Data("Model.field.new_value") != "new value" {
		t.Fatalf("MissingIntermediaryKeys failed: %#v", rd.ParsedBody())
	}

	rBody := mustReq(t, cakehttp.ServerRequestConfig{Input: "hello"})
	if rBody.Body().String() != "hello" {
		t.Fatalf("Body() = %q", rBody.Body().String())
	}
	rBody2 := rBody.WithBody(cakehttp.NewStream("world"))
	if rBody2 == rBody || rBody.Body().String() != "hello" || rBody2.Body().String() != "world" {
		t.Fatal("WithBody failed")
	}

	u1, _ := url.Parse("https://cakephp.org:8443/docs")
	rU := rBody.WithHeader("Host", "original.test").WithURI(u1)
	if rU.URI().String() != "https://cakephp.org:8443/docs" || rU.Host() != "cakephp.org:8443" {
		t.Fatalf("WithURI failed: uri=%v host=%q", rU.URI(), rU.Host())
	}
	rPreserve := rBody.WithHeader("Host", "original.test").WithURI(u1, true)
	if rPreserve.Host() != "original.test" {
		t.Fatalf("WithURI preserveHost = %q", rPreserve.Host())
	}
}

// Ports: Http/ServerRequestTest::testWithUriPreserveHostNoHostHeader, Http/ServerRequestTest::testGetCookie, Http/ServerRequestTest::testGetCookieCollection, Http/ServerRequestTest::testWithCookieCollection, Http/ServerRequestTest::testWithCookieParams, Http/ServerRequestTest::testWithRequestTarget
func TestServerRequestCookiesAndTarget(t *testing.T) {
	u1, _ := url.Parse("https://cakephp.org/docs")
	rNoHost := mustReq(t, cakehttp.ServerRequestConfig{}).WithoutHeader("Host").WithURI(u1, true)
	if rNoHost.Host() != "cakephp.org" {
		t.Fatalf("WithURI preserveHost no host = %q", rNoHost.Host())
	}

	rC := mustReq(t, cakehttp.ServerRequestConfig{Cookies: map[string]string{"theme": "dark"}})
	if rC.GetCookie("theme") != "dark" || rC.GetCookie("missing", "light") != "light" {
		t.Fatal("GetCookie failed")
	}
	cc := rC.CookieCollection()
	if !cc.Has("theme") || cc.Lookup("theme").Value() != "dark" {
		t.Fatal("CookieCollection failed")
	}
	cNew, _ := cakehttp.NewCookie("lang", "en")
	rCC := rC.WithCookieCollection(cakehttp.NewCookieCollection(cNew))
	if rCC.GetCookie("lang") != "en" || rCC.GetCookie("theme") != "" {
		t.Fatal("WithCookieCollection failed")
	}
	rCP := rC.WithCookies(map[string]string{"a": "b"})
	if rCP.GetCookie("a") != "b" {
		t.Fatal("WithCookies failed")
	}

	rT := mustReq(t, cakehttp.ServerRequestConfig{
		URL:  "/articles/view/1?comments=1&open=0",
		Base: "/basedir",
	})
	if rT.RequestTarget() != "/articles/view/1?comments=1&open=0" {
		t.Fatalf("RequestTarget = %q", rT.RequestTarget())
	}
	rT2 := rT.WithRequestTarget("/articles/view/3")
	if rT2 == rT || rT.RequestTarget() != "/articles/view/1?comments=1&open=0" || rT2.RequestTarget() != "/articles/view/3" {
		t.Fatal("WithRequestTarget failed")
	}
}

// Ports: Http/ServerRequestTest::testWithAttribute, Http/ServerRequestTest::testWithAttributeSession, Http/ServerRequestTest::testGetAttributes, Http/ServerRequestTest::testWithoutAttribute, Http/ServerRequestTest::testWithoutAttributesDenyEmulatedProperties
func TestServerRequestAttributes(t *testing.T) {
	r := mustReq(t, cakehttp.ServerRequestConfig{})
	if r.GetAttribute("key") != nil || r.GetAttribute("key", "default") != "default" {
		t.Fatal("GetAttribute default failed")
	}
	r1 := r.WithAttribute("key", "value")
	if r1 == r || r.GetAttribute("key") != nil || r1.GetAttribute("key") != "value" {
		t.Fatal("WithAttribute failed")
	}

	// testWithAttributeSession
	r.Session().Write("attrKey", "session-value")
	newSess := cakehttp.NewSession(r.Context(), cakehttp.SessionConfig{}, "")
	rSess := r.WithAttribute("session", newSess)
	if r.Session().Read("attrKey") != "session-value" || rSess.Session() != newSess || rSess.Session().Read("attrKey") != nil {
		t.Fatal("WithAttribute(session) failed")
	}

	// testGetAttributes
	rAttrs := r.WithAttribute("key", "value").WithAttribute("nully", nil).WithAttribute("falsey", false)
	attrs := rAttrs.Attributes()
	if attrs["key"] != "value" || attrs["falsey"] != false || attrs["here"] != "/" {
		t.Fatalf("Attributes() = %#v", attrs)
	}
	if _, ok := attrs["params"]; !ok {
		t.Fatal("expected params in Attributes()")
	}

	// testWithoutAttribute
	rRem := r1.WithoutAttribute("key")
	if rRem.GetAttribute("key") != nil {
		t.Fatal("WithoutAttribute failed")
	}

	// testWithoutAttributesDenyEmulatedProperties
	for _, prop := range []string{"session", "flash", "webroot", "base", "params", "here"} {
		if _, err := r.WithoutAttributeStrict(prop); !errors.Is(err, cakehttp.ErrEmulatedAttribute) {
			t.Fatalf("expected ErrEmulatedAttribute for %q, got %v", prop, err)
		}
	}
}

// Ports: Http/ServerRequestTest::testWithEnv, Http/ServerRequestTest::testGetEnv, Http/ServerRequestTest::testGetEnvWithArrayValues
func TestServerRequestEnv(t *testing.T) {
	r := mustReq(t, cakehttp.ServerRequestConfig{Environment: map[string]any{"TEST": "ing"}})
	if _, ok := r.Env("Foo"); ok {
		t.Fatal("expected Foo absent")
	}
	if r.EnvOr("Foo", "Bar") != "Bar" || r.EnvOr("test", "") != "ing" {
		t.Fatal("EnvOr failed")
	}
	r2 := r.WithEnv("HTTP_HOST", "cakephp.org")
	if r2 == r || r2.EnvOr("HTTP_HOST", "") != "cakephp.org" {
		t.Fatal("WithEnv failed")
	}

	rArr := mustReq(t, cakehttp.ServerRequestConfig{}).
		WithAddedHeader("X-Forwarded-For", "1.1.1.1").
		WithAddedHeader("X-Forwarded-For", "2.2.2.2")
	if got := rArr.EnvOr("HTTP_X_FORWARDED_FOR", ""); got != "1.1.1.1, 2.2.2.2" {
		t.Fatalf("Env array values = %q", got)
	}
}
