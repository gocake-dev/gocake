// Package client ports CakePHP 5's Http\Client package over Go's net/http.
//
// It provides an immutable HTTP Request and Response representation,
// multipart/urlencoded FormData encoding, Basic, Digest (MD5/SHA-256/SHA-512-256
// and -sess variants with auth/auth-int QOP), and OAuth 1.0a (PLAINTEXT,
// HMAC-SHA1, RSA-SHA1) authentication strategies, cookie jar integration with
// cakehttp.CookieCollection, redirect handling, HttpClient.beforeSend and
// HttpClient.afterSend events, a net/http-backed Adapter, and a MockAdapter
// with test helpers.
package client
