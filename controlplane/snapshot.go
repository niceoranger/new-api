package controlplane

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

// NodeScope is the explicit set of principals and upstream channels a node
// may learn about. An empty list is never a wildcard.
type NodeScope struct {
	UserIDs    []int `json:"user_ids"`
	ChannelIDs []int `json:"channel_ids"`
}

func parseNodeScopes(secrets map[string][]byte, raw string) (map[string]NodeScope, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("DATA_NODE_SCOPES is required")
	}
	var parsed map[string]NodeScope
	if err := common.UnmarshalJsonStr(raw, &parsed); err != nil {
		return nil, fmt.Errorf("DATA_NODE_SCOPES must be a JSON object")
	}
	scopes := make(map[string]NodeScope, len(secrets))
	for nodeID := range secrets {
		scope, ok := parsed[nodeID]
		if !ok || len(scope.UserIDs) == 0 || len(scope.ChannelIDs) == 0 {
			return nil, fmt.Errorf("every data node needs user_ids and channel_ids in DATA_NODE_SCOPES")
		}
		seenUsers := map[int]bool{}
		for _, id := range scope.UserIDs {
			if id <= 0 || seenUsers[id] {
				return nil, fmt.Errorf("invalid user id in DATA_NODE_SCOPES")
			}
			seenUsers[id] = true
		}
		seenChannels := map[int]bool{}
		for _, id := range scope.ChannelIDs {
			if id <= 0 || seenChannels[id] {
				return nil, fmt.Errorf("invalid channel id in DATA_NODE_SCOPES")
			}
			seenChannels[id] = true
		}
		scopes[nodeID] = scope
	}
	for nodeID := range parsed {
		if _, ok := secrets[nodeID]; !ok {
			return nil, fmt.Errorf("DATA_NODE_SCOPES names an unknown node")
		}
	}
	return scopes, nil
}

func (h *Handler) scopeFor(nodeID string) *NodeScope {
	if h.scopes == nil {
		return nil
	}
	scope, ok := h.scopes[nodeID]
	if !ok {
		return nil
	}
	return &scope
}

func userInScope(scope *NodeScope, userID int) bool {
	if scope == nil {
		return true
	}
	return slices.Contains(scope.UserIDs, userID)
}

func buildSnapshot(nodeID string, scope *NodeScope, secret []byte) (*nodebilling.Snapshot, error) {
	snap := &nodebilling.Snapshot{
		Version:    1,
		Users:      []nodebilling.SnapshotUser{},
		Tokens:     []nodebilling.SnapshotToken{},
		Channels:   []nodebilling.SnapshotChannel{},
		Abilities:  []nodebilling.SnapshotAbility{},
		Options:    model.DataNodeOptions(),
		CountToken: constant.CountToken,
		LogConsume: common.LogConsumeEnabled,
	}
	if scope == nil {
		return snap, nil
	}
	for _, userID := range slices.Sorted(slices.Values(scope.UserIDs)) {
		var user model.User
		if err := model.DB.Where("id = ? AND status = ?", userID, common.UserStatusEnabled).First(&user).Error; err != nil {
			continue
		}
		snap.Users = append(snap.Users, nodebilling.SnapshotUser{
			ID: user.Id, Username: user.Username, Group: user.Group,
			RecordIP: user.GetSetting().RecordIpLog, Language: user.GetSetting().Language,
		})
		var tokens []model.Token
		if err := model.DB.Where("user_id = ? AND status = ?", userID, common.TokenStatusEnabled).Find(&tokens).Error; err != nil {
			return nil, err
		}
		for _, token := range tokens {
			if token.ExpiredTime != -1 && token.ExpiredTime <= time.Now().Unix() {
				continue
			}
			if !token.UnlimitedQuota && token.RemainQuota <= 0 {
				continue
			}
			if token.Key == "" {
				continue
			}
			snap.Tokens = append(snap.Tokens, nodebilling.SnapshotToken{
				ID: token.Id, UserID: token.UserId,
				Lookup: nodebilling.TokenLookup(secret, nodeID, token.Key),
				Name:   token.Name, Expires: token.ExpiredTime, Group: token.Group,
				LimitsEnabled: token.ModelLimitsEnabled, Models: token.ModelLimits,
				AllowIPs: token.AllowIps, Unlimited: token.UnlimitedQuota, RemainQuota: token.RemainQuota,
			})
		}
	}
	for _, channelID := range slices.Sorted(slices.Values(scope.ChannelIDs)) {
		var channel model.Channel
		if err := model.DB.Where("id = ? AND status = ?", channelID, common.ChannelStatusEnabled).First(&channel).Error; err != nil {
			continue
		}
		snap.Channels = append(snap.Channels, nodebilling.SnapshotChannel{
			ID: channel.Id, Type: channel.Type, Name: channel.Name, Key: channel.Key,
			Models: channel.Models, Groups: channel.Group, Priority: channel.Priority,
			Weight: channel.Weight, ModelMapping: channel.ModelMapping,
			StatusMapping: channel.StatusCodeMapping, BaseURL: channel.BaseURL,
			Other: channel.Other, OtherSettings: channel.OtherSettings, Setting: channel.Setting,
		})
		var abilities []model.Ability
		if err := model.DB.Where("channel_id = ? AND enabled = ?", channelID, true).Find(&abilities).Error; err != nil {
			return nil, err
		}
		for _, ability := range abilities {
			if !ratio_setting.ContainsGroupRatio(ability.Group) {
				continue
			}
			snap.Abilities = append(snap.Abilities, nodebilling.SnapshotAbility{
				ChannelID: ability.ChannelId, Model: ability.Model, Group: ability.Group,
				Priority: ability.Priority, Weight: ability.Weight,
			})
		}
	}
	return snap, nil
}

func (h *Handler) snapshot(w http.ResponseWriter, r *http.Request, nodeID string, secret []byte, body []byte) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, nodebilling.CodeMethodNotAllowed, "method not allowed")
		return
	}
	var req nodebilling.SnapshotRequest
	if err := common.Unmarshal(body, &req); err != nil || req.Nonce == "" || len(req.Nonce) > nodebilling.MaxRequestID || len(req.Fingerprint) > 64 {
		writeError(w, http.StatusBadRequest, nodebilling.CodeInvalidRequest, "invalid snapshot request")
		return
	}
	snap, err := buildSnapshot(nodeID, h.scopeFor(nodeID), secret)
	if err != nil {
		common.SysError(common.LogText("data node snapshot build failed: node=%s error=%v", nodeID, err))
		writeError(w, http.StatusInternalServerError, "snapshot_unavailable", "snapshot unavailable")
		return
	}
	fingerprint, err := nodebilling.SnapshotContentFingerprint(snap)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "snapshot_unavailable", "snapshot unavailable")
		return
	}
	response := nodebilling.SnapshotResponse{Fingerprint: fingerprint, Snapshot: snap}
	status := http.StatusOK
	if req.Fingerprint != "" && req.Fingerprint == fingerprint {
		response = nodebilling.SnapshotResponse{Fingerprint: fingerprint, NotModified: true}
		status = http.StatusOK
	}
	payload, err := common.Marshal(response)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "snapshot_unavailable", "snapshot unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set(nodebilling.HeaderFingerprint, fingerprint)
	w.Header().Set(nodebilling.HeaderSnapshotSig, nodebilling.SignSnapshotResponse(secret, nodeID, req.Nonce, fingerprint, status, payload))
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}
