package cakehttp_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// named is a comparable middleware for ordering checks.
type named struct{ name string }

func (n named) Process(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
	return next.Handle(req)
}

func newRequest() *cakehttp.ServerRequest {
	return cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))
}

// Ports: Http/MiddlewareQueueTest::testConstructorAddingMiddleware, Http/MiddlewareQueueTest::testAddReturn, Http/MiddlewareQueueTest::testAddOrdering, Http/MiddlewareQueueTest::testPrependReturn, Http/MiddlewareQueueTest::testPrependOrdering
//
// The order of the queue is the order requests pass through it, so Add and
// Prepend must put middleware exactly where they say.
func TestMiddlewareQueueOrdering(t *testing.T) {
	one, two := named{"one"}, named{"two"}
	if q := cakehttp.NewMiddlewareQueue(one); q.Count() != 1 || q.All()[0] != one {
		t.Errorf("constructor: %v", q.All())
	}
	q := cakehttp.NewMiddlewareQueue()
	if q.Add(one) != q || q.Count() != 1 {
		t.Fatal("Add should return the queue")
	}
	q.Add(two)
	if !reflect.DeepEqual(q.All(), []cakehttp.Middleware{one, two}) {
		t.Errorf("Add order = %v", q.All())
	}
	q = cakehttp.NewMiddlewareQueue().Add(one)
	if q.Prepend(two) != q || q.Count() != 2 {
		t.Fatal("Prepend should return the queue")
	}
	if !reflect.DeepEqual(q.All(), []cakehttp.Middleware{two, one}) {
		t.Errorf("Prepend order = %v", q.All())
	}
}

var (
	ok = cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		return next.Handle(req.WithAttribute("ok", true))
	})
	errBad = errors.New("a bad thing")
	fail   = cakehttp.MiddlewareFunc(func(*cakehttp.ServerRequest, cakehttp.Handler) (*cakehttp.Response, error) {
		return nil, errBad
	})
)

// Ports: Http/RunnerTest::testRunSingle
//
// A queue without a fallback handler still answers, with a 500 that says
// why, rather than a nil response.
func TestRunSingle(t *testing.T) {
	resp, err := cakehttp.NewMiddlewareQueue(ok).Run(newRequest(), nil)
	if err != nil || resp == nil || resp.StatusCode() != http.StatusInternalServerError {
		t.Fatalf("Run = %v, %v", resp, err)
	}
}

// Ports: Http/RunnerTest::testRunSequencing
//
// Middleware run in queue order, each seeing what the ones before it
// attached to the request.
func TestRunSequencing(t *testing.T) {
	var log []string
	step := func(name string) cakehttp.Middleware {
		return cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
			log = append(log, name)
			return next.Handle(req)
		})
	}
	q := cakehttp.NewMiddlewareQueue().Add(step("one"), step("two"), ok, step("three"))
	resp, err := q.Run(newRequest(), cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		if v, _ := req.Attribute("ok"); v != true {
			t.Error("the attribute set by a middleware did not reach the handler")
		}
		return cakehttp.NewResponse(), nil
	}))
	if err != nil || resp.StatusCode() != http.StatusOK {
		t.Fatalf("Run = %v, %v", resp, err)
	}
	if !reflect.DeepEqual(log, []string{"one", "two", "three"}) {
		t.Errorf("log = %v", log)
	}
}

// Ports: Http/RunnerTest::testRunExceptionInMiddleware
//
// An error from a middleware comes back out of Run unchanged.
func TestRunErrorInMiddleware(t *testing.T) {
	_, err := cakehttp.NewMiddlewareQueue(ok, fail).Run(newRequest(), nil)
	if !errors.Is(err, errBad) {
		t.Fatalf("err = %v", err)
	}
}
