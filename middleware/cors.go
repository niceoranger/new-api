package middleware

import (
	"strings"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

// CORS allows cross-origin API-key calls to AI relay endpoints while excluding
// cookie-authenticated dashboard routes (/api, /pg). AllowCredentials stays
// false because wildcard origins cannot legally be combined with credentials.
func CORS() gin.HandlerFunc {
	config := cors.DefaultConfig()
	config.AllowAllOrigins = true
	config.AllowCredentials = false
	config.AllowMethods = []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"}
	config.AllowHeaders = []string{"*"}
	handler := cors.New(config)
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		if path == "/api" || strings.HasPrefix(path, "/api/") || path == "/pg" || strings.HasPrefix(path, "/pg/") {
			c.Next()
			return
		}
		handler(c)
	}
}

func Version() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
	}
}
