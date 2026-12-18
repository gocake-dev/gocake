package validation

import "net/http"

// ErrorsCarrier is implemented by errors that carry validation errors by
// field: FailedError and orm.PersistenceFailedError. The JSON error
// renderer (cakeerror) adds them to a 4xx response as "errors".
type ErrorsCarrier interface {
	error
	ValidationErrors() Errors
}

// FailedError is returned when input failed validation outside of a
// scaffolded save: a controller or model method returns it and the JSON
// error renderer answers 422 with the field errors, the same shape the
// scaffold's own 422 has.
type FailedError struct {
	Errors Errors
}

// NewFailedError returns a FailedError for errs.
func NewFailedError(errs Errors) *FailedError {
	return &FailedError{Errors: errs}
}

// NewFieldError returns a FailedError for one failed rule of one field.
func NewFieldError(field, rule, message string) *FailedError {
	return &FailedError{Errors: Errors{field: FieldErrors{{Rule: rule, Message: message}}}}
}

func (e *FailedError) Error() string { return "validation failed" }

// ValidationErrors returns the errors by field.
func (e *FailedError) ValidationErrors() Errors { return e.Errors }

// StatusCode is 422 Unprocessable Entity.
func (e *FailedError) StatusCode() int { return http.StatusUnprocessableEntity }
