package authentication

import "reflect"

// Status is the outcome of an authentication attempt, the constants of
// CakePHP's ResultInterface.
type Status string

// The statuses an authenticator reports.
const (
	StatusSuccess                   Status = "SUCCESS"
	StatusFailureCredentialsInvalid Status = "FAILURE_CREDENTIALS_INVALID" //nolint:gosec // a status name, not a credential
	StatusFailureCredentialsMissing Status = "FAILURE_CREDENTIALS_MISSING" //nolint:gosec // a status name, not a credential
	StatusFailureIdentityNotFound   Status = "FAILURE_IDENTITY_NOT_FOUND"
	StatusFailureOther              Status = "FAILURE_OTHER"
)

// Result is what an authenticator found, CakePHP's Authenticator\Result:
// a status, the identity's data on success, and error messages.
type Result struct {
	status Status
	data   any
	errors []string
	meta   map[string]any
}

func (r *Result) withMeta(key string, val any) *Result {
	if r == nil {
		return nil
	}
	if r.meta == nil {
		r.meta = map[string]any{}
	}
	r.meta[key] = val
	return r
}

func (r *Result) metaValue(key string) (any, bool) {
	if r == nil || r.meta == nil {
		return nil, false
	}
	v, ok := r.meta[key]
	return v, ok
}

// NewResult returns a result. A success needs identity data: success
// with empty data is a programming error and panics, as the PHP
// constructor throws.
func NewResult(data any, status Status, errors ...string) *Result {
	if status == StatusSuccess && isEmpty(data) {
		panic("authentication: identity data can not be empty with status success")
	}
	return &Result{status: status, data: data, errors: errors}
}

// isEmpty is PHP's empty() for identity data: nil, a nil pointer, an
// empty map or slice, "" and "0", false, and numeric zero. Session data
// `false` or "" is therefore nobody, as in PHP.
func isEmpty(data any) bool {
	if data == nil {
		return true
	}
	v := reflect.ValueOf(data)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		return v.IsNil()
	case reflect.Map, reflect.Slice, reflect.Array:
		return v.Len() == 0
	case reflect.String:
		return v.String() == "" || v.String() == "0"
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.IsZero()
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	}
	return false
}

// IsValid reports whether the authentication succeeded.
func (r *Result) IsValid() bool { return r.status == StatusSuccess }

// Status returns the result's status.
func (r *Result) Status() Status { return r.status }

// Data returns the identity's data: an entity, a map read from the
// session, or nil when authentication failed.
func (r *Result) Data() any {
	if isEmpty(r.data) {
		return nil
	}
	return r.data
}

// Errors returns the result's error messages.
func (r *Result) Errors() []string { return append([]string(nil), r.errors...) }
