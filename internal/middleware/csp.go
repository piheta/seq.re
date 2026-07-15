package middleware

import (
	"net/http"
	"strings"
)

// AllowBlobWorkerCSP appends "worker-src blob:" to the Content-Security-Policy
// header. The client-side HEIC decoder (heic-to) decodes HEIC/HEIF uploads in a
// Web Worker created from a blob: URL; without this directive the CSP's
// script-src is used as the worker-src fallback and the worker is blocked, so the
// decode never completes.
//
// This must be chained INSIDE apicore's SecurityHeaders middleware so the base CSP
// has already been set on the response when this runs. It is a no-op if no CSP
// header is present, and it will not duplicate the directive.
func AllowBlobWorkerCSP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		csp := w.Header().Get("Content-Security-Policy")
		if csp != "" && !strings.Contains(csp, "worker-src") {
			w.Header().Set("Content-Security-Policy", strings.TrimRight(csp, "; ")+"; worker-src blob:;")
		}
		next.ServeHTTP(w, r)
	})
}
