package testsuite_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/testsuite"
)

type greetCommand struct {
	console.BaseCommand
	container *core.Container
}

func (g *greetCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	p.AddOption(console.OptionConfig{Name: "prefix", Default: "Hello"})
	p.AddArgument(console.ArgumentConfig{Name: "name"})
	return p
}

func (g *greetCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	if g.container != nil && g.container.Has("greeting") {
		if v, err := g.container.Get(ctx, "greeting"); err == nil {
			io.Out(v.(string))
			return console.CodeSuccess, nil
		}
	}
	name, _ := args.Argument("name")
	if name == "ask" {
		reply, err := io.Ask("Who are you?", "")
		if err != nil {
			return console.CodeError, err
		}
		io.Out("Hi " + reply)
		return console.CodeSuccess, nil
	}
	if name == "table" {
		io.Out("ID   | Name    | Role")
		io.Out("1    | Alice   | Admin")
		return console.CodeSuccess, nil
	}
	if name == "fail" {
		io.Err("Something went wrong")
		return console.CodeError, nil
	}
	if name == "abort" {
		return 0, io.Abort("Stopped early", 2)
	}
	prefix, _ := args.Option("prefix")
	io.Out(prefix + " " + name)
	return console.CodeSuccess, nil
}

type testConsoleApp struct {
	container *core.Container
}

func (a *testConsoleApp) Container() *core.Container { return a.container }

func (a *testConsoleApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.Add("greet", &greetCommand{container: a.container})
}

func TestCommandStringToArgs(t *testing.T) {
	got := testsuite.CommandStringToArgs(`command --something=nothing --with-spaces="quote me on that" 'quoted \"arg\"'`)
	want := []string{"command", "--something=nothing", "--with-spaces=quote me on that", `quoted \"arg\"`}
	if !slices.Equal(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}

	gotJSON := testsuite.CommandStringToArgs(`   --json='{"key":"\"val\"","this":true}'`)
	wantJSON := []string{`--json={"key":"\"val\"","this":true}`}
	if !slices.Equal(gotJSON, wantJSON) {
		t.Fatalf("got %#v, want %#v", gotJSON, wantJSON)
	}
}

func TestConsoleIntegrationTestAssertions(t *testing.T) {
	ctx := context.Background()
	app := &testConsoleApp{container: core.NewContainer(nil)}
	ct := testsuite.NewConsoleIntegrationTest(t, app)

	if err := ct.Exec(ctx, `greet --prefix="Welcome" World`); err != nil {
		t.Fatalf("Exec greet: %v", err)
	}
	ct.AssertExitSuccess()
	ct.AssertExitCode(0)
	ct.AssertOutputContains("Welcome World")
	ct.AssertOutputNotContains("Goodbye")
	ct.AssertOutputRegExp(`/welcome\s+world/i`)
	ct.AssertErrorEmpty()

	// Table row assertion.
	if err := ct.Exec(ctx, "greet table"); err != nil {
		t.Fatalf("Exec table: %v", err)
	}
	ct.AssertExitSuccess()
	ct.AssertOutputContainsRow([]string{"1", "Alice", "Admin"})

	// Interactive input.
	if err := ct.Exec(ctx, "greet ask", "Bob"); err != nil {
		t.Fatalf("Exec ask: %v", err)
	}
	ct.AssertExitSuccess()
	ct.AssertOutputContains("Hi Bob")

	// Missing input reports the question asked.
	if err := ct.Exec(ctx, "greet ask"); err == nil || !strings.Contains(err.Error(), "Who are you?") {
		t.Fatalf("expected missing input error with question, got %v", err)
	}

	// Error exit code & stderr assertions.
	if err := ct.Exec(ctx, "greet fail"); err != nil {
		t.Fatalf("Exec fail: %v", err)
	}
	ct.AssertExitError()
	ct.AssertErrorContains("Something went wrong")
	ct.AssertErrorRegExp("wrong$")
	ct.AssertOutputEmpty()

	// StopError exit code.
	if err := ct.Exec(ctx, "greet abort"); err != nil {
		t.Fatalf("Exec abort: %v", err)
	}
	ct.AssertExitCode(2)

	// MockService overrides container dependency.
	ct.MockService("greeting", "Mocked greeting!")
	if err := ct.Exec(ctx, "greet ignored"); err != nil {
		t.Fatalf("Exec mocked: %v", err)
	}
	ct.AssertOutputContains("Mocked greeting!")
	ct.RemoveMockService("greeting")

	// Verify failure messages via spyTB on a fresh app.
	spy := newSpyTB(t)
	ctFail := testsuite.NewConsoleIntegrationTest(spy, &testConsoleApp{container: core.NewContainer(nil)})
	_ = ctFail.Exec(ctx, "greet fail")
	ctFail.AssertExitSuccess()
	requireFailure(t, spy, "matches exit code `1`")

	spy.reset()
	ctFail.AssertOutputContains("missing")
	requireFailure(t, spy, "is in output")

	spy.reset()
	ctFail.AssertErrorEmpty()
	requireFailure(t, spy, "error output is empty")
}

func TestMockClientAndStubResponse(t *testing.T) {
	ctx := context.Background()
	mc := testsuite.NewMockClient(t)
	mc.MockGet("https://api.example.com/items*", testsuite.NewStubResponse(200, map[string]string{"Content-Type": "application/json"}, `{"ok":true}`))
	mc.MockPost("https://api.example.com/submit", testsuite.NewStubResponse(201, nil, "created"), testsuite.WithHeaderMatch("X-Token", "secret"), testsuite.Once())
	mc.MockPut("https://api.example.com/items/1", testsuite.NewStubResponse(200, nil, "updated"))
	mc.MockPatch("https://api.example.com/items/1", testsuite.NewStubResponse(200, nil, "patched"))
	mc.MockDelete("https://api.example.com/items/1", testsuite.NewStubResponse(204, nil, ""))

	client := mc.Client()

	// GET with wildcard URL.
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.example.com/items?page=2", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != `{"ok":true}` || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("unexpected GET response: %d %q", resp.StatusCode, string(body))
	}

	// POST with header matcher and Once().
	postReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.example.com/submit", strings.NewReader("a=1"))
	postReq.Header.Set("X-Token", "secret")
	postResp, err := client.Do(postReq)
	if err != nil || postResp.StatusCode != 201 {
		t.Fatalf("POST: status=%v err=%v", postResp, err)
	}
	_ = postResp.Body.Close()

	// Second POST fails because stub was Once().
	postReq2, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.example.com/submit", nil)
	postReq2.Header.Set("X-Token", "secret")
	if _, err := client.Do(postReq2); !errors.Is(err, testsuite.ErrNoMockResponse) {
		t.Fatalf("expected ErrNoMockResponse on second Once() request, got %v", err)
	}

	// PUT, PATCH, DELETE.
	for _, tc := range []struct {
		method string
		code   int
	}{
		{http.MethodPut, 200},
		{http.MethodPatch, 200},
		{http.MethodDelete, 204},
	} {
		r, _ := http.NewRequestWithContext(ctx, tc.method, "https://api.example.com/items/1", nil)
		res, err := client.Do(r)
		if err != nil || res.StatusCode != tc.code {
			t.Fatalf("%s: got %v err=%v", tc.method, res, err)
		}
		_ = res.Body.Close()
	}

	if len(mc.Requests()) != 6 {
		t.Fatalf("expected 6 recorded requests, got %d", len(mc.Requests()))
	}

	direct := testsuite.NewClientResponse(202, map[string]string{"X-Test": "1"}, "accepted")
	if direct.StatusCode != 202 || direct.Header.Get("X-Test") != "1" {
		t.Fatalf("unexpected NewClientResponse: %+v", direct)
	}
	_ = direct.Body.Close()
}
