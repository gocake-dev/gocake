package cakehttp_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

func TestRequestIDMiddlewareGenerationTrustSanitizationAndSlog(t *testing.T) {
	// 1. Default ignores incoming X-Request-ID and generates a fresh UUID.
	mwDefault := cakehttp.NewRequestIDMiddleware(cakehttp.RequestIDConfig{})
	var ctxID, attrID string
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	next := cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		ctxID = cakehttp.RequestID(req.Context())
		if v, ok := req.Attribute("requestId"); ok {
			attrID, _ = v.(string)
		}
		logger.Info("handled", cakehttp.RequestIDLogAttr(req.Context()))
		return cakehttp.NewResponse().SetStatus(http.StatusOK), nil
	})

	hr := httptest.NewRequest(http.MethodGet, "/items", nil)
	hr.Header.Set("X-Request-ID", "client-supplied-123")
	resp, err := mwDefault.Process(cakehttp.NewServerRequest(hr), next)
	if err != nil {
		t.Fatal(err)
	}
	if ctxID == "" || ctxID == "client-supplied-123" || len(ctxID) != 36 {
		t.Fatalf("expected generated UUID, got %q", ctxID)
	}
	if attrID != ctxID || resp.Header().Get("X-Request-ID") != ctxID {
		t.Fatalf("mismatch ctx=%q attr=%q hdr=%q", ctxID, attrID, resp.Header().Get("X-Request-ID"))
	}
	if !strings.Contains(logBuf.String(), `"request_id":"`+ctxID+`"`) {
		t.Errorf("slog output missing request_id: %s", logBuf.String())
	}

	// 2. TrustIncoming accepts valid sanitized ASCII ID.
	mwTrust := cakehttp.NewRequestIDMiddleware(cakehttp.RequestIDConfig{
		TrustIncoming: true,
		MaxLength:     32,
	})
	hr2 := httptest.NewRequest(http.MethodGet, "/items", nil)
	hr2.Header.Set("X-Request-ID", "trace_01:abc-9.x")
	resp2, err := mwTrust.Process(cakehttp.NewServerRequest(hr2), next)
	if err != nil {
		t.Fatal(err)
	}
	if ctxID != "trace_01:abc-9.x" || resp2.Header().Get("X-Request-ID") != "trace_01:abc-9.x" {
		t.Fatalf("expected trusted incoming ID, got ctx=%q hdr=%q", ctxID, resp2.Header().Get("X-Request-ID"))
	}

	// 3. TrustIncoming rejects unsafe characters and overlong values.
	for _, bad := range []string{
		"bad\r\nInjected: yes",
		"bad<script>",
		"has spaces",
		strings.Repeat("a", 33),
	} {
		hrBad := httptest.NewRequest(http.MethodGet, "/items", nil)
		hrBad.Header.Set("X-Request-ID", bad)
		respBad, err := mwTrust.Process(cakehttp.NewServerRequest(hrBad), next)
		if err != nil {
			t.Fatal(err)
		}
		if ctxID == bad || len(ctxID) != 36 || respBad.Header().Get("X-Request-ID") != ctxID {
			t.Fatalf("bad input %q was not replaced with fresh UUID: got %q", bad, ctxID)
		}
	}
}
