/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package controller

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

// GetChannelStatus returns the health of the channels serving the caller's
// group. Only name, status, latency and the rolling success rate are exposed;
// keys, base URLs and upstream providers never leave the server.
func GetChannelStatus(c *gin.Context) {
	userId := c.GetInt("id")
	user, err := model.GetUserById(userId, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	ownGroup := strings.TrimSpace(user.Group)
	if ownGroup == "" {
		// An unset group behaves like the implicit "default" group.
		ownGroup = "default"
	}
	group := strings.TrimSpace(c.Query("group"))
	if group == "" {
		group = ownGroup
	}
	if group != ownGroup {
		if !service.GroupInUserUsableGroups(ownGroup, group) {
			common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Permission denied"))
			return
		}
	}

	window := 24 * time.Hour
	switch strings.TrimSpace(c.Query("hours")) {
	case "", "24":
		window = 24 * time.Hour
	case "6":
		window = 6 * time.Hour
	case "72":
		window = 72 * time.Hour
	case "168":
		window = 168 * time.Hour
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}

	health, err := model.GetChannelHealthForGroup(group, window)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// Do not leak exact site-wide traffic counts to non-admin users; they still
	// receive the computed success_rate percentage and channel health status.
	if !isAdminContext(c) {
		for i := range health {
			health[i].Requests = 0
			health[i].Successes = 0
			for j := range health[i].Series {
				health[i].Series[j].Requests = 0
				health[i].Series[j].Successes = 0
			}
		}
	}

	common.ApiSuccess(c, health)
}

// GetModelStatus returns the caller's own per-model traffic health.
func GetModelStatus(c *gin.Context) {
	health, err := model.GetUserModelHealth(c.GetInt("id"), 24*time.Hour)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, health)
}
