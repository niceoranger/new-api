package middleware

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

// DataNodeSnapshotGate refuses relay traffic while the local snapshot is
// stale or missing. A data node has no authority to price or route a request
// without a currently valid signed replica.
func DataNodeSnapshotGate() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !common.IsDataNode {
			c.Next()
			return
		}
		if common.DataNodeReady == nil || !common.DataNodeReady() {
			c.Header("Retry-After", "5")
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
				"error": gin.H{
					"message": "data node snapshot is stale",
					"type":    "service_unavailable",
					"code":    "snapshot_stale",
				},
			})
			return
		}
		c.Next()
	}
}
