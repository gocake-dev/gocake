package client

import (
	"errors"
	"fmt"
)

// Sentinel errors for the HTTP client package.
var (
	ErrClient          = errors.New("http client error")
	ErrNetwork         = errors.New("http client network error")
	ErrRequest         = errors.New("http client request error")
	ErrMissingResponse = errors.New("unable to find a mock response")
	ErrInvalidHeader   = errors.New("invalid header key")
	ErrInvalidAuth     = errors.New("invalid authentication type")
	ErrInvalidType     = errors.New("unknown type alias")
	ErrInvalidURL      = errors.New("invalid url")
	ErrInvalidCookie   = errors.New("cookie must have a domain and a path set")
	ErrInvalidAlgo     = errors.New("invalid digest algorithm")
	ErrInvalidQOP      = errors.New("invalid digest qop")
	ErrGzipDecode      = errors.New("invalid gzip response")
	ErrOAuth           = errors.New("oauth error")
)

// NetworkError wraps a network or timeout failure during request execution,
// porting Cake\Http\Client\Exception\NetworkException.
type NetworkError struct {
	Message string
	Request *Request
	Err     error
}

func (e *NetworkError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return ErrNetwork.Error()
}

func (e *NetworkError) Unwrap() error {
	if e.Err != nil {
		return errors.Join(ErrNetwork, e.Err)
	}
	return ErrNetwork
}

// RequestError wraps a request-construction or protocol failure during send,
// porting Cake\Http\Client\Exception\RequestException.
type RequestError struct {
	Message string
	Request *Request
	Err     error
}

func (e *RequestError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return ErrRequest.Error()
}

func (e *RequestError) Unwrap() error {
	if e.Err != nil {
		return errors.Join(ErrRequest, e.Err)
	}
	return ErrRequest
}

// MissingResponseError is returned by MockAdapter when no registered mock
// matches a request, porting Cake\Http\Client\Exception\MissingResponseException.
type MissingResponseError struct {
	Method string
	URL    string
}

func (e *MissingResponseError) Error() string {
	return fmt.Sprintf("Unable to find a mock response for `%s %s`", e.Method, e.URL)
}

func (e *MissingResponseError) Unwrap() error {
	return ErrMissingResponse
}
