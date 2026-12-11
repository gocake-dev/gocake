package responsetest

import (
	"io"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

func boolPtr(b bool) *bool { return &b }

// Ports: Http/CorsBuilderTest::testAllowOriginNoOrigin, Http/CorsBuilderTest::testAllowOrigin, Http/CorsBuilderTest::testAllowOriginSsl, Http/CorsBuilderTest::testAllowMethods, Http/CorsBuilderTest::testAllowCredentials
func TestCorsBuilderOriginsAndMethods(t *testing.T) {
	resp := cakehttp.NewResponse()

	// testAllowOriginNoOrigin
	b := cakehttp.NewCorsBuilder(resp, "", false)
	if b.AllowOrigin("*.example.com", "*.foo.com") != b || b.Build().HasHeader("Access-Control-Allow-Origin") {
		t.Fatal("empty origin should not set header")
	}

	// testAllowOrigin
	b = cakehttp.NewCorsBuilder(resp, "http://www.example.com", false)
	if b.AllowOrigin("*").Build().GetHeaderLine("Access-Control-Allow-Origin") != "*" {
		t.Fatal("wildcard origin failed")
	}
	b = cakehttp.NewCorsBuilder(resp, "http://www.example.com", false)
	if b.AllowOrigin("*.example.com", "*.foo.com").Build().GetHeaderLine("Access-Control-Allow-Origin") != "http://www.example.com" {
		t.Fatal("subdomain wildcard failed")
	}
	b = cakehttp.NewCorsBuilder(resp, "http://www.example.com", false)
	if b.AllowOrigin("*.example.com").Build().GetHeaderLine("Access-Control-Allow-Origin") != "http://www.example.com" {
		t.Fatal("single wildcard failed")
	}

	// testAllowOriginSsl
	if cakehttp.NewCorsBuilder(resp, "https://www.example.com", true).AllowOrigin("http://example.com").Build().HasHeader("Access-Control-Allow-Origin") {
		t.Fatal("mismatched scheme 1 should not set header")
	}
	if cakehttp.NewCorsBuilder(resp, "http://www.example.com", true).AllowOrigin("https://example.com").Build().HasHeader("Access-Control-Allow-Origin") {
		t.Fatal("mismatched scheme 2 should not set header")
	}
	if cakehttp.NewCorsBuilder(resp, "http://www.example.com", false).AllowOrigin("https://example.com").Build().HasHeader("Access-Control-Allow-Origin") {
		t.Fatal("mismatched scheme 3 should not set header")
	}

	// testAllowMethods & testAllowCredentials
	built := cakehttp.NewCorsBuilder(resp, "http://example.com", false).
		AllowOrigin("*").
		AllowMethods("GET", "POST").
		AllowCredentials().
		Build()
	if built.GetHeaderLine("Access-Control-Allow-Methods") != "GET, POST" ||
		built.GetHeaderLine("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("methods/credentials failed: %v", built.Headers())
	}
}

// Ports: Http/CorsBuilderTest::testAllowHeaders, Http/CorsBuilderTest::testExposeHeaders, Http/CorsBuilderTest::testMaxAge, Http/CorsBuilderTest::testNoAllowedOriginNoHeadersSet, Http/CorsBuilderTest::testInvalidAllowedOriginNoHeadersSet
func TestCorsBuilderHeadersAndGuards(t *testing.T) {
	resp := cakehttp.NewResponse()

	built := cakehttp.NewCorsBuilder(resp, "http://example.com", false).
		AllowOrigin("*").
		AllowHeaders("Content-Type", "Accept").
		ExposeHeaders("Content-Type", "Accept").
		MaxAge(300).
		Build()
	if built.GetHeaderLine("Access-Control-Allow-Headers") != "Content-Type, Accept" ||
		built.GetHeaderLine("Access-Control-Expose-Headers") != "Content-Type, Accept" ||
		built.GetHeaderLine("Access-Control-Max-Age") != "300" {
		t.Fatalf("headers/maxAge failed: %v", built.Headers())
	}

	// testNoAllowedOriginNoHeadersSet
	noOrigin := cakehttp.NewCorsBuilder(resp, "http://example.com", false).
		AllowCredentials().
		AllowMethods("GET", "POST").
		AllowHeaders("Content-Type").
		ExposeHeaders("X-CSRF-Token").
		MaxAge(300).
		Build()
	for _, h := range []string{
		"Access-Control-Allow-Origin",
		"Access-Control-Allow-Headers",
		"Access-Control-Expose-Headers",
		"Access-Control-Allow-Methods",
		"Access-Control-Max-Age",
	} {
		if noOrigin.HasHeader(h) {
			t.Fatalf("unexpected header %s when no origin allowed", h)
		}
	}

	// testInvalidAllowedOriginNoHeadersSet
	invalidOrigin := cakehttp.NewCorsBuilder(resp, "http://example.com", false).
		AllowOrigin("http://google.com").
		AllowCredentials().
		AllowMethods("GET", "POST").
		AllowHeaders("Content-Type").
		ExposeHeaders("X-CSRF-Token").
		MaxAge(300).
		Build()
	if invalidOrigin.HasHeader("Access-Control-Allow-Origin") || invalidOrigin.HasHeader("Access-Control-Allow-Methods") {
		t.Fatal("invalid origin should set no CORS headers")
	}
}

// Ports: Http/ResponseEmitterTest::testEmitResponseSimple, Http/ResponseEmitterTest::testEmitNoContentResponse, Http/ResponseEmitterTest::testEmitResponseArrayCookies, Http/ResponseEmitterTest::testEmitResponseCookies, Http/ResponseEmitterTest::testEmitResponseCallbackStream
func TestResponseEmitterBasicsAndCookies(t *testing.T) {
	emitter := cakehttp.NewResponseEmitter()

	// testEmitResponseSimple
	resp, _ := cakehttp.NewResponse().WithStatus(http.StatusCreated)
	resp = resp.WithHeader("Content-Type", "text/html").
		WithHeader("Location", "http://example.com/cake/1").
		WithStringBody("It worked")
	out := emitter.EmitCaptured(resp)
	if out.Body != "It worked" || out.StatusLine != "HTTP/1.1 201 Created" ||
		!slices.Contains(out.Headers, "Content-Type: text/html") ||
		!slices.Contains(out.Headers, "Location: http://example.com/cake/1") {
		t.Fatalf("EmitSimple failed: %#v", out)
	}

	// testEmitNoContentResponse
	nc, _ := cakehttp.NewResponse().WithHeader("X-Testing", "value").WithStatus(http.StatusNoContent)
	nc = nc.WithStringBody("It worked")
	outNC := emitter.EmitCaptured(nc)
	if outNC.Body != "" || outNC.StatusLine != "HTTP/1.1 204 No Content" {
		t.Fatalf("EmitNoContent failed: %#v", outNC)
	}

	// testEmitResponseArrayCookies
	cSimple, _ := cakehttp.NewCookie("simple", "val", cakehttp.CookieOptions{Secure: boolPtr(true)})
	rArr := cakehttp.NewResponse().
		WithCakeCookie(cSimple).
		WithAddedHeader("Set-Cookie", "google=not=nice;Path=/accounts; HttpOnly").
		WithHeader("Content-Type", "text/plain").
		WithStringBody("ok")
	outArr := emitter.EmitCaptured(rArr)
	if outArr.Body != "ok" || len(outArr.Cookies) != 2 ||
		outArr.Cookies[0]["name"] != "simple" || outArr.Cookies[0]["secure"] != true ||
		outArr.Cookies[1]["name"] != "google" || outArr.Cookies[1]["value"] != "not=nice" || outArr.Cookies[1]["httponly"] != true {
		t.Fatalf("EmitArrayCookies failed: %#v", outArr.Cookies)
	}

	// testEmitResponseCookies
	rC := cakehttp.NewResponse().
		WithAddedHeader("Set-Cookie", "simple=val;\tSecure").
		WithAddedHeader("Set-Cookie", `people=jim,jack,jonny";";Path=/accounts`).
		WithAddedHeader("Set-Cookie", "google=not=nice;Path=/accounts; HttpOnly; samesite=Strict").
		WithAddedHeader("Set-Cookie", "a=b;  Expires=Wed, 13 Jan 2021 22:23:01 GMT; Domain=www.example.com;").
		WithAddedHeader("Set-Cookie", "list%5B%5D=a%20b%20c").
		WithHeader("Content-Type", "text/plain").
		WithStringBody("ok")
	outC := emitter.EmitCaptured(rC)
	if len(outC.Cookies) != 5 ||
		outC.Cookies[1]["value"] != `jim,jack,jonny";"` ||
		outC.Cookies[2]["samesite"] != "Strict" ||
		outC.Cookies[3]["expires"] != int64(1610576581) ||
		outC.Cookies[4]["name"] != "list[]" || outC.Cookies[4]["value"] != "a b c" {
		t.Fatalf("EmitCookies failed: %#v", outC.Cookies)
	}

	// testEmitResponseCallbackStream
	cbResp, _ := cakehttp.NewResponse().WithStatus(http.StatusCreated)
	cbResp = cbResp.WithBody(cakehttp.NewCallbackStream(func(w io.Writer) error {
		_, err := io.WriteString(w, "It worked")
		return err
	})).WithHeader("Content-Type", "text/plain")
	outCB := emitter.EmitCaptured(cbResp)
	if outCB.Body != "It worked" || outCB.StatusLine != "HTTP/1.1 201 Created" {
		t.Fatalf("EmitCallbackStream failed: %#v", outCB)
	}
}

// Ports: Http/ResponseEmitterTest::testEmitResponseBodyRange, Http/ResponseEmitterTest::testEmitResponseBodyRangeComplete, Http/ResponseEmitterTest::testEmitResponseBodyRangeOverflow, Http/ResponseEmitterTest::testEmitResponseBodyRangeMalformed, Http/ResponseEmitterTest::testEmitResponseBodyRangeCallbackStream
func TestResponseEmitterRanges(t *testing.T) {
	emitter := cakehttp.NewResponseEmitter()

	cases := []struct {
		rangeHeader string
		want        string
	}{
		{"bytes 1-4/9", "t wo"},
		{"bytes 0-20/9", "It worked"},
		{"bytes 5-20/9", "rked"},
		{"bytes 9-ba/a", "It worked"},
	}
	for _, tc := range cases {
		resp := cakehttp.NewResponse().
			WithHeader("Content-Type", "text/plain").
			WithHeader("Content-Range", tc.rangeHeader).
			WithStringBody("It worked")
		if got := emitter.EmitCaptured(resp).Body; got != tc.want {
			t.Fatalf("range %q: got %q, want %q", tc.rangeHeader, got, tc.want)
		}
	}

	// Callback stream + range
	cbResp, _ := cakehttp.NewResponse().WithStatus(http.StatusCreated)
	cbResp = cbResp.WithBody(cakehttp.NewCallbackStream(func(w io.Writer) error {
		_, err := io.WriteString(w, "It worked")
		return err
	})).WithHeader("Content-Range", "bytes 1-4/9").WithHeader("Content-Type", "text/plain")
	if got := emitter.EmitCaptured(cbResp).Body; got != "t wo" {
		t.Fatalf("callback range: got %q", got)
	}
}

// Ports: Http/ResponseEmitterTest::testEmitResponseLinks, Http/ResponseEmitterTest::testEmitResponseLinksWithAttributes, Http/ResponseEmitterTest::testEmitResponseLinksWithBooleanAttributes, Http/ResponseEmitterTest::testEmitResponseLinksWithArrayAttributes, Http/ResponseEmitterTest::testEmitResponseLinksEscapesValues, Http/ResponseEmitterTest::testEmitResponseNoLinks
func TestResponseEmitterLinks(t *testing.T) {
	emitter := cakehttp.NewResponseEmitter()

	// testEmitResponseLinks
	r1 := cakehttp.NewResponse().
		WithHeader("Content-Type", "text/html").
		WithLink(cakehttp.NewRelLink("/api/users", "self", nil)).
		WithLink(cakehttp.NewRelLink("/api/users?page=2", "next", nil))
	h1 := emitter.EmitCaptured(r1).Headers
	want1 := []string{
		"HTTP/1.1 200 OK",
		"Content-Type: text/html",
		`Link: </api/users>; rel="self"`,
		`Link: </api/users?page=2>; rel="next"`,
	}
	if !reflect.DeepEqual(h1, want1) {
		t.Fatalf("Links headers = %#v, want %#v", h1, want1)
	}

	// testEmitResponseLinksWithAttributes
	lAttr := cakehttp.NewLink("/css/app.css", nil, nil).
		WithRel("preload").
		WithAttribute("as", "style").
		WithAttribute("crossorigin", "anonymous")
	hAttr := emitter.EmitCaptured(cakehttp.NewResponse().WithLink(lAttr)).Headers
	if !slices.Contains(hAttr, `Link: </css/app.css>; rel="preload"; as="style"; crossorigin="anonymous"`) {
		t.Fatalf("Link attributes = %#v", hAttr)
	}

	// testEmitResponseLinksWithBooleanAttributes
	lBool := cakehttp.NewLink("/script.js", nil, nil).
		WithRel("preload").
		WithAttribute("as", "script").
		WithAttribute("nopush", true).
		WithAttribute("disabled", false)
	hBool := emitter.EmitCaptured(cakehttp.NewResponse().WithLink(lBool)).Headers
	if !slices.Contains(hBool, `Link: </script.js>; rel="preload"; as="script"; nopush`) {
		t.Fatalf("Link bool attributes = %#v", hBool)
	}

	// testEmitResponseLinksWithArrayAttributes
	lArr := cakehttp.NewLink("/api/resource", nil, nil).
		WithRel("self").
		WithAttribute("hreflang", []string{"en", "de"})
	hArr := emitter.EmitCaptured(cakehttp.NewResponse().WithLink(lArr)).Headers
	if !slices.Contains(hArr, `Link: </api/resource>; rel="self"; hreflang="en"; hreflang="de"`) {
		t.Fatalf("Link array attributes = %#v", hArr)
	}

	// testEmitResponseLinksEscapesValues
	lEsc := cakehttp.NewLink("/api/users", nil, nil).
		WithRel("self").
		WithAttribute("title", `A "quoted" value`)
	hEsc := emitter.EmitCaptured(cakehttp.NewResponse().WithLink(lEsc)).Headers
	if !slices.Contains(hEsc, `Link: </api/users>; rel="self"; title="A \"quoted\" value"`) {
		t.Fatalf("Link escape = %#v", hEsc)
	}

	// testEmitResponseNoLinks
	hNo := emitter.EmitCaptured(cakehttp.NewResponse().WithHeader("Content-Type", "text/html")).Headers
	if len(hNo) != 2 {
		t.Fatalf("expected no Link headers, got %#v", hNo)
	}
}
