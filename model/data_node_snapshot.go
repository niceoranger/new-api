package model

import (
	"fmt"
	"maps"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/gorm"
)

type dataNodeReplica struct {
	db     *gorm.DB
	users  map[int]User
	tokens map[string]Token
}

var dataNodeReplicaPtr atomic.Pointer[dataNodeReplica]

func lookupDataNodeToken(lookup string) (*Token, bool, bool) {
	replica := dataNodeReplicaPtr.Load()
	if replica == nil || replica.db != DB {
		return nil, false, false
	}
	token, ok := replica.tokens[lookup]
	if !ok {
		return nil, false, true
	}
	copied := token
	return &copied, true, true
}

func lookupDataNodeUser(id int, selectAll bool) (*User, bool, bool) {
	replica := dataNodeReplicaPtr.Load()
	if replica == nil || replica.db != DB {
		return nil, false, false
	}
	user, ok := replica.users[id]
	if !ok {
		return nil, false, true
	}
	copied := user
	if !selectAll {
		copied.Password = ""
		copied.AccessToken = nil
	}
	return &copied, true, true
}

type dataNodeKeyID struct {
	channelID int
	keyIndex  int
}

var (
	dataNodeCooldownMu      sync.RWMutex
	dataNodeChannelCooldown = map[int]time.Time{}
	dataNodeKeyCooldown     = map[dataNodeKeyID]time.Time{}
)

// MarkDataNodeChannelCooldown temporarily deprioritizes a failing channel in
// memory on a data node without mutating its read-only snapshot replica.
func MarkDataNodeChannelCooldown(channelID int, duration time.Duration) {
	if channelID <= 0 || duration <= 0 {
		return
	}
	until := time.Now().Add(duration)
	dataNodeCooldownMu.Lock()
	if existing, ok := dataNodeChannelCooldown[channelID]; !ok || until.After(existing) {
		dataNodeChannelCooldown[channelID] = until
	}
	dataNodeCooldownMu.Unlock()
}

// MarkDataNodeChannelKeyCooldown temporarily deprioritizes one key of a
// multi-key channel in memory on a data node.
func MarkDataNodeChannelKeyCooldown(channelID, keyIndex int, duration time.Duration) {
	if channelID <= 0 || keyIndex < 0 || duration <= 0 {
		return
	}
	key := dataNodeKeyID{channelID: channelID, keyIndex: keyIndex}
	until := time.Now().Add(duration)
	dataNodeCooldownMu.Lock()
	if existing, ok := dataNodeKeyCooldown[key]; !ok || until.After(existing) {
		dataNodeKeyCooldown[key] = until
	}
	dataNodeCooldownMu.Unlock()
}

// ClearDataNodeChannelCooldown removes any active cooldown for a channel after
// a successful request.
func ClearDataNodeChannelCooldown(channelID int) {
	if channelID <= 0 {
		return
	}
	dataNodeCooldownMu.Lock()
	delete(dataNodeChannelCooldown, channelID)
	dataNodeCooldownMu.Unlock()
}

// IsDataNodeChannelInCooldown reports whether a channel is currently cooling down.
func IsDataNodeChannelInCooldown(channelID int) bool {
	if channelID <= 0 {
		return false
	}
	now := time.Now()
	dataNodeCooldownMu.RLock()
	until, ok := dataNodeChannelCooldown[channelID]
	dataNodeCooldownMu.RUnlock()
	return ok && now.Before(until)
}

func filterDataNodeHealthyChannels(ids []int) []int {
	now := time.Now()
	dataNodeCooldownMu.RLock()
	if len(dataNodeChannelCooldown) == 0 {
		dataNodeCooldownMu.RUnlock()
		return ids
	}
	healthy := make([]int, 0, len(ids))
	for _, id := range ids {
		if until, ok := dataNodeChannelCooldown[id]; !ok || !now.Before(until) {
			healthy = append(healthy, id)
		}
	}
	dataNodeCooldownMu.RUnlock()
	if len(healthy) == 0 {
		return ids
	}
	return healthy
}

func filterDataNodeHealthyKeyIndices(channelID int, indices []int) []int {
	now := time.Now()
	dataNodeCooldownMu.RLock()
	if len(dataNodeKeyCooldown) == 0 {
		dataNodeCooldownMu.RUnlock()
		return indices
	}
	healthy := make([]int, 0, len(indices))
	for _, idx := range indices {
		if until, ok := dataNodeKeyCooldown[dataNodeKeyID{channelID: channelID, keyIndex: idx}]; !ok || !now.Before(until) {
			healthy = append(healthy, idx)
		}
	}
	dataNodeCooldownMu.RUnlock()
	if len(healthy) == 0 {
		return indices
	}
	return healthy
}

func pruneExpiredDataNodeCooldowns(now time.Time) {
	dataNodeCooldownMu.Lock()
	for id, until := range dataNodeChannelCooldown {
		if !now.Before(until) {
			delete(dataNodeChannelCooldown, id)
		}
	}
	for key, until := range dataNodeKeyCooldown {
		if !now.Before(until) {
			delete(dataNodeKeyCooldown, key)
		}
	}
	dataNodeCooldownMu.Unlock()
}

// migrateDataNodeDB creates the local replica schema only. The data node
// never runs control-plane or log migrations against a shared database.
func migrateDataNodeDB() error {
	return DB.AutoMigrate(&User{}, &Token{}, &Channel{}, &Ability{}, &Option{}, &Log{}, &DataNodeLogReceipt{})
}

func dataNodeTokenLookup(key string) (string, error) {
	secret := os.Getenv("DATA_NODE_SECRET")
	nodeID := os.Getenv("DATA_NODE_ID")
	if len(secret) < 32 || nodeID == "" {
		return "", fmt.Errorf("data node credentials are not configured")
	}
	return nodebilling.TokenLookup([]byte(secret), nodeID, key), nil
}

// ApplyDataNodeSnapshot replaces the local read-only replica with a verified
// snapshot. API tokens are stored only as their node-specific lookup digest;
// the original key never reaches this node. Pricing options and the in-memory
// lookup replica are applied only after the replica transaction commits.
func ApplyDataNodeSnapshot(snapshot *nodebilling.Snapshot) error {
	if snapshot == nil {
		return fmt.Errorf("data node snapshot is nil")
	}
	now := time.Now().Unix()
	users := make([]User, 0, len(snapshot.Users))
	replicaUsers := make(map[int]User, len(snapshot.Users))
	for _, u := range snapshot.Users {
		setting, err := common.Marshal(dto.UserSetting{
			RecordIpLog:           u.RecordIP,
			Language:              u.Language,
			AcceptUnsetRatioModel: u.AcceptUnsetRatioModel,
		})
		if err != nil {
			return err
		}
		role := common.RoleCommonUser
		if u.IsAdmin {
			role = common.RoleAdminUser
		}
		user := User{
			Id: u.ID, Username: u.Username, Password: "!data-node-snapshot!",
			Role: role, AffCode: fmt.Sprintf("dn%d", u.ID), Status: common.UserStatusEnabled,
			Group: u.Group, Setting: string(setting), AuthVersion: 1, CreatedAt: now,
		}
		users = append(users, user)
		replicaUsers[user.Id] = user
	}
	tokens := make([]Token, 0, len(snapshot.Tokens))
	replicaTokens := make(map[string]Token, len(snapshot.Tokens))
	for _, t := range snapshot.Tokens {
		token := Token{
			Id: t.ID, UserId: t.UserID, Key: t.Lookup, Name: t.Name,
			Status: common.TokenStatusEnabled, ExpiredTime: t.Expires,
			RemainQuota: t.RemainQuota, UnlimitedQuota: t.Unlimited,
			ModelLimitsEnabled: t.LimitsEnabled, ModelLimits: t.Models,
			AllowIps: t.AllowIPs, Group: t.Group, AutoGroups: t.AutoGroups,
			CrossGroupRetry: t.CrossGroupRetry, CreatedTime: now,
		}
		tokens = append(tokens, token)
		replicaTokens[token.Key] = token
	}
	channels := make([]Channel, 0, len(snapshot.Channels))
	var skipped map[int]bool
	for _, c := range snapshot.Channels {
		// Older snapshots can contain channels without any active group. GORM
		// would turn an empty group into the default group on insert.
		if strings.Trim(c.Groups, ", \t\n\r") == "" {
			if skipped == nil {
				skipped = make(map[int]bool)
			}
			skipped[c.ID] = true
			continue
		}
		if c.Type == constant.ChannelTypeTaskPlugin {
			var chSetting dto.ChannelSettings
			if c.Setting == nil || common.UnmarshalJsonStr(*c.Setting, &chSetting) != nil {
				return fmt.Errorf("data node snapshot channel %d has invalid task plugin setting", c.ID)
			}
			plugin, ok := jsplugin.DefaultRegistry.ActiveFactory(chSetting.TaskPluginKey)
			if !ok || !jsplugin.IsStaticAPIKeyChannelKey(plugin, c.Key) {
				return fmt.Errorf("data node snapshot channel %d uses unsupported task plugin %q", c.ID, chSetting.TaskPluginKey)
			}
		}
		var channelInfo ChannelInfo
		if c.ChannelInfo != nil {
			channelInfo = ChannelInfo{
				IsMultiKey:         c.ChannelInfo.IsMultiKey,
				MultiKeySize:       c.ChannelInfo.MultiKeySize,
				MultiKeyStatusList: maps.Clone(c.ChannelInfo.MultiKeyStatusList),
				MultiKeyMode:       constant.MultiKeyMode(c.ChannelInfo.MultiKeyMode),
			}
		}
		channels = append(channels, Channel{
			Id: c.ID, Type: c.Type, Name: c.Name, Key: c.Key,
			OpenAIOrganization: c.OpenAIOrganization,
			Status:             common.ChannelStatusEnabled, Models: c.Models, Group: c.Groups,
			Priority: c.Priority, Weight: c.Weight, AutoBan: c.AutoBan, Tag: c.Tag,
			ModelMapping: c.ModelMapping, StatusCodeMapping: c.StatusMapping,
			BaseURL: c.BaseURL, Other: c.Other, OtherSettings: c.OtherSettings,
			Setting: c.Setting, ParamOverride: c.ParamOverride,
			HeaderOverride: c.HeaderOverride, ChannelInfo: channelInfo,
			CreatedTime: now,
		})
	}
	abilities := make([]Ability, 0, len(snapshot.Abilities))
	for _, a := range snapshot.Abilities {
		if skipped[a.ChannelID] {
			continue
		}
		abilities = append(abilities, Ability{
			Group: a.Group, Model: a.Model, ChannelId: a.ChannelID,
			Enabled: true, Priority: a.Priority, Weight: a.Weight,
		})
	}

	const batchSize = 200
	err := DB.Transaction(func(tx *gorm.DB) error {
		for _, m := range []any{&Token{}, &Ability{}, &Channel{}, &User{}} {
			if err := tx.Unscoped().Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(m).Error; err != nil {
				return err
			}
		}
		if len(users) > 0 {
			if err := tx.CreateInBatches(&users, batchSize).Error; err != nil {
				return err
			}
		}
		if len(tokens) > 0 {
			if err := tx.CreateInBatches(&tokens, batchSize).Error; err != nil {
				return err
			}
		}
		if len(channels) > 0 {
			if err := tx.CreateInBatches(&channels, batchSize).Error; err != nil {
				return err
			}
		}
		if len(abilities) > 0 {
			if err := tx.CreateInBatches(&abilities, batchSize).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := ApplyDataNodeOptions(snapshot.Options); err != nil {
		return err
	}
	common.OptionMapRWMutex.Lock()
	constant.CountToken = snapshot.CountToken
	common.LogConsumeEnabled = snapshot.LogConsume
	constant.ErrorLogEnabled = snapshot.ErrorLog
	common.OptionMapRWMutex.Unlock()
	dataNodeReplicaPtr.Store(&dataNodeReplica{db: DB, users: replicaUsers, tokens: replicaTokens})
	if common.MemoryCacheEnabled {
		InitChannelCache()
	}
	RefreshDataNodeModelEndpoints()
	return nil
}
