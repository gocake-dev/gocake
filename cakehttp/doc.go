// Package cakehttp is the port of CakePHP's Http package: the server request
// and response, the middleware queue and its runner, HTTP errors, and the
// Server that runs an application behind net/http.
//
// An application implements [Application]: it fills a [MiddlewareQueue] and
// handles the requests that reach the end of it (with a controller factory).
// [NewServer] wraps it in an [net/http.Handler] with request limits, and
// [Server.ListenAndServe] serves it until its context is cancelled.
package cakehttp
