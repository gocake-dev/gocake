package consoleguide

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

func TestConsoleGuideSamples(t *testing.T) {
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)
	code, err := console.NewCommandRunner(App{}, "cake").Run(context.Background(), []string{"cake", "greet", "Ada", "--loud"}, io)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("code=%d err=%v", code, err)
	}
	if got := strings.Join(out.Messages(), "\n"); !strings.Contains(got, "Hello, Ada!") {
		t.Fatalf("output = %q", got)
	}
	if DevCSRFMiddleware() == nil {
		t.Fatal("expected non-nil DevCSRFMiddleware")
	}
	reg := RegisterDefaultCommands(console.NewCommandCollection(), nil, nil, nil)
	if !reg.Has("inspect") || !reg.Has("greet") {
		t.Fatalf("unexpected registered commands: %v", reg.Keys())
	}
}
