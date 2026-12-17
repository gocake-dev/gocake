package cakehttp_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func TestBindJSON(t *testing.T) {
	type payload struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}

	t.Run("decodes valid JSON body", func(t *testing.T) {
		hr := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(`{"name":"Ada","count":3}`))
		hr.Header.Set("Content-Type", "application/json")
		req := cakehttp.NewServerRequest(hr)
		got, err := cakehttp.BindJSON[payload](req)
		if err != nil {
			t.Fatalf("BindJSON error = %v", err)
		}
		if got.Name != "Ada" || got.Count != 3 {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("works faithfully after BodyParserMiddleware for objects, empty object, slices, and scalars", func(t *testing.T) {
		mw := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{})

		// Populated object
		hr := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(`{"name":"Grace","count":5}`))
		hr.Header.Set("Content-Type", "application/json")
		_, err := mw.Process(cakehttp.NewServerRequest(hr), cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			got, derr := cakehttp.BindJSON[payload](r)
			if derr != nil || got.Name != "Grace" || got.Count != 5 {
				t.Fatalf("object bind: got=%+v err=%v", got, derr)
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatal(err)
		}

		// Empty object {} must NOT fail as ErrEmptyJSONBody
		hrEmptyObj := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(`{}`))
		hrEmptyObj.Header.Set("Content-Type", "application/json")
		_, err = mw.Process(cakehttp.NewServerRequest(hrEmptyObj), cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			got, derr := cakehttp.BindJSON[payload](r)
			if derr != nil || got.Name != "" || got.Count != 0 {
				t.Fatalf("empty object bind: got=%+v err=%v", got, derr)
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatal(err)
		}

		// Top-level JSON slice [1,2] must NOT turn into {"0":1,"1":2}
		hrSlice := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(`[1,2]`))
		hrSlice.Header.Set("Content-Type", "application/json")
		_, err = mw.Process(cakehttp.NewServerRequest(hrSlice), cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			got, derr := cakehttp.BindJSON[[]int](r)
			if derr != nil || len(got) != 2 || got[0] != 1 || got[1] != 2 {
				t.Fatalf("slice bind: got=%+v err=%v", got, derr)
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatal(err)
		}

		// Oversized body after BodyParserMiddleware must still return 413 against BindJSON limit
		hrBig := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(`{"name":"`+strings.Repeat("x", 64)+`"}`))
		hrBig.Header.Set("Content-Type", "application/json")
		_, err = mw.Process(cakehttp.NewServerRequest(hrBig), cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			_, derr := cakehttp.BindJSON[payload](r, cakehttp.WithMaxBodyBytes(32))
			if !errors.Is(derr, cakehttp.ErrJSONBodyTooLarge) || cakehttp.ErrorStatus(derr) != http.StatusRequestEntityTooLarge {
				t.Fatalf("expected 413 ErrJSONBodyTooLarge, got status=%d err=%v", cakehttp.ErrorStatus(derr), derr)
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("enforces bounded read without reading entire oversized stream", func(t *testing.T) {
		cr := &countingReader{r: strings.NewReader(`{"name":"` + strings.Repeat("a", 4096) + `"}`)}
		hr := httptest.NewRequest(http.MethodPost, "/items", cr)
		req := cakehttp.NewServerRequest(hr)
		_, err := cakehttp.BindJSON[payload](req, cakehttp.WithMaxBodyBytes(32))
		if !errors.Is(err, cakehttp.ErrJSONBodyTooLarge) {
			t.Fatalf("err = %v, want ErrJSONBodyTooLarge", err)
		}
		if cakehttp.ErrorStatus(err) != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", cakehttp.ErrorStatus(err))
		}
		if cr.n > 64 {
			t.Fatalf("expected bounded read <= 64 bytes, read %d bytes", cr.n)
		}
	})

	t.Run("rejects unknown fields with HTTP 400", func(t *testing.T) {
		hr := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(`{"name":"Ada","extra":true}`))
		req := cakehttp.NewServerRequest(hr)
		_, err := cakehttp.BindJSON[payload](req, cakehttp.WithDisallowUnknownFields())
		if err == nil || cakehttp.ErrorStatus(err) != http.StatusBadRequest {
			t.Fatalf("expected 400 error for unknown field, got status=%d err=%v", cakehttp.ErrorStatus(err), err)
		}
	})

	t.Run("rejects empty body with HTTP 400", func(t *testing.T) {
		hr := httptest.NewRequest(http.MethodPost, "/items", nil)
		req := cakehttp.NewServerRequest(hr)
		_, err := cakehttp.BindJSON[payload](req)
		if !errors.Is(err, cakehttp.ErrEmptyJSONBody) || cakehttp.ErrorStatus(err) != http.StatusBadRequest {
			t.Fatalf("expected 400 ErrEmptyJSONBody, got status=%d err=%v", cakehttp.ErrorStatus(err), err)
		}
	})
}

func TestPreferredType_RFC9110Fixes(t *testing.T) {
	tests := []struct {
		name   string
		accept string
		want   string
	}{
		{name: "case insensitive media type", accept: "Application/JSON", want: "application/json"},
		{name: "q=0.0 refused", accept: "application/json;q=0.0", want: ""},
		{name: "q=0.000 refused", accept: "application/json;q=0.000", want: ""},
		{name: "uppercase Q=0 refused", accept: "application/json;Q=0", want: ""},
		{name: "param ending in q= not treated as quality", accept: "text/html;seq=0, application/json;q=0.5", want: "text/html"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hr := httptest.NewRequest(http.MethodGet, "/", nil)
			hr.Header.Set("Accept", tc.accept)
			got := cakehttp.PreferredType(cakehttp.NewServerRequest(hr), "application/json", "text/html")
			if got != tc.want {
				t.Errorf("PreferredType(%q) = %q, want %q", tc.accept, got, tc.want)
			}
		})
	}

	hr := httptest.NewRequest(http.MethodGet, "/", nil)
	hr.Header.Set("Accept", "Application/JSON")
	if !cakehttp.WantsJSONError(hr) {
		t.Error("WantsJSONError should match Application/JSON case-insensitively")
	}
}
