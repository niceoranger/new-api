package middleware

import (
	"net/http"
	"runtime/debug"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

func RelayPanicRecover() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if err := recover(); err != nil {
				requestID := c.GetString(common.RequestIdKey)
				common.SysLog(common.LogText("panic detected (request_id=%s): %v", requestID, err))
				common.SysLog(common.LogText("stacktrace from panic: %s", string(debug.Stack())))
				c.JSON(http.StatusInternalServerError, gin.H{
					"error": gin.H{
						"message":    "Internal server error",
						"type":       "internal_server_error",
						"request_id": requestID,
					},
				})
				c.Abort()
			}
		}()
		c.Next()
	}
}

// PanicRecover is the server-wide panic recovery. Gin logs the panic stack
// through common.ErrorLogWriter so it reaches the current log file.
func PanicRecover() gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(common.ErrorLogWriter, func(c *gin.Context, err any) {
		requestID := c.GetString(common.RequestIdKey)
		common.SysLog(common.LogText("panic detected (request_id=%s): %v", requestID, err))
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": gin.H{
				"message":    "Internal server error",
				"type":       "internal_server_error",
				"request_id": requestID,
			},
		})
	})
}
