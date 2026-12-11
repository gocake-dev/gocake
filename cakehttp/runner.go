package cakehttp

import (
	"context"
	"net/http"
)

// Runner executes a MiddlewareQueue against a ServerRequest and optional
// fallback Handler, porting CakePHP's Http\Runner. When OnRequest is set,
// it is called with the current ServerRequest before each middleware and the
// fallback handler (mirroring Router::setRequest($request)).
type Runner struct {
	OnRequest func(*ServerRequest)
}

// NewRunner returns a Runner with an optional per-step request context hook.
func NewRunner(onRequest ...func(*ServerRequest)) *Runner {
	r := &Runner{}
	if len(onRequest) > 0 {
		r.OnRequest = onRequest[0]
	}
	return r
}

// Run passes req through queue and then to fallback. If queue is exhausted
// with no fallback, a 500 response is returned.
func (r *Runner) Run(queue *MiddlewareQueue, req *ServerRequest, fallback Handler) (*Response, error) {
	ctx := context.Background()
	if req != nil {
		ctx = req.Context()
	}
	resolved := make([]Middleware, len(queue.entries))
	for i := range queue.entries {
		m, err := queue.resolveEntry(ctx, i)
		if err != nil {
			return nil, err
		}
		resolved[i] = m
	}
	return runnerStep{
		queue:     resolved,
		fallback:  fallback,
		onRequest: r.OnRequest,
	}.Handle(req)
}

type runnerStep struct {
	queue     []Middleware
	next      int
	fallback  Handler
	onRequest func(*ServerRequest)
}

func (s runnerStep) Handle(req *ServerRequest) (*Response, error) {
	if s.onRequest != nil {
		s.onRequest(req)
	}
	if s.next < len(s.queue) {
		m := s.queue[s.next]
		s.next++
		return m.Process(req, s)
	}
	if s.fallback != nil {
		return s.fallback.Handle(req)
	}
	resp := NewResponse().SetStatus(http.StatusInternalServerError)
	resp.SetBody("Middleware queue was exhausted without returning a response " +
		"and no fallback request handler was set for Runner")
	return resp, nil
}
