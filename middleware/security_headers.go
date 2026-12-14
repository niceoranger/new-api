package middleware

import (
	"net/url"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

func buildContentSecurityPolicy() string {
	scriptSources := []string{
		"'self'",
		"'unsafe-inline'",
		"'wasm-unsafe-eval'",
		"https://challenges.cloudflare.com",
		"https://www.googletagmanager.com",
		"https://analytics.umami.is",
	}
	if umamiURL := strings.TrimSpace(os.Getenv("UMAMI_SCRIPT_URL")); umamiURL != "" {
		if parsed, err := url.Parse(umamiURL); err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != "" {
			origin := parsed.Scheme + "://" + parsed.Host
			scriptSources = append(scriptSources, origin)
		}
	}
	return "default-src 'self'; " +
		"script-src " + strings.Join(scriptSources, " ") + "; " +
		"style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: blob: https:; " +
		"font-src 'self' data:; " +
		"connect-src 'self' https: wss:; " +
		"frame-src 'self' https://challenges.cloudflare.com https://js.stripe.com https://checkout.stripe.com; " +
		"object-src 'none'; " +
		"base-uri 'self'; " +
		"frame-ancestors 'self'"
}

// SecurityHeaders adds baseline browser security headers to every response.
// Strict-Transport-Security is emitted only when SessionCookieSecure is enabled
// (HTTPS deployments) so local HTTP setups are not locked to HTTPS.
func SecurityHeaders() gin.HandlerFunc {
	csp := buildContentSecurityPolicy()
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "SAMEORIGIN")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Header("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		c.Header("Content-Security-Policy", csp)
		if common.SessionCookieSecure {
			c.Header("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		c.Next()
	}
}
