package middleware

import (
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

const (
	turnstileVerifyTimeout  = 10 * time.Second
	turnstileMaxRespBytes   = 64 << 10
	turnstileSiteVerifyAddr = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
)

var turnstileHTTPClient = &http.Client{
	Timeout: turnstileVerifyTimeout,
}

type turnstileCheckResponse struct {
	Success bool `json:"success"`
}

func TurnstileCheck() gin.HandlerFunc {
	return func(c *gin.Context) {
		if common.TurnstileCheckEnabled {
			response := c.Query("turnstile")
			if response == "" {
				common.ApiErrorT(c, "Turnstile token is empty")
				c.Abort()
				return
			}
			rawRes, err := turnstileHTTPClient.PostForm(turnstileSiteVerifyAddr, url.Values{
				"secret":   {common.TurnstileSecretKey},
				"response": {response},
				"remoteip": {c.ClientIP()},
			})
			if err != nil {
				common.SysLog(common.LogText("turnstile verify request failed: %s", err.Error()))
				common.ApiErrorT(c, "Turnstile verification failed, please refresh and try again!")
				c.Abort()
				return
			}
			defer rawRes.Body.Close()
			var res turnstileCheckResponse
			err = common.DecodeJson(io.LimitReader(rawRes.Body, turnstileMaxRespBytes), &res)
			if err != nil {
				common.SysLog(common.LogText("turnstile verify decode failed: %s", err.Error()))
				common.ApiErrorT(c, "Turnstile verification failed, please refresh and try again!")
				c.Abort()
				return
			}
			if !res.Success {
				common.ApiErrorT(c, "Turnstile verification failed, please refresh and try again!")
				c.Abort()
				return
			}
		}
		c.Next()
	}
}
