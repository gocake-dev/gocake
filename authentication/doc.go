// Package authentication ports the CakePHP Authentication plugin: password
// hashers, the Password identifier with its ORM resolver, the Form and
// Session authenticators, the AuthenticationService, its middleware and
// the controller component (see specs/authentication.md).
//
// An application builds a Service for each request in a ServiceProvider
// and adds the middleware after routing:
//
//	queue.Add(authentication.NewMiddleware(func(req *cakehttp.ServerRequest) *authentication.Service { ... }))
package authentication
