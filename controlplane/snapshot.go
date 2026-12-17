package controlplane

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

const snapshotQueryBatchSize = 500

// NodeScope is the explicit set of principals and upstream channels a node
// may learn about. An empty list is never a wildcard; full-node access must be
// opted into explicitly with all_users / all_channels.
type NodeScope struct {
	UserIDs     []int `json:"user_ids,omitempty"`
	ChannelIDs  []int `json:"channel_ids,omitempty"`
	AllUsers    bool  `json:"all_users,omitempty"`
	AllChannels bool  `json:"all_channels,omitempty"`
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
		if !ok || (!scope.AllUsers && len(scope.UserIDs) == 0) || (!scope.AllChannels && len(scope.ChannelIDs) == 0) {
			return nil, fmt.Errorf("every data node needs user_ids/all_users and channel_ids/all_channels in DATA_NODE_SCOPES")
		}
		if (scope.AllUsers && len(scope.UserIDs) > 0) || (scope.AllChannels && len(scope.ChannelIDs) > 0) {
			return nil, fmt.Errorf("DATA_NODE_SCOPES cannot combine all_users/all_channels with explicit IDs")
		}
		seenUsers := make(map[int]bool, len(scope.UserIDs))
		for _, id := range scope.UserIDs {
			if id <= 0 || seenUsers[id] {
				return nil, fmt.Errorf("invalid user id in DATA_NODE_SCOPES")
			}
			seenUsers[id] = true
		}
		seenChannels := make(map[int]bool, len(scope.ChannelIDs))
		for _, id := range scope.ChannelIDs {
			if id <= 0 || seenChannels[id] {
				return nil, fmt.Errorf("invalid channel id in DATA_NODE_SCOPES")
			}
			seenChannels[id] = true
		}
		slices.Sort(scope.UserIDs)
		slices.Sort(scope.ChannelIDs)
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
	if scope == nil || scope.AllUsers {
		return true
	}
	return slices.Contains(scope.UserIDs, userID)
}

func channelInScope(scope *NodeScope, channelID int) bool {
	if scope == nil || scope.AllChannels || channelID == 0 {
		return true
	}
	return slices.Contains(scope.ChannelIDs, channelID)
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
		ErrorLog:   constant.ErrorLogEnabled,
	}
	if scope == nil {
		return snap, nil
	}

	var users []model.User
	if scope.AllUsers {
		if err := model.DB.Where("status = ?", common.UserStatusEnabled).Order("id ASC").Find(&users).Error; err != nil {
			return nil, err
		}
	} else {
		for chunk := range slices.Chunk(scope.UserIDs, snapshotQueryBatchSize) {
			var batch []model.User
			if err := model.DB.Where("id IN ? AND status = ?", chunk, common.UserStatusEnabled).Order("id ASC").Find(&batch).Error; err != nil {
				return nil, err
			}
			users = append(users, batch...)
		}
		slices.SortFunc(users, func(a, b model.User) int { return cmp.Compare(a.Id, b.Id) })
	}

	enabledUserIDs := make([]int, 0, len(users))
	for _, user := range users {
		userSetting := user.GetSetting()
		snap.Users = append(snap.Users, nodebilling.SnapshotUser{
			ID: user.Id, Username: user.Username, Group: user.Group,
			RecordIP: userSetting.RecordIpLog, Language: userSetting.Language,
			IsAdmin:               user.Role >= common.RoleAdminUser,
			AcceptUnsetRatioModel: userSetting.AcceptUnsetRatioModel,
		})
		enabledUserIDs = append(enabledUserIDs, user.Id)
	}

	nowUnix := time.Now().Unix()
	var tokens []model.Token
	for chunk := range slices.Chunk(enabledUserIDs, snapshotQueryBatchSize) {
		var batch []model.Token
		if err := model.DB.Where("user_id IN ? AND status = ?", chunk, common.TokenStatusEnabled).Order("id ASC").Find(&batch).Error; err != nil {
			return nil, err
		}
		tokens = append(tokens, batch...)
	}
	slices.SortFunc(tokens, func(a, b model.Token) int { return cmp.Compare(a.Id, b.Id) })
	for _, token := range tokens {
		if token.ExpiredTime != -1 && token.ExpiredTime <= nowUnix {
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
			AutoGroups: token.AutoGroups, CrossGroupRetry: token.CrossGroupRetry,
		})
	}

	var channels []model.Channel
	if scope.AllChannels {
		if err := model.DB.Where("status = ?", common.ChannelStatusEnabled).Order("id ASC").Find(&channels).Error; err != nil {
			return nil, err
		}
	} else {
		for chunk := range slices.Chunk(scope.ChannelIDs, snapshotQueryBatchSize) {
			var batch []model.Channel
			if err := model.DB.Where("id IN ? AND status = ?", chunk, common.ChannelStatusEnabled).Order("id ASC").Find(&batch).Error; err != nil {
				return nil, err
			}
			channels = append(channels, batch...)
		}
		slices.SortFunc(channels, func(a, b model.Channel) int { return cmp.Compare(a.Id, b.Id) })
	}

	keptChannels := make([]model.Channel, 0, len(channels))
	keptChannelIDs := make([]int, 0, len(channels))
	declaredGroups := make(map[int][]string, len(channels))
	for _, channel := range channels {
		if channel.Type == constant.ChannelTypeTaskPlugin {
			var chSetting dto.ChannelSettings
			if channel.Setting != nil {
				_ = common.UnmarshalJsonStr(*channel.Setting, &chSetting)
			}
			plugin, ok := jsplugin.DefaultRegistry.ActiveFactory(chSetting.TaskPluginKey)
			if !ok || !jsplugin.IsStaticAPIKeyChannelKey(plugin, channel.Key) {
				common.SysError(common.LogText("data node snapshot skipped unsupported task plugin channel: node=%s channel_id=%d plugin=%s", nodeID, channel.Id, chSetting.TaskPluginKey))
				continue
			}
		}
		keptChannels = append(keptChannels, channel)
		keptChannelIDs = append(keptChannelIDs, channel.Id)
		declaredGroups[channel.Id] = channel.GetGroups()
	}
	var abilities []model.Ability
	for chunk := range slices.Chunk(keptChannelIDs, snapshotQueryBatchSize) {
		var batch []model.Ability
		if err := model.DB.Where("channel_id IN ? AND enabled = ?", chunk, true).Find(&batch).Error; err != nil {
			return nil, err
		}
		abilities = append(abilities, batch...)
	}
	slices.SortFunc(abilities, func(a, b model.Ability) int {
		if c := cmp.Compare(a.ChannelId, b.ChannelId); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Group, b.Group); c != 0 {
			return c
		}
		return cmp.Compare(a.Model, b.Model)
	})

	channelActiveGroups := make(map[int]map[string]struct{}, len(keptChannels))
	for _, ability := range abilities {
		if ability.Group == "" || !slices.Contains(declaredGroups[ability.ChannelId], ability.Group) || !ratio_setting.ContainsGroupRatio(ability.Group) {
			continue
		}
		snap.Abilities = append(snap.Abilities, nodebilling.SnapshotAbility{
			ChannelID: ability.ChannelId, Model: ability.Model, Group: ability.Group,
			Priority: ability.Priority, Weight: ability.Weight,
		})
		groups := channelActiveGroups[ability.ChannelId]
		if groups == nil {
			groups = make(map[string]struct{})
			channelActiveGroups[ability.ChannelId] = groups
		}
		groups[ability.Group] = struct{}{}
	}

	for _, channel := range keptChannels {
		active := channelActiveGroups[channel.Id]
		filteredGroups := make([]string, 0, len(active))
		for _, group := range declaredGroups[channel.Id] {
			if _, ok := active[group]; !ok {
				continue
			}
			delete(active, group)
			filteredGroups = append(filteredGroups, group)
		}
		if len(filteredGroups) == 0 {
			continue
		}
		var info *nodebilling.SnapshotChannelInfo
		if channel.ChannelInfo.IsMultiKey {
			info = &nodebilling.SnapshotChannelInfo{
				IsMultiKey:         true,
				MultiKeySize:       channel.ChannelInfo.MultiKeySize,
				MultiKeyStatusList: maps.Clone(channel.ChannelInfo.MultiKeyStatusList),
				MultiKeyMode:       string(channel.ChannelInfo.MultiKeyMode),
			}
		}
		snap.Channels = append(snap.Channels, nodebilling.SnapshotChannel{
			ID: channel.Id, Type: channel.Type, Name: channel.Name, Key: channel.Key,
			OpenAIOrganization: channel.OpenAIOrganization,
			Models:             channel.Models, Groups: strings.Join(filteredGroups, ","),
			Priority: channel.Priority, Weight: channel.Weight,
			AutoBan: channel.AutoBan, Tag: channel.Tag,
			ModelMapping: channel.ModelMapping, StatusMapping: channel.StatusCodeMapping,
			BaseURL: channel.BaseURL, Other: channel.Other,
			OtherSettings: channel.OtherSettings, Setting: channel.Setting,
			ParamOverride: channel.ParamOverride, HeaderOverride: channel.HeaderOverride,
			ChannelInfo: info,
		})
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
