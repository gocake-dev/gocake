package mailersamples

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gocake-dev/gocake/mailer"
)

func TestMailerSamples(t *testing.T) {
	res, err := SendWelcome(context.Background(), "ada@example.com", "Ada")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Headers, "ada@example.com") || !strings.Contains(res.Message, "Thanks for signing up, Ada.") {
		t.Fatalf("unexpected delivery result: %+v", res)
	}

	// HTTP transport success and retry classification sample.
	var statusCode atomic.Int32
	statusCode.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer re_test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		code := int(statusCode.Load())
		w.WriteHeader(code)
		if code == http.StatusOK {
			_, _ = w.Write([]byte(`{"id":"re_sample_1"}`))
		} else {
			_, _ = w.Write([]byte(`{"message":"rate limited"}`))
		}
	}))
	defer srv.Close()

	res2, retryable, err := SendViaResend(context.Background(), srv.URL, "re_test", "ada@example.com", "Ada")
	if err != nil || retryable || res2.Extra["id"] != "re_sample_1" {
		t.Fatalf("SendViaResend = (%+v, %v, %v)", res2, retryable, err)
	}

	statusCode.Store(http.StatusTooManyRequests)
	_, retryable, err = SendViaResend(context.Background(), srv.URL, "re_test", "ada@example.com", "Ada")
	if !retryable || !errors.Is(err, mailer.ErrHTTPTransport) {
		t.Fatalf("expected retryable HTTPTransportError, got retryable=%v err=%v", retryable, err)
	}

	// DSN configuration sample.
	store := mailer.NewTransportFactoryStore()
	if err := ConfigureHTTPTransports(store); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"resend", "sendgrid", "postmark", "memory"} {
		if _, err := store.Get(name); err != nil {
			t.Fatalf("store.Get(%q): %v", name, err)
		}
	}

	// MemoryTransport assertions sample.
	VerifyWelcomeEmail(t)
}
