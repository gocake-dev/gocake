package cakehttp_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// failingBody returns err on its first Read.
type failingBody struct{ err error }

func (b failingBody) Read([]byte) (int, error) { return 0, b.err }

var errMalformedChunk = errors.New("invalid byte in chunk length")

// A body that cannot be read is the client's fault whatever the reason:
// ReadServerRequest (a form) and BodyParserMiddleware (JSON) answer 400
// wrapping the cause. Only the body limit (413) and a cancelled context
// are passed on as they are.
func TestUnreadableBodyIsABadRequest(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Body = io.NopCloser(failingBody{errMalformedChunk})
	_, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
	if cakehttp.ErrorStatus(err) != http.StatusBadRequest || !errors.Is(err, errMalformedChunk) {
		t.Errorf("ReadServerRequest: %v (status %d), want a 400 wrapping the cause", err, cakehttp.ErrorStatus(err))
	}

	mw := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{})
	r = httptest.NewRequest(http.MethodPost, "/", nil)
	r.Header.Set("Content-Type", "application/json")
	r.Body = io.NopCloser(failingBody{errMalformedChunk})
	_, err = mw.Process(cakehttp.NewServerRequest(r), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		t.Error("the handler ran on an unreadable body")
		return cakehttp.NewResponse(), nil
	}))
	if cakehttp.ErrorStatus(err) != http.StatusBadRequest || !errors.Is(err, errMalformedChunk) {
		t.Errorf("BodyParserMiddleware: %v (status %d), want a 400 wrapping the cause", err, cakehttp.ErrorStatus(err))
	}

	for _, cause := range []error{&http.MaxBytesError{Limit: 1}, context.Canceled, fmt.Errorf("read: %w", context.DeadlineExceeded)} {
		r = httptest.NewRequest(http.MethodPost, "/", nil)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Body = io.NopCloser(failingBody{cause})
		_, err = cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
		if _, isHTTP := errors.AsType[*cakehttp.HTTPError](err); isHTTP || !errors.Is(err, cause) {
			t.Errorf("%v became %v, want it passed on as it is", cause, err)
		}
	}
}

// lockedBuffer is a log destination safe to read while the server writes.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A chunked body with an invalid chunk length, sent over a real
// connection, answers 400 and is not logged at error level: any client
// can send one, and logging it as the server's fault would let it flood
// the logs and the alerts that watch them.
func TestMalformedChunkedBodyOverTheWireIsA400WithoutAnErrorLog(t *testing.T) {
	logs := &lockedBuffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	for _, contentType := range []string{"application/x-www-form-urlencoded", "application/json"} {
		app := appFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			return cakehttp.NewResponse(), nil
		}, cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}))
		ts := httptest.NewServer(cakehttp.NewServer(app, cakehttp.ServerConfig{}, logger))
		conn, err := net.Dial("tcp", ts.Listener.Addr().String())
		if err != nil {
			ts.Close()
			t.Fatal(err)
		}
		_, err = io.WriteString(conn, "POST / HTTP/1.1\r\nHost: x\r\nContent-Type: "+contentType+
			"\r\nTransfer-Encoding: chunked\r\n\r\nzz\r\nab\r\n0\r\n\r\n")
		if err != nil {
			t.Fatal(err)
		}
		res, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		_ = conn.Close()
		ts.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", contentType, res.StatusCode)
		}
	}
	if strings.Contains(logs.String(), "level=ERROR") {
		t.Errorf("a client's malformed body was logged as an error:\n%s", logs.String())
	}
}
