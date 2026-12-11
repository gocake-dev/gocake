package command

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/routing"
)

// routesApp is an application with routes, routes check, and routes generate.
type routesApp struct{ routes *routing.RouteCollection }

func (a routesApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("routes", NewRoutesCommand(a.routes)).
		Add("routes check", NewRoutesCheckCommand(a.routes)).
		Add("routes generate", NewRoutesGenerateCommand(a.routes))
}

var noopMiddleware = cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
	return next.Handle(req)
})

// testAppRoutes are the routes of CakePHP's test application that the
// ported cases list and test.
func testAppRoutes(t *testing.T, extra ...routing.RouteParser) *routing.RouteCollection {
	t.Helper()
	c := routing.NewRouteCollection()
	c.RegisterMiddleware("dumb", noopMiddleware)
	c.RegisterMiddleware("sample", noopMiddleware)
	for _, r := range extra {
		if err := c.Add(r); err != nil {
			t.Fatal(err)
		}
	}
	b := routing.NewRouteBuilder(c, "/", nil)
	b.Scope("/app", nil, func(b *routing.RouteBuilder) {
		b.ApplyMiddleware("dumb", "sample")
		b.Connect("/articles", map[string]string{"controller": "Articles", "action": "index"}, routing.RouteOptions{})
		b.Connect("/articles/{action}/*", map[string]string{"controller": "Articles"}, routing.RouteOptions{})
		b.Connect("/tests/{action}/*", map[string]string{"controller": "Tests"}, routing.RouteOptions{Name: "testName"})
		b.Redirect("/redirect", "http://example.com/test.html", routing.RouteOptions{})
		b.Fallbacks(nil)
	})
	b.Connect("/posts", map[string]string{"controller": "Posts", "action": "index"}, routing.RouteOptions{})
	b.Connect("/bake/{controller}/{action}", map[string]string{"plugin": "Bake"}, routing.RouteOptions{})
	return c
}

// newRoute builds a route the way connecting a Route object does: with its
// defaults as given.
func newRoute(t *testing.T, template string, methods []string, name string) routing.RouteParser {
	t.Helper()
	r, err := routing.NewRoute(template, nil, routing.RouteOptions{Methods: methods, Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// execRoutes runs `cake routes <argv>` and returns the exit code, the
// standard output lines and the standard error.
func execRoutes(t *testing.T, routes *routing.RouteCollection, argv ...string) (int, []string, string) {
	t.Helper()
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)
	code, err := console.NewCommandRunner(routesApp{routes}, "cake").Run(context.Background(), append([]string{"cake", "routes"}, argv...), io)
	if err != nil {
		t.Fatal(err)
	}
	return code, out.Messages(), errOut.Output()
}

// containsRow is ConsoleIntegrationTestTrait::assertOutputContainsRow: the
// cells appear in order, separated by a column border.
func containsRow(lines []string, cells ...string) bool {
	quoted := make([]string, len(cells))
	for i, c := range cells {
		quoted[i] = regexp.QuoteMeta(c)
	}
	return regexp.MustCompile(strings.Join(quoted, `\s+\|\s+`)).MatchString(strings.Join(lines, "\n"))
}

var routesHeader = []string{
	"<info>Route name</info>", "<info>URI template</info>", "<info>Plugin</info>", "<info>Prefix</info>",
	"<info>Controller</info>", "<info>Action</info>", "<info>Method(s)</info>",
}

// Ports: Command/RoutesCommandTest::testRouteList, Command/RoutesCommandTest::testRouteListHelp
func TestRoutesCommandList(t *testing.T) {
	code, lines, errOut := execRoutes(t, testAppRoutes(t))
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("routes = %d, stderr %q", code, errOut)
	}
	for _, row := range [][]string{
		routesHeader,
		{"articles:_action", "/app/articles/{action}/*", "", "", "Articles", "", ""},
		{"bake._controller:_action", "/bake/{controller}/{action}", "Bake", "", "", "", ""},
		{"testName", "/app/tests/{action}/*", "", "", "Tests", "", ""},
		{"posts:index", "/posts", "", "", "Posts", "index", ""},
	} {
		if !containsRow(lines, row...) {
			t.Errorf("output lacks row %q:\n%s", row, strings.Join(lines, "\n"))
		}
	}

	code, lines, errOut = execRoutes(t, testAppRoutes(t), "-h")
	if code != console.CodeSuccess || errOut != "" || !strings.Contains(strings.Join(lines, "\n"), "list of routes") {
		t.Errorf("routes -h = %d, stderr %q:\n%s", code, errOut, strings.Join(lines, "\n"))
	}
}

// Ports: Command/RoutesCommandTest::testRouteListSorted
func TestRoutesCommandSorted(t *testing.T) {
	routes := testAppRoutes(t, newRoute(t, "/a/route/sorted", nil, "_aRoute"))
	code, lines, _ := execRoutes(t, routes, "-s")
	if code != console.CodeSuccess || len(lines) < 4 || !strings.Contains(lines[3], "_aRoute") {
		t.Fatalf("routes -s = %d; the first row should be _aRoute:\n%s", code, strings.Join(lines, "\n"))
	}
}

// Ports: Command/RoutesCommandTest::testRouteDuplicateWarning
func TestRoutesCommandDuplicateWarning(t *testing.T) {
	routes := testAppRoutes(t,
		newRoute(t, "/unique-path", nil, "_aRoute"),
		newRoute(t, "/unique-path", nil, "_bRoute"),
		newRoute(t, "/blog", []string{"GET"}, "blog-get"),
		newRoute(t, "/blog", nil, "blog-all"),
		newRoute(t, "/events", []string{"POST", "PUT"}, "events-post"),
		newRoute(t, "/events", []string{"GET"}, "events-get"),
	)
	code, lines, errOut := execRoutes(t, routes)
	if code != console.CodeSuccess {
		t.Fatalf("routes = %d", code)
	}
	if !strings.Contains(errOut, "possible route collisions") {
		t.Errorf("stderr = %q, want the collision warning", errOut)
	}
	var collisions []string
	for i, l := range lines {
		if i > 0 && l == "" {
			collisions = lines[i:]
			break
		}
	}
	for _, row := range [][]string{
		routesHeader,
		{"_aRoute", "/unique-path", "", "", "", "", ""},
		{"_bRoute", "/unique-path", "", "", "", "", ""},
		{"blog-get", "/blog", "", "", "", "", "GET"},
		{"blog-all", "/blog", "", "", "", "", ""},
	} {
		if !containsRow(collisions, row...) {
			t.Errorf("collisions lack row %q:\n%s", row, strings.Join(collisions, "\n"))
		}
	}
	if containsRow(collisions, "events-get") || containsRow(collisions, "events-post") {
		t.Errorf("/events has no collision (different methods):\n%s", strings.Join(collisions, "\n"))
	}
}

// Ports: Command/RoutesCommandTest::testRouteListVerbose, Command/RoutesCommandTest::testRouteWithMiddlewares
func TestRoutesCommandVerboseAndMiddlewares(t *testing.T) {
	routes := testAppRoutes(t, newRoute(t, "/events", []string{"POST", "PUT"}, "events-post"))

	// -v shows Middlewares and Defaults
	code, lines, _ := execRoutes(t, routes, "-v")
	if code != console.CodeSuccess {
		t.Fatalf("routes -v = %d", code)
	}
	verboseHeader := append(slices.Clone(routesHeader), "<info>Middlewares</info>", "<info>Defaults</info>")
	for _, row := range [][]string{
		verboseHeader,
		{"articles:_action", "/app/articles/{action}/*", "", "", "Articles", "", "", "dumb, sample", `{"controller":"Articles","plugin":null}`},
		{"posts:index", "/posts", "", "", "Posts", "index", "", "", `{"action":"index","controller":"Posts","plugin":null}`},
		{"events-post", "/events", "", "", "", "", "POST, PUT", "", `{"_method":["POST","PUT"],"plugin":null}`},
	} {
		if !containsRow(lines, row...) {
			t.Errorf("routes -v lacks row %q:\n%s", row, strings.Join(lines, "\n"))
		}
	}

	// -m shows Middlewares without Defaults
	code, lines, _ = execRoutes(t, routes, "-m")
	if code != console.CodeSuccess {
		t.Fatalf("routes -m = %d", code)
	}
	if !containsRow(lines, "articles:_action", "/app/articles/{action}/*", "", "", "Articles", "", "", "dumb, sample") {
		t.Errorf("routes -m lacks middleware row:\n%s", strings.Join(lines, "\n"))
	}
}

// Ports: Command/RoutesCommandTest::testCheckHelp, Command/RoutesCommandTest::testCheckNoInput, Command/RoutesCommandTest::testCheck, Command/RoutesCommandTest::testCheckWithNamedRoute, Command/RoutesCommandTest::testCheckWithRedirectRoute, Command/RoutesCommandTest::testCheckNotFound
func TestRoutesCheckCommand(t *testing.T) {
	routes := testAppRoutes(t)

	// Help
	code, lines, errOut := execRoutes(t, routes, "check", "-h")
	if code != console.CodeSuccess || errOut != "" || !strings.Contains(strings.Join(lines, "\n"), "Check a URL") {
		t.Fatalf("routes check -h = %d, err=%q, out=%v", code, errOut, lines)
	}

	// Missing url arg
	code, _, errOut = execRoutes(t, routes, "check")
	if code != console.CodeError || !strings.Contains(errOut, "`url` argument is required") {
		t.Fatalf("routes check = %d, err=%q", code, errOut)
	}

	// Matched route
	code, lines, errOut = execRoutes(t, routes, "check", "/app/articles/check")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("routes check /app/articles/check = %d, err=%q", code, errOut)
	}
	if !containsRow(lines, "<info>Route name</info>", "<info>URI template</info>", "<info>Defaults</info>") {
		t.Errorf("missing header:\n%s", strings.Join(lines, "\n"))
	}
	if !containsRow(lines, "articles:_action", "/app/articles/check", `{"_middleware":["dumb","sample"],"action":"check","controller":"Articles","pass":[],"plugin":null}`) {
		t.Errorf("missing parsed row:\n%s", strings.Join(lines, "\n"))
	}

	// Named route
	code, lines, errOut = execRoutes(t, routes, "check", "/app/tests/index")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("routes check /app/tests/index = %d, err=%q", code, errOut)
	}
	if !containsRow(lines, "testName", "/app/tests/index", `{"_middleware":["dumb","sample"],"_name":"testName","action":"index","controller":"Tests","pass":[],"plugin":null}`) {
		t.Errorf("missing named route row:\n%s", strings.Join(lines, "\n"))
	}

	// Redirect route
	code, lines, errOut = execRoutes(t, routes, "check", "/app/redirect")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("routes check /app/redirect = %d, err=%q", code, errOut)
	}
	if !containsRow(lines, "<info>URI template</info>", "<info>Redirect</info>") ||
		!containsRow(lines, "/app/redirect", "http://example.com/test.html") {
		t.Errorf("missing redirect rows:\n%s", strings.Join(lines, "\n"))
	}

	// Not found
	code, _, errOut = execRoutes(t, routes, "check", "/nope")
	if code != console.CodeError || !strings.Contains(errOut, "did not match") {
		t.Fatalf("routes check /nope = %d, err=%q", code, errOut)
	}
}

// Ports: Command/RoutesCommandTest::testGenerareHelp, Command/RoutesCommandTest::testGenerateNoPassArgs, Command/RoutesCommandTest::testGeneratePassedArguments, Command/RoutesCommandTest::testGenerateBoolParams, Command/RoutesCommandTest::testGenerateNameWithColon, Command/RoutesCommandTest::testGenerateMissing
func TestRoutesGenerateCommand(t *testing.T) {
	routes := testAppRoutes(t)
	b := routing.NewRouteBuilder(routes, "/", nil)
	b.Connect("/example/update", map[string]string{"controller": "Example", "action": "update"}, routing.RouteOptions{Name: "example:update"})

	// Help
	code, lines, errOut := execRoutes(t, routes, "generate", "-h")
	if code != console.CodeSuccess || errOut != "" || !strings.Contains(strings.Join(lines, "\n"), "Check a routing array") {
		t.Fatalf("routes generate -h = %d, err=%q, out=%v", code, errOut, lines)
	}

	// No pass args
	code, lines, errOut = execRoutes(t, routes, "generate", "controller:Articles", "action:index")
	if code != console.CodeSuccess || errOut != "" || !strings.Contains(strings.Join(lines, "\n"), "> /app/articles") {
		t.Fatalf("generate index = %d, err=%q, out=%v", code, errOut, lines)
	}

	// Passed arguments
	code, lines, errOut = execRoutes(t, routes, "generate", "controller:Articles", "action:view", "2", "3")
	if code != console.CodeSuccess || errOut != "" || !strings.Contains(strings.Join(lines, "\n"), "> /app/articles/view/2/3") {
		t.Fatalf("generate view 2 3 = %d, err=%q, out=%v", code, errOut, lines)
	}

	// Bool params (_https:true _host:example.com)
	code, lines, errOut = execRoutes(t, routes, "generate", "controller:Articles", "action:index", "_https:true", "_host:example.com")
	if code != console.CodeSuccess || errOut != "" || !strings.Contains(strings.Join(lines, "\n"), "> https://example.com/app/articles") {
		t.Fatalf("generate bool = %d, err=%q, out=%v", code, errOut, lines)
	}

	// Route name containing colon
	code, lines, errOut = execRoutes(t, routes, "generate", "_name:example:update")
	if code != console.CodeSuccess || errOut != "" || !strings.Contains(strings.Join(lines, "\n"), "> /example/update") {
		t.Fatalf("generate _name = %d, err=%q, out=%v", code, errOut, lines)
	}

	// Missing route
	code, _, errOut = execRoutes(t, routes, "generate", "plugin:Derp", "controller:Derp")
	if code != console.CodeError || !strings.Contains(errOut, "do not match") {
		t.Fatalf("generate missing = %d, err=%q", code, errOut)
	}
}
