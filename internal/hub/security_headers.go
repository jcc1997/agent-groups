package hub

import "net/http"

// contentSecurityPolicy is set on every Hub response (API, SSE, WebSocket
// handshake, static SPA assets). It keeps the UI single-origin and allows only
// the inline styles Vue style bindings/mermaid SVGs need; scripts are external
// files under /assets (see web/index.html and web/public/offline.html).
const contentSecurityPolicy = "default-src 'self'; " +
	"script-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' blob: data:; " +
	"font-src 'self' data:; " +
	"connect-src 'self'; " +
	"object-src 'none'; " +
	"base-uri 'none'; " +
	"form-action 'self'; " +
	"frame-src 'none'; " +
	"frame-ancestors 'none'; " +
	"manifest-src 'self'; " +
	"worker-src 'self'"

// permissionsPolicy turns off browser capabilities the Boss UI never uses.
// Clipboard/image uploads and same-origin storage stay at their defaults.
const permissionsPolicy = "accelerometer=(), camera=(), display-capture=(), " +
	"geolocation=(), gyroscope=(), magnetometer=(), microphone=(), midi=(), " +
	"payment=(), picture-in-picture=(), usb=(), xr-spatial-tracking=()"

// securityHeaders adds defense-in-depth response headers before any handler
// writes its status/body. It does not wrap the ResponseWriter, so SSE/WebSocket
// streaming and Flusher behavior are untouched.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Permissions-Policy", permissionsPolicy)
		next.ServeHTTP(w, r)
	})
}
