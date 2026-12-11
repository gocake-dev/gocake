package authorization

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrServiceReused is returned by AuthorizationMiddleware when the same
// AuthorizationService instance is reused across multiple requests.
var ErrServiceReused = errors.New("authorization: AuthorizationService cannot be reused across requests")

// ErrMissingService is returned when a request does not carry an authorization
// Service in its configured request attribute.
var ErrMissingService = errors.New("authorization: the request does not contain the authorization service attribute")

// ErrMissingQueryRepository is returned by OrmResolver when a query has no
// repository attached.
var ErrMissingQueryRepository = errors.New("authorization: no repository set for the query")

// ErrInvalidIdentity is returned when a request's identity attribute or a
// custom identity decorator yields a value that does not satisfy Identity.
var ErrInvalidIdentity = errors.New("authorization: invalid identity")

// AuthorizationError marks errors produced by authorization checks so
// AuthorizationMiddleware and RequestAuthorizationMiddleware can route them
// through an UnauthorizedHandler while letting unrelated errors pass through.
type AuthorizationError interface {
	error
	authorizationError()
}

// isAuthorizationError reports whether err or any wrapped error is an AuthorizationError.
func isAuthorizationError(err error) bool {
	var authErr AuthorizationError
	return errors.As(err, &authErr)
}

// Error is a general authorization error (CakePHP's Authorization\Exception\Exception).
type Error struct {
	Message string
	Code    int
}

// Error implements error.
func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "authorization error"
}

// StatusCode returns the HTTP status code for the error, defaulting to 500.
func (e *Error) StatusCode() int {
	if e.Code > 0 {
		return e.Code
	}
	return http.StatusInternalServerError
}

func (*Error) authorizationError() {}

// ForbiddenError retains the policy decision so a handler can inspect the reason
// access was denied (CakePHP's ForbiddenException).
type ForbiddenError struct {
	Action   string
	Resource any
	Result   Result
}

// Error implements error.
func (e *ForbiddenError) Error() string {
	return fmt.Sprintf("identity is not authorized to perform `%s` on `%s`", e.Action, resourceName(e.Resource))
}

// StatusCode returns 403 Forbidden (cakehttp.StatusCoder).
func (*ForbiddenError) StatusCode() int { return http.StatusForbidden }

func (*ForbiddenError) authorizationError() {}

// AuthorizationRequiredError is returned by AuthorizationMiddleware when a
// request completes without performing any authorization check
// (CakePHP's AuthorizationRequiredException).
type AuthorizationRequiredError struct {
	URL string
}

// Error implements error.
func (e *AuthorizationRequiredError) Error() string {
	return fmt.Sprintf("the request to `%s` did not apply any authorization checks", e.URL)
}

// StatusCode returns 500 Internal Server Error (cakehttp.StatusCoder).
func (*AuthorizationRequiredError) StatusCode() int { return http.StatusInternalServerError }

func (*AuthorizationRequiredError) authorizationError() {}

// MissingIdentityError indicates that no identity was present in the configured
// request attribute (CakePHP's MissingIdentityException).
type MissingIdentityError struct {
	Attribute string
}

// Error implements error.
func (e *MissingIdentityError) Error() string {
	return fmt.Sprintf("identity is not present in `%s` request attribute", e.Attribute)
}

// StatusCode returns 403 Forbidden (cakehttp.StatusCoder).
func (*MissingIdentityError) StatusCode() int { return http.StatusForbidden }

func (*MissingIdentityError) authorizationError() {}

// MissingMethodError identifies a policy that does not define the requested
// action or scope (CakePHP's MissingMethodException).
type MissingMethodError struct {
	Action string
	Policy Policy
	Scope  bool
}

// Error implements error.
func (e *MissingMethodError) Error() string {
	prefix := "can"
	if e.Scope {
		prefix = "scope"
	}
	action := e.Action
	if first, n := utf8.DecodeRuneInString(action); n > 0 {
		action = strings.Join([]string{string(unicode.ToUpper(first)), action[n:]}, "")
	}
	return fmt.Sprintf("method `%s%s` for invoking action `%s` has not been defined in `%T`", prefix, action, e.Action, e.Policy)
}

// StatusCode returns 500 Internal Server Error (cakehttp.StatusCoder).
func (*MissingMethodError) StatusCode() int { return http.StatusInternalServerError }

func (*MissingMethodError) authorizationError() {}

func resourceName(resource any) string {
	switch v := resource.(type) {
	case string:
		return v
	case reflect.Type:
		return v.String()
	default:
		return fmt.Sprintf("%T", resource)
	}
}
