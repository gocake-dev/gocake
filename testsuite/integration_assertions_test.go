package testsuite_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/testsuite"
	"github.com/gocake-dev/gocake/utility"
)

// TestIntegrationStatusHeaderAndContentType verifies response status range assertions, header assertions, and MIME content-type assertions.
// Ports: TestSuite/IntegrationTestTraitTest::testAssertResponseStatusCodes, TestSuite/IntegrationTestTraitTest::testAssertHeader, TestSuite/IntegrationTestTraitTest::testAssertHeaderContains, TestSuite/IntegrationTestTraitTest::testAssertHeaderNotContains, TestSuite/IntegrationTestTraitTest::testAssertContentType, TestSuite/IntegrationTestTraitTest::testContentTypeInAction
func TestIntegrationStatusHeaderAndContentType(t *testing.T) {
	ctx := context.Background()
	status := http.StatusOK
	handler := cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		resp := cakehttp.NewResponse().SetStatus(status)
		resp.Header().Set("X-Cake", "hello-world")
		_ = resp.SetType("json")
		resp.SetBody(`{"ok":true}`)
		return resp, nil
	})
	it := testsuite.NewIntegrationTestHandler(t, handler)

	for _, code := range []int{200, 201, 204} {
		status = code
		_ = it.Get(ctx, "/")
		it.AssertResponseOk()
		it.AssertResponseSuccess()
		it.AssertResponseCode(code)
	}
	status = 301
	_ = it.Get(ctx, "/")
	it.AssertResponseSuccess()
	it.AssertResponseCode(301)

	for _, code := range []int{400, 404, 417} {
		status = code
		_ = it.Get(ctx, "/")
		it.AssertResponseError()
	}
	for _, code := range []int{500, 505} {
		status = code
		_ = it.Get(ctx, "/")
		it.AssertResponseFailure()
	}

	status = 200
	_ = it.Get(ctx, "/")
	it.AssertHeader("X-Cake", "hello-world")
	it.AssertHeaderContains("X-Cake", "hello")
	it.AssertHeaderNotContains("X-Cake", "missing")
	it.AssertContentType("json")
	it.AssertContentType("application/json")
	it.AssertValidJSON()
}

// TestIntegrationBodyAssertions verifies exact, substring, case-insensitive, and empty/non-empty body assertions.
// Ports: TestSuite/IntegrationTestTraitTest::testAssertResponseEquals, TestSuite/IntegrationTestTraitTest::testAssertResponseNotEquals, TestSuite/IntegrationTestTraitTest::testAssertResponseContains, TestSuite/IntegrationTestTraitTest::testAssertResponseContainsWithIgnoreCaseFlag, TestSuite/IntegrationTestTraitTest::testAssertResponseNotContains
func TestIntegrationBodyAssertions(t *testing.T) {
	ctx := context.Background()
	handler := cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		if req.Path() == "/empty" {
			return cakehttp.NewResponse().SetBody(""), nil
		}
		return cakehttp.NewResponse().SetBody("Hello CakePHP World"), nil
	})
	it := testsuite.NewIntegrationTestHandler(t, handler)

	_ = it.Get(ctx, "/")
	it.AssertResponseNotEmpty()
	it.AssertResponseEquals("Hello CakePHP World")
	it.AssertResponseNotEquals("Other")
	it.AssertResponseContains("CakePHP")
	it.AssertResponseContainsIgnoreCase("cakephp")
	it.AssertResponseNotContains("Laravel")
	it.AssertResponseNotContainsIgnoreCase("laravel")

	_ = it.Get(ctx, "/empty")
	it.AssertResponseEmpty()
}

// TestIntegrationBodyRegExpAssertions verifies regex body assertions and their no-response failures.
// Ports: TestSuite/IntegrationTestTraitTest::testAssertResponseRegExp, TestSuite/IntegrationTestTraitTest::testAssertResponseRegExpNoResponse, TestSuite/IntegrationTestTraitTest::testAssertResponseNotRegExp, TestSuite/IntegrationTestTraitTest::testAssertResponseNotRegExpNoResponse
func TestIntegrationBodyRegExpAssertions(t *testing.T) {
	ctx := context.Background()
	handler := cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().SetBody("Order #12345 confirmed"), nil
	})
	it := testsuite.NewIntegrationTestHandler(t, handler)

	_ = it.Get(ctx, "/")
	it.AssertResponseRegExp(`/Order #\d+/`)
	it.AssertResponseNotRegExp(`/Cancelled/`)

	spy := newSpyTB(t)
	itNoResp := testsuite.NewIntegrationTestHandler(spy, handler)
	itNoResp.AssertResponseRegExp(`/Order/`)
	requireFailure(t, spy, "No response set")

	spy.reset()
	itNoResp.AssertResponseNotRegExp(`/Order/`)
	requireFailure(t, spy, "No response set")
}

// TestIntegrationRedirectsBasic verifies AssertRedirect, AssertRedirectEquals, AssertRedirectContains, AssertRedirectNotContains, AssertNoRedirect, and permanent redirects.
// Ports: TestSuite/IntegrationTestTraitTest::testRedirect, TestSuite/IntegrationTestTraitTest::testRedirectHttpServer, TestSuite/IntegrationTestTraitTest::testRedirectPermanent, TestSuite/IntegrationTestTraitTest::testAssertRedirect, TestSuite/IntegrationTestTraitTest::testAssertRedirectEquals, TestSuite/IntegrationTestTraitTest::testAssertRedirectContains
func TestIntegrationRedirectsBasic(t *testing.T) {
	ctx := context.Background()
	_ = routing.SetFullBaseURL("http://localhost")
	t.Cleanup(func() { _ = routing.SetFullBaseURL("") })

	app := newTestApp(t)
	it := testsuite.NewIntegrationTest(t, app)

	_ = it.Get(ctx, "/posts/redirect")
	it.AssertResponseCode(http.StatusFound)
	it.AssertRedirect(nil)
	it.AssertRedirect("/posts/index")
	it.AssertRedirectEquals("/posts/index")
	it.AssertRedirectContains("posts/index")
	it.AssertRedirectNotContains("admin")

	_ = it.Get(ctx, "/posts/permanent")
	it.AssertResponseCode(http.StatusMovedPermanently)
	it.AssertRedirect("/posts/index")
}

// TestIntegrationRedirectsRelativeAndNoRedirect verifies AssertRedirectNotContains, AssertNoRedirect, relative URLs, named routes, and mixed URL formats.
// Ports: TestSuite/IntegrationTestTraitTest::testAssertRedirectNotContains, TestSuite/IntegrationTestTraitTest::testAssertNoRedirect, TestSuite/IntegrationTestTraitTest::testAssertRedirectWithRelativeUrl, TestSuite/IntegrationTestTraitTest::testAssertRedirectEqualsWithRelativeUrl, TestSuite/IntegrationTestTraitTest::testAssertRedirectWithNamedRouteAndRelativeUrl, TestSuite/IntegrationTestTraitTest::testAssertRedirectMixedUrlFormats
func TestIntegrationRedirectsRelativeAndNoRedirect(t *testing.T) {
	ctx := context.Background()
	_ = routing.SetFullBaseURL("http://localhost")
	t.Cleanup(func() { _ = routing.SetFullBaseURL("") })

	app := newTestApp(t)
	routes := routing.NewRouteCollection()
	app.Routes(routes.CreateRouteBuilder("/"))

	handler := cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		switch req.Path() {
		case "/rel":
			return cakehttp.NewResponse().SetLocation("/posts"), nil
		case "/abs":
			return cakehttp.NewResponse().SetLocation("http://localhost/posts"), nil
		default:
			return cakehttp.NewResponse().SetBody("no redirect"), nil
		}
	})
	it := testsuite.NewIntegrationTestHandler(t, handler, testsuite.WithRoutes(routes))

	_ = it.Get(ctx, "/plain")
	it.AssertNoRedirect()

	_ = it.Get(ctx, "/rel")
	it.AssertRedirect("/posts")
	it.AssertRedirectEquals("/posts")
	it.AssertRedirect(routing.URLArray{Name: "posts:index"})
	it.AssertRedirect("http://localhost/posts")
	it.AssertRedirectNotContains("other")

	_ = it.Get(ctx, "/abs")
	it.AssertRedirect("/posts")
	it.AssertRedirect(routing.URLArray{Controller: "Posts", Action: "index"})
}

// TestIntegrationRedirectBackAndReferer verifies AssertRedirectBack and AssertRedirectBackToReferer with default, specific status codes, and missing-header failures.
// Ports: TestSuite/IntegrationTestTraitTest::testAssertRedirectBack, TestSuite/IntegrationTestTraitTest::testAssertRedirectBackSpecificCode, TestSuite/IntegrationTestTraitTest::testAssertRedirectBackInvalid, TestSuite/IntegrationTestTraitTest::testAssertRedirectBackToReferer, TestSuite/IntegrationTestTraitTest::testAssertRedirectBackToRefererSpecificCode, TestSuite/IntegrationTestTraitTest::testAssertRedirectBackToRefererInvalid
func TestIntegrationRedirectBackAndReferer(t *testing.T) {
	ctx := context.Background()
	_ = routing.SetFullBaseURL("http://localhost")
	t.Cleanup(func() { _ = routing.SetFullBaseURL("") })

	handler := cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		dest := req.HeaderLine("Referer")
		if dest == "" {
			dest = "/back-target"
		}
		code := http.StatusFound
		if req.Query().Get("code") == "301" {
			code = http.StatusMovedPermanently
		}
		resp := cakehttp.NewResponse().SetLocation(dest).SetStatus(code)
		return resp, nil
	})
	it := testsuite.NewIntegrationTestHandler(t, handler)

	it.ConfigRequest(testsuite.RequestConfig{URL: "/back-target"})
	_ = it.Get(ctx, "/go")
	it.AssertRedirectBack(0)

	_ = it.Get(ctx, "/go?code=301")
	it.AssertRedirectBack(http.StatusMovedPermanently)

	it.ReplaceRequest(testsuite.RequestConfig{Environment: map[string]string{"HTTP_REFERER": "/from-here"}})
	_ = it.Get(ctx, "/go")
	it.AssertRedirectBackToReferer(0)

	_ = it.Get(ctx, "/go?code=301")
	it.AssertRedirectBackToReferer(http.StatusMovedPermanently)

	// Invalid cases: missing url / HTTP_REFERER.
	spy := newSpyTB(t)
	itSpy := testsuite.NewIntegrationTestHandler(spy, handler)
	_ = itSpy.Get(ctx, "/go")
	itSpy.AssertRedirectBack(0)
	requireFailure(t, spy, "No `url` set in request")

	spy.reset()
	itSpy.AssertRedirectBackToReferer(0)
	requireFailure(t, spy, "No `HTTP_REFERER` set in request environment")
}

// TestIntegrationCookiesFlashAndSessionAsserts verifies cookie, encrypted cookie, session, and flash message assertions.
// Ports: TestSuite/IntegrationTestTraitTest::testFlashSessionAndCookieAsserts, TestSuite/IntegrationTestTraitTest::testFlashSessionAndCookieAssertsHttpServer, TestSuite/IntegrationTestTraitTest::testAssertCookieNotSet, TestSuite/IntegrationTestTraitTest::testAssertCookieIsSet, TestSuite/IntegrationTestTraitTest::testAssertFlashMessage, TestSuite/IntegrationTestTraitTest::testAssertFlashMessageContains
func TestIntegrationCookiesFlashAndSessionAsserts(t *testing.T) {
	ensureSalt(t)
	ctx := context.Background()

	handler := cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		resp := cakehttp.NewResponse().SetBody("ok")
		switch req.Path() {
		case "/set":
			req.Session().Write("User.name", "Alice")
			req.Flash().Success("First flash message")
			req.Flash().Error("Second flash message", cakehttp.FlashOptions{Key: "custom"})
			_ = resp.SetCookie(&http.Cookie{Name: "plain", Value: "val1"})
			enc, err := utility.EncryptCookie("secret-cookie", []byte(testSalt))
			if err != nil {
				return nil, err
			}
			_ = resp.SetCookie(&http.Cookie{Name: "enc", Value: enc})
		case "/none":
			// sets no cookies
		}
		return resp, nil
	})

	it := testsuite.NewIntegrationTestHandler(t, handler)
	it.EnableRetainFlashMessages()
	it.Cookie("req_only", "value")
	_ = it.Get(ctx, "/none")
	it.AssertCookieNotSet("req_only")
	it.AssertNoFlashMessage()

	_ = it.Get(ctx, "/set")
	it.AssertSession("Alice", "User.name")
	it.AssertSessionHasKey("User.name")
	it.AssertSessionNotHasKey("User.missing")
	it.AssertCookieIsSet("plain")
	it.AssertCookie("val1", "plain")
	it.AssertCookieEncrypted("secret-cookie", "enc")
	it.AssertCookieNotSet("absent")

	it.AssertFlashMessage("First flash message")
	it.AssertFlashMessageAt(0, "First flash message")
	it.AssertFlashElement("flash/success")
	it.AssertFlashElementAt(0, "flash/success")
	it.AssertFlashMessage("Second flash message", "custom")
	it.AssertFlashMessageContains("First flash")
	it.AssertFlashMessageContainsIgnoreCase("FIRST FLASH")
	it.AssertFlashMessageContainsAt(0, "flash message")
	it.AssertFlashMessageContainsAtIgnoreCase(0, "FLASH MESSAGE")
	it.AssertFlashMessageContains("Second", "custom")
}

// TestIntegrationCookieAndFlashFailures verifies failure messages when cookies or session/flash data are missing.
// Ports: TestSuite/IntegrationTestTraitTest::testCookieNotSetFailure, TestSuite/IntegrationTestTraitTest::testCookieNotSetFailureNoResponse, TestSuite/IntegrationTestTraitTest::testCookieIsSetFailure, TestSuite/IntegrationTestTraitTest::testCookieIsSetFailureNoResponse, TestSuite/IntegrationTestTraitTest::testAssertFlashMessageWithoutSendingRequest, TestSuite/IntegrationTestTraitTest::testAssertFlashMessageContainsWithoutSendingRequest
func TestIntegrationCookieAndFlashFailures(t *testing.T) {
	ctx := context.Background()
	handler := cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		resp := cakehttp.NewResponse().SetBody("ok")
		_ = resp.SetCookie(&http.Cookie{Name: "present", Value: "yes"})
		return resp, nil
	})
	spy := newSpyTB(t)
	it := testsuite.NewIntegrationTestHandler(spy, handler)

	// No response failures.
	it.AssertCookieNotSet("present")
	requireFailure(t, spy, "No response set")

	spy.reset()
	it.AssertCookieIsSet("present")
	requireFailure(t, spy, "No response set")

	spy.reset()
	it.AssertFlashMessage("anything")
	requireFailure(t, spy, "There is no stored session data")

	spy.reset()
	it.AssertFlashMessageContains("anything")
	requireFailure(t, spy, "There is no stored session data")

	// With response.
	_ = it.Get(ctx, "/")
	spy.reset()
	it.AssertCookieNotSet("present")
	requireFailure(t, spy, "'present' cookie is not set")

	spy.reset()
	it.AssertCookieIsSet("missing")
	requireFailure(t, spy, "'missing' cookie is set")
}

// TestIntegrationVerboseAndChainedFailureMessages verifies that assertion failures include underlying error details and cause chains.
// Ports: TestSuite/IntegrationTestTraitTest::testAssertionFailureMessages, TestSuite/IntegrationTestTraitTest::testAssertMessagePrevious, TestSuite/IntegrationTestTraitTest::testAssertCookieNotSetVerbose, TestSuite/IntegrationTestTraitTest::testAssertNoRedirectVerbose, TestSuite/IntegrationTestTraitTest::testAssertHeaderVerbose, TestSuite/IntegrationTestTraitTest::testAssertResponseNotEqualsVerbose
func TestIntegrationVerboseAndChainedFailureMessages(t *testing.T) {
	ctx := context.Background()

	// Handler that sets response headers/cookies/body AND returns a chained error via ErrorHandler.
	rootErr := errors.New("db connection dropped")
	wrappedErr := fmt.Errorf("request failed: %w", rootErr)
	handler := cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		resp := cakehttp.NewResponse().SetStatus(http.StatusInternalServerError).SetBody("error body")
		resp.Header().Set("X-Mode", "broken")
		resp.Header().Set("Location", "/err")
		_ = resp.SetCookie(&http.Cookie{Name: "c", Value: "1"})
		return resp, wrappedErr
	})

	spy := newSpyTB(t)
	it := testsuite.NewIntegrationTestHandler(spy, handler)
	_ = it.Get(ctx, "/")

	checks := []struct {
		fn   func()
		want []string
	}{
		{func() { it.AssertResponseOk() }, []string{"between 200 and 204", "Possibly related to", "Caused by", "db connection dropped"}},
		{func() { it.AssertResponseSuccess() }, []string{"between 200 and 308", "Possibly related to"}},
		{func() { it.AssertResponseEquals("other") }, []string{"matches response body", "Possibly related to"}},
		{func() { it.AssertResponseNotEquals("error body") }, []string{"does not match response body", "Possibly related to"}},
		{func() { it.AssertResponseContains("missing") }, []string{"is in response body", "Possibly related to"}},
		{func() { it.AssertResponseNotContains("error") }, []string{"is not in response body", "Possibly related to"}},
		{func() { it.AssertCookieNotSet("c") }, []string{"cookie is not set", "Possibly related to"}},
		{func() { it.AssertNoRedirect() }, []string{"did not have header `Location`", "Possibly related to"}},
		{func() { it.AssertHeader("X-Mode", "ok") }, []string{"equals content in header 'X-Mode'", "Possibly related to"}},
		{func() { it.AssertContentType("json") }, []string{"is set as the Content-Type", "Possibly related to"}},
		{func() { it.AssertTemplate("missing") }, []string{"equals template file", "Possibly related to"}},
		{func() { it.AssertLayout("missing") }, []string{"equals layout file", "Possibly related to"}},
	}

	for _, c := range checks {
		spy.reset()
		c.fn()
		for _, sub := range c.want {
			requireFailure(t, spy, sub)
		}
	}
}

// TestIntegrationVerboseRegExpAndSessionMessages verifies verbose error context on regex, session, and flash assertion failures.
// Ports: TestSuite/IntegrationTestTraitTest::testAssertResponseRegExpVerbose, TestSuite/IntegrationTestTraitTest::testAssertSessionRelatedVerboseMessages
func TestIntegrationVerboseRegExpAndSessionMessages(t *testing.T) {
	ctx := context.Background()
	handler := cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().SetStatus(http.StatusInternalServerError).SetBody("boom"), errors.New("boom error")
	})

	spy := newSpyTB(t)
	it := testsuite.NewIntegrationTestHandler(spy, handler)
	_ = it.Get(ctx, "/")

	it.AssertResponseRegExp(`/never-matches/`)
	requireFailure(t, spy, "PCRE pattern found in response body")
	requireFailure(t, spy, "Possibly related to")

	for _, fn := range []func(){
		func() { it.AssertFlashMessage("nope") },
		func() { it.AssertFlashMessageAt(0, "nope") },
		func() { it.AssertFlashElement("flash/missing") },
		func() { it.AssertSession("x", "missing.path") },
	} {
		spy.reset()
		fn()
		requireFailure(t, spy, "Possibly related to")
	}
}
