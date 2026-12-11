package controller

import (
	"fmt"
	"net/http"
)

// FormProtectionDefaultMessage is the default error message returned by
// FormProtectionComponent when validation fails in non-debug mode.
const FormProtectionDefaultMessage = "Form tampering protection token validation failed."

// MissingControllerError is returned when no controller is registered for
// the request, CakePHP's MissingControllerException. It is a 404.
type MissingControllerError struct {
	Controller string
	Plugin     string
	Prefix     string
	Ext        string
}

func (e *MissingControllerError) Error() string {
	return fmt.Sprintf("Controller class `%s` could not be found.", e.Controller)
}

// StatusCode returns 404.
func (e *MissingControllerError) StatusCode() int { return http.StatusNotFound }

// MissingActionError is returned when the controller has no action of the
// requested name, CakePHP's MissingActionException. It is a 404.
type MissingActionError struct {
	// Controller is the controller's name with the "Controller" suffix.
	Controller string
	Action     string
	Prefix     string
	Plugin     string
}

func (e *MissingActionError) Error() string {
	return fmt.Sprintf("Action `%s::%s()` could not be found, or is not accessible.", e.Controller, e.Action)
}

// StatusCode returns 404.
func (e *MissingActionError) StatusCode() int { return http.StatusNotFound }

// InvalidParameterError is returned when the passed arguments of the URL do
// not fit the action's parameters, CakePHP's InvalidParameterException.
// It is a 404: the URL names no page.
type InvalidParameterError struct {
	Message string
}

func (e *InvalidParameterError) Error() string { return e.Message }

// StatusCode returns 404.
func (e *InvalidParameterError) StatusCode() int { return http.StatusNotFound }

// MissingComponentError is returned when a component cannot be resolved by a
// ComponentRegistry, CakePHP's MissingComponentException.
type MissingComponentError struct {
	Class  string
	Plugin string
}

func (e *MissingComponentError) Error() string {
	return fmt.Sprintf("Component class `%s` could not be found.", e.Class)
}

// FormProtectionError is returned when FormProtectionComponent rejects a
// request due to form tampering or missing tokens, CakePHP's
// FormProtectionException. It is a 400 Bad Request.
type FormProtectionError struct {
	Message string
}

// NewFormProtectionError returns a FormProtectionError with message, falling
// back to FormProtectionDefaultMessage when empty.
func NewFormProtectionError(message string) *FormProtectionError {
	if message == "" {
		message = FormProtectionDefaultMessage
	}
	return &FormProtectionError{Message: message}
}

func (e *FormProtectionError) Error() string {
	if e.Message == "" {
		return FormProtectionDefaultMessage
	}
	return e.Message
}

// StatusCode returns 400.
func (e *FormProtectionError) StatusCode() int { return http.StatusBadRequest }

// SecurityError reports a controller security failure, CakePHP's
// SecurityException (deprecated in CakePHP 5.2 in favour of
// FormProtectionError or cakehttp.NewBadRequestError). It defaults to HTTP 400.
type SecurityError struct {
	errType string
	message string
	code    int
	reason  string
	cause   error
}

// NewSecurityError returns a SecurityError with type "secure". An empty
// message defaults to "Bad Request" and status defaults to 400.
func NewSecurityError(message string, code ...int) *SecurityError {
	if message == "" {
		message = http.StatusText(http.StatusBadRequest)
	}
	status := http.StatusBadRequest
	if len(code) > 0 && code[0] > 0 {
		status = code[0]
	}
	return &SecurityError{
		errType: "secure",
		message: message,
		code:    status,
	}
}

// Type returns the security error type ("secure" or "auth").
func (e *SecurityError) Type() string { return e.errType }

// SetMessage replaces the error message.
func (e *SecurityError) SetMessage(message string) { e.message = message }

// Reason returns the reason details for the security failure.
func (e *SecurityError) Reason() string { return e.reason }

// SetReason sets the reason details for the security failure and returns e.
func (e *SecurityError) SetReason(reason string) *SecurityError {
	e.reason = reason
	return e
}

// Error returns the error message.
func (e *SecurityError) Error() string { return e.message }

// StatusCode returns the HTTP status code (400 by default).
func (e *SecurityError) StatusCode() int { return e.code }

// Unwrap returns the underlying cause error, if any.
func (e *SecurityError) Unwrap() error { return e.cause }

// AuthSecurityError reports an authentication security failure with type
// "auth", CakePHP's AuthSecurityException.
type AuthSecurityError struct {
	*SecurityError
}

// NewAuthSecurityError returns an AuthSecurityError with type "auth".
func NewAuthSecurityError(message string, code ...int) *AuthSecurityError {
	se := NewSecurityError(message, code...)
	se.errType = "auth"
	return &AuthSecurityError{SecurityError: se}
}
