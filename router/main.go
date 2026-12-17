package router

import (
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
)

func SetRouter(router *gin.Engine, assets WebAssets) {
	router.GET("/healthz", controller.Healthz)
	router.GET("/readyz", controller.Readyz)
	SetApiRouter(router)
	SetDashboardRouter(router)
	SetRelayRouter(router)
	SetTaskPluginProtocolRouter(router)
	SetVideoRouter(router)
	SetTaskRouter(router)
	pluginDispatcher := SetPluginRouter(router)
	frontendBaseUrl := os.Getenv("FRONTEND_BASE_URL")
	if common.IsMasterNode && frontendBaseUrl != "" {
		frontendBaseUrl = ""
		common.SysLog(common.LogText("FRONTEND_BASE_URL is ignored on master node"))
	}
	if frontendBaseUrl == "" {
		SetWebRouter(router, assets, pluginDispatcher)
	} else {
		frontendBaseUrl = strings.TrimSuffix(frontendBaseUrl, "/")
		router.NoRoute(
			pluginDispatcher,
			middleware.RouteTag("web"),
			middleware.AccessTokenAudit(),
			func(c *gin.Context) {
				c.Redirect(http.StatusMovedPermanently, fmt.Sprintf("%s%s", frontendBaseUrl, c.Request.RequestURI))
			},
		)
	}
}

// SetDataNodeRouter exposes health checks, OpenAI-compatible balance queries
// (backed by the control plane), and synchronous relay endpoints. Management,
// async task, plugin, and web console routes are not mounted here.
func SetDataNodeRouter(router *gin.Engine) {
	router.GET("/healthz", controller.Healthz)
	router.GET("/readyz", controller.Readyz)
	// CORS runs before the snapshot gate so preflight requests and 503 stale
	// responses still carry cross-origin headers.
	router.Use(middleware.CORS())
	router.Use(middleware.DataNodeSnapshotGate())
	SetDashboardRouter(router)
	SetRelayRouter(router)
	// Synchronous HTTP routes normally registered via SetTaskPluginProtocolRouter
	// dispatch directly to the ordinary relay on a plugin-free data node.
	protocolRelay := router.Group("/v1")
	protocolRelay.Use(
		middleware.RouteTag("relay"),
		middleware.SystemPerformanceCheck(),
		middleware.TokenAuth(),
		middleware.ModelRequestRateLimit(),
		middleware.Distribute(),
	)
	protocolRelay.POST("/responses", func(c *gin.Context) {
		controller.Relay(c, types.RelayFormatOpenAIResponses)
	})
	protocolRelay.POST("/images/generations", func(c *gin.Context) {
		controller.Relay(c, types.RelayFormatOpenAIImage)
	})
	protocolRelay.POST("/images/edits", func(c *gin.Context) {
		controller.Relay(c, types.RelayFormatOpenAIImage)
	})
	router.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "not found", "type": "invalid_request_error"}})
	})
}
