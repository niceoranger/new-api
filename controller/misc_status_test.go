package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetStatusPublicAPIBaseURL(t *testing.T) {
	previousMap, previousSite, previousAPI := common.OptionMap, system_setting.ServerAddress, common.PublicAPIBaseURL
	t.Cleanup(func() {
		common.OptionMap, system_setting.ServerAddress, common.PublicAPIBaseURL = previousMap, previousSite, previousAPI
	})
	common.OptionMap = map[string]string{}
	system_setting.ServerAddress = "https://console.example.com"

	for _, tc := range []struct{ raw, want string }{
		{"", ""},
		{" https://API.example.com:443/ ", "https://api.example.com"},
		{"https://api.example.com:8443", "https://api.example.com:8443"},
		{"http://localhost:3000/", "http://localhost:3000"},
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080"},
		{"http://[::1]:8080", "http://[::1]:8080"},
		{"https://[2001:DB8::1]:443/", "https://[2001:db8::1]"},
		{"https://192.0.2.10:8443/", "https://192.0.2.10:8443"},
		{"https://a.example.com", "https://a.example.com"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			t.Setenv("PUBLIC_API_BASE_URL", tc.raw)
			require.NoError(t, common.InitPublicAPIBaseURL())
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)
			GetStatus(ctx)

			var payload struct {
				Success bool           `json:"success"`
				Data    map[string]any `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
			require.True(t, payload.Success)
			assert.Equal(t, tc.want, payload.Data["public_api_base_url"])
			assert.Equal(t, "https://console.example.com", payload.Data["server_address"])
		})
	}
}

func TestPublicAPIBaseURLRejectsUnsafeConfiguration(t *testing.T) {
	previous := common.PublicAPIBaseURL
	t.Cleanup(func() { common.PublicAPIBaseURL = previous })
	for _, raw := range []string{
		"http://api.example.com", "http://localhost.example.com", "http://127.1", "http://0x7f000001",
		"//api.example.com", "ftp://api.example.com", "https:///", "https://*.example.com",
		"https://user:private@example.com", "https://@example.com", "https://:private@example.com", "https://example.com?token=private",
		"https://example.com#private", "https://example.com?", "https://example.com#",
		"https://example.com/v1", "https://example.com//", "https://example.com/%2e%2e",
		"https://example.com/..", `https://example.com\path`, "https://example.com:0",
		"https://example.com:", "https://example.com:65536", "https://example.com:private",
		"https://bad..example.com", "https://[example.com]", "https://example.com;bad", "https://example.com:+80", "http:example.com",
		"https://example.com/api//v1", "https://example.com/./v1", "https://example.com/a/.", "https://example.com:00080",
	} {
		t.Setenv("PUBLIC_API_BASE_URL", raw)
		err := common.InitPublicAPIBaseURL()
		require.ErrorContains(t, err, "PUBLIC_API_BASE_URL", raw)
		assert.NotContains(t, err.Error(), "private")
		assert.NotContains(t, err.Error(), raw)
	}
}
