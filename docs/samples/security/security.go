package security

import "github.com/gocake-dev/gocake/cakehttp"

// LayeredCSRF adds CrossOriginProtectionMiddleware ahead of
// CsrfProtectionMiddleware so browsers' Sec-Fetch-Site and Origin headers
// provide a second layer of protection beside the double-submit CSRF token.
func LayeredCSRF(queue *cakehttp.MiddlewareQueue) (*cakehttp.MiddlewareQueue, error) {
	crossOrigin, err := cakehttp.NewCrossOriginProtectionMiddleware(cakehttp.CrossOriginProtectionConfig{
		TrustedOrigins:         []string{"https://partner.example"},
		InsecureBypassPatterns: []string{"/webhooks/"},
	})
	if err != nil {
		return nil, err
	}
	csrf := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{
		HostPrefix: true,
	})
	return queue.Add(crossOrigin).Add(csrf), nil
}

// SecurityHeaders configures the standard response headers for an application.
func SecurityHeaders() *cakehttp.SecurityHeadersMiddleware {
	return cakehttp.NewSecurityHeadersMiddleware().
		SetReferrerPolicy(cakehttp.ReferrerSameOrigin).
		SetXFrameOptions(cakehttp.FrameSameOrigin, "").
		NoSniff().
		SetContentSecurityPolicy(cakehttp.ContentSecurityPolicySelf)
}
