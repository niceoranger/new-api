package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestDataNodeSnapshotGateFailsClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldDataNode, oldReady := common.IsDataNode, common.DataNodeReady
	t.Cleanup(func() {
		common.IsDataNode, common.DataNodeReady = oldDataNode, oldReady
	})
	common.IsDataNode = true
	common.DataNodeReady = func() bool { return false }
	router := gin.New()
	router.Use(DataNodeSnapshotGate())
	router.GET("/v1/models", func(c *gin.Context) { c.Status(http.StatusOK) })
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "5", rec.Header().Get("Retry-After"))
	assert.Contains(t, rec.Body.String(), "snapshot_stale")

	common.DataNodeReady = func() bool { return true }
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	assert.Equal(t, http.StatusOK, rec.Code)

	// A standalone process is unaffected even if no gate callback is set.
	common.IsDataNode, common.DataNodeReady = false, nil
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
}
