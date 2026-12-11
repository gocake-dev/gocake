package cakehttp

import (
	"errors"
	"net/http"
)

// ErrNoResponse is the error of a handler that returned neither a
// response nor an error: a programming error, answered with a 500.
var ErrNoResponse = errors.New("the handler returned neither a response nor an error")

// StatusCoder is an error that knows the HTTP status it should produce,
// CakePHP's HttpErrorCodeInterface. Errors of other packages (a missing
// route, a missing controller) implement it so that the server answers
// with their status instead of 500.
type StatusCoder interface {
	error
	StatusCode() int
}

// HTTPError is an error with an HTTP status, CakePHP's HttpException. Its
// message is shown to the client.
type HTTPError struct {
	Code    int
	Message string
	// Headers are sent with the error page (HttpException::setHeaders),
	// such as a Set-Cookie that clears a bad cookie.
	Headers http.Header
}

// NewHTTPError returns an HTTPError. An empty message becomes the status
// text ("Not Found").
func NewHTTPError(code int, message string) *HTTPError {
	if message == "" {
		message = http.StatusText(code)
	}
	return &HTTPError{Code: code, Message: message}
}

// NewNotFoundError returns a 404 HTTPError (NotFoundException).
func NewNotFoundError(message string) *HTTPError {
	return NewHTTPError(http.StatusNotFound, message)
}

// NewForbiddenError returns a 403 HTTPError (ForbiddenException).
func NewForbiddenError(message string) *HTTPError {
	return NewHTTPError(http.StatusForbidden, message)
}

// NewBadRequestError returns a 400 HTTPError (BadRequestException).
func NewBadRequestError(message string) *HTTPError {
	return NewHTTPError(http.StatusBadRequest, message)
}

func (e *HTTPError) Error() string { return e.Message }

// StatusCode returns the HTTP status.
func (e *HTTPError) StatusCode() int { return e.Code }

// ErrorStatus returns the HTTP status for err: the code of a StatusCoder in
// its chain, 413 for a body over the server's limit, else 500.
func ErrorStatus(err error) int {
	if sc, ok := errors.AsType[StatusCoder](err); ok {
		if c := sc.StatusCode(); c >= 400 && c <= 599 {
			return c
		}
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusInternalServerError
}

// GenericErrorMessage is what an error page says of a server error, the
// wording of CakePHP's error500 template in production.
const GenericErrorMessage = "An Internal Error Has Occurred."

// PublicError returns what an error page may show of err: its status
// (ErrorStatus), its message and the headers it carries. An HTTPError
// whose code is the status, a 4xx or a 5xx, was raised to be shown: its
// Message (the status text when empty, as NewHTTPError gives it) is the
// page's message and its Headers are sent (WebExceptionRenderer::_message
// and render). Another
// 4xx shows the status text and a 5xx GenericErrorMessage, so that no
// internal detail reaches the client. The returned header is the error's
// own map: callers copy its values (slices.Clone) before changing them.
func PublicError(err error) (status int, message string, header http.Header) {
	status = ErrorStatus(err)
	if he, ok := errors.AsType[*HTTPError](err); ok && he.Code == status {
		if he.Message != "" {
			return status, he.Message, he.Headers
		}
		return status, http.StatusText(status), he.Headers
	}
	return status, statusMessage(status), nil
}

// statusMessage is the message of an error page that has no message of
// its own.
func statusMessage(status int) string {
	if status >= 500 {
		return GenericErrorMessage
	}
	return http.StatusText(status)
}
