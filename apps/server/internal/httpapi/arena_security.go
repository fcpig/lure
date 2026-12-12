package httpapi

import "net/http"

// setArenaDocumentHeaders is shared by wrappers and every proxied document,
// including failed login pages. Keep their browser policy in one place.
//
// Native POST forms use navigation mode. Under the Fetch standard, setting
// Referrer-Policy to no-referrer also changes their Origin header to "null";
// allowedOriginGuard must then reject clients without same-origin metadata.
// same-origin preserves the form's Origin without sending cross-origin referrers.
// See docs/arena-origin-policy.md before changing this or the iframe sandbox.
func setArenaDocumentHeaders(writer http.ResponseWriter, contentType, contentSecurityPolicy string) {
	headers := writer.Header()
	headers.Set("Content-Type", contentType)
	headers.Set("Cache-Control", "no-store")
	headers.Set("Content-Security-Policy", contentSecurityPolicy)
	headers.Set("Referrer-Policy", "same-origin")
	headers.Set("X-Content-Type-Options", "nosniff")
}
