package cakehttp

import (
	"context"

	"github.com/gocake-dev/gocake/core"
)

// DefaultContainerAttribute is the ServerRequest attribute name under which
// BaseApplication and Server attach the application's DI container.
const DefaultContainerAttribute = "container"

type containerContextKey struct{}

// WithContainerContext returns a child context carrying container c.
func WithContainerContext(ctx context.Context, c *core.Container) context.Context {
	if ctx == nil || c == nil {
		return ctx
	}
	return context.WithValue(ctx, containerContextKey{}, c)
}

// ContainerFromContext returns the DI container stored in ctx via
// WithContainerContext or WithContainer, or nil when absent.
func ContainerFromContext(ctx context.Context) *core.Container {
	if ctx == nil {
		return nil
	}
	c, _ := ctx.Value(containerContextKey{}).(*core.Container)
	return c
}

// WithContainer attaches c to req as both the DefaultContainerAttribute request
// attribute and a request context value so middleware, controllers, scaffold
// hooks, and view cells can resolve services without package-level globals.
func WithContainer(req *ServerRequest, c *core.Container) *ServerRequest {
	if req == nil || c == nil {
		return req
	}
	return req.
		WithAttribute(DefaultContainerAttribute, c).
		WithContext(WithContainerContext(req.Context(), c))
}

// ContainerFromRequest returns the DI container attached to req (checking
// DefaultContainerAttribute first, then req.Context()), or nil when absent.
func ContainerFromRequest(req *ServerRequest) *core.Container {
	if req == nil {
		return nil
	}
	if raw, ok := req.Attribute(DefaultContainerAttribute); ok {
		if c, ok := raw.(*core.Container); ok && c != nil {
			return c
		}
	}
	return ContainerFromContext(req.Context())
}
