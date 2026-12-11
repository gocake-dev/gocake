package command

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

type helloApp struct{}

func (helloApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue { return q }

func (helloApp) Handle(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return cakehttp.NewResponse().SetBody("hello"), nil
}

func newServerCommand(env map[string]string) *ServerCommand {
	c := NewServerCommand(helloApp{})
	c.LookupEnv = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	c.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	return c
}

// syncOutput is a StubOutput that the server goroutine may write while the
// test reads it.
type syncOutput struct {
	mu sync.Mutex
	*consoletest.StubOutput
}

func (s *syncOutput) WriteLines(lines []string, newlines int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.StubOutput.WriteLines(lines, newlines)
}

func (s *syncOutput) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Output()
}

// The command's options are -H/--host and -p/--port, with CakePHP's
// defaults.
//
// Ports: Command/ServerCommandTest::testGetOptionParser
func TestServerCommandOptions(t *testing.T) {
	p := console.CommandOptionParser(newServerCommand(nil))
	for name, want := range map[string][2]string{"host": {"H", "localhost"}, "port": {"p", "8765"}} {
		o, ok := p.Option(name)
		if !ok || o.Short() != want[0] || o.DefaultValue() != want[1] {
			t.Errorf("option %s: %+v", name, o)
		}
	}
}

// `cake server` serves the application on the given address until its
// context is cancelled (SIGTERM), and then exits with success.
func TestServerCommandServesUntilCancelled(t *testing.T) {
	out := &syncOutput{StubOutput: consoletest.NewStubOutput()}
	io := console.NewConsoleIo(out, consoletest.NewStubOutput(), consoletest.NewStubInput())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() {
		code, _ := console.RunCommand(ctx, newServerCommand(nil), []string{"-H", "127.0.0.1", "-p", "0"}, io)
		done <- code
	}()
	var url string
	re := regexp.MustCompile(`running at (http://[^ ]+/)`)
	for deadline := time.Now().Add(10 * time.Second); url == "" && time.Now().Before(deadline); {
		if m := re.FindStringSubmatch(out.text()); m != nil {
			url = m[1]
		}
		time.Sleep(10 * time.Millisecond)
	}
	if url == "" {
		t.Fatalf("no address printed: %s", out.text())
	}
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := readAll(resp)
	if string(b) != "hello" {
		t.Errorf("body = %q", b)
	}
	cancel()
	select {
	case code := <-done:
		if code != console.CodeSuccess {
			t.Errorf("exit code = %d", code)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the server did not stop")
	}
}

func readAll(resp *http.Response) ([]byte, error) {
	defer func() { _ = resp.Body.Close() }()
	return io.ReadAll(resp.Body)
}

// Bad input is reported and exits with an error, not a panic or a server
// on a surprising port.
func TestServerCommandInvalidInput(t *testing.T) {
	for _, c := range []struct {
		args []string
		env  map[string]string
		want string
	}{
		{[]string{"-p", "http"}, nil, "Invalid port `http`"},
		{[]string{"-p", "70000"}, nil, "Invalid port `70000`"},
		{[]string{"-p", "0"}, map[string]string{"MAX_REQUEST_BODY": "lots"}, "MAX_REQUEST_BODY"},
	} {
		errOut := consoletest.NewStubOutput()
		io := console.NewConsoleIo(consoletest.NewStubOutput(), errOut, consoletest.NewStubInput())
		code, err := console.RunCommand(context.Background(), newServerCommand(c.env), c.args, io)
		if code != console.CodeError || err != nil || !strings.Contains(strings.Join(errOut.Messages(), "\n"), c.want) {
			t.Errorf("%v: code %d, err %v, output %v", c.args, code, err, errOut.Messages())
		}
	}
}
