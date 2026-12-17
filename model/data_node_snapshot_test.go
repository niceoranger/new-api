package model

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	_ "github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestApplyDataNodeSnapshotRebuildsLocalReplicaWithoutRawKeys(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	oldDB, oldLogDB := DB, LOG_DB
	DB, LOG_DB = db, db
	oldRedis, oldDataNode := common.RedisEnabled, common.IsDataNode
	oldMemory, oldConsume := common.MemoryCacheEnabled, common.LogConsumeEnabled
	common.RedisEnabled, common.IsDataNode = false, true
	common.MemoryCacheEnabled, common.LogConsumeEnabled = false, true
	t.Setenv("DATA_NODE_ID", "node-a")
	secret := strings.Repeat("s", 32)
	t.Setenv("DATA_NODE_SECRET", secret)
	previousModelRatio := ratio_setting.ModelRatio2JSONString()
	previousGroupRatio := ratio_setting.GroupRatio2JSONString()
	previousGroupGroupRatio := ratio_setting.GroupGroupRatio2JSONString()
	common.OptionMapRWMutex.Lock()
	previousOptions := maps.Clone(common.OptionMap)
	common.OptionMapRWMutex.Unlock()
	InitOptionMap()
	t.Cleanup(func() {
		DB, LOG_DB = oldDB, oldLogDB
		common.RedisEnabled, common.IsDataNode = oldRedis, oldDataNode
		common.MemoryCacheEnabled, common.LogConsumeEnabled = oldMemory, oldConsume
		require.NoError(t, conn.Close())
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptions
		common.OptionMapRWMutex.Unlock()
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousModelRatio))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousGroupRatio))
		require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(previousGroupGroupRatio))
	})
	require.NoError(t, migrateDataNodeDB())

	allowIPs := ""
	rawKey := "sk-data-node-api-key"
	snapshot := &nodebilling.Snapshot{
		Version: 1,
		Users:   []nodebilling.SnapshotUser{{ID: 11, Username: "node-user", Group: "default", RecordIP: true, Language: "zh"}},
		Tokens: []nodebilling.SnapshotToken{{
			ID: 22, UserID: 11, Lookup: nodebilling.TokenLookup([]byte(secret), "node-a", rawKey),
			Name: "node-token", Expires: -1, Group: "default", AllowIPs: &allowIPs, Unlimited: true,
		}},
		Channels: []nodebilling.SnapshotChannel{{
			ID: 33, Type: 1, Name: "node-channel", Key: "upstream-secret-key",
			Models: "gpt-4o-mini", Groups: "default",
		}},
		Abilities:  []nodebilling.SnapshotAbility{{ChannelID: 33, Model: "gpt-4o-mini", Group: "default"}},
		Options:    DataNodeOptions(),
		CountToken: false, LogConsume: true,
	}
	require.NoError(t, ApplyDataNodeSnapshot(snapshot))

	token, err := GetTokenByKey(rawKey, false)
	require.NoError(t, err)
	assert.Equal(t, 22, token.Id)
	assert.Equal(t, rawKey, token.Key)
	_, err = ValidateUserToken(rawKey)
	require.NoError(t, err)

	var stored Token
	require.NoError(t, db.First(&stored, 22).Error)
	assert.Equal(t, snapshot.Tokens[0].Lookup, stored.Key)
	assert.NotEqual(t, rawKey, stored.Key)
	settingMap, err := GetUserSetting(11, true)
	require.NoError(t, err)
	assert.Equal(t, "zh", settingMap.Language)
	var count int64
	require.NoError(t, db.Model(&Channel{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
	require.NoError(t, db.Model(&Ability{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)

	// Enabling memory cache with an un-ratioed/missing group in channel.Groups
	// must not panic, and multi-key / override / role fields must be preserved.
	common.MemoryCacheEnabled = true
	org := "org-123"
	tag := "overseas"
	autoBan := 1
	headerOverride := `{"X-Custom":"1"}`
	paramOverride := `{"temperature":0.2}`
	snapshot.Users[0].IsAdmin = true
	snapshot.Users[0].AcceptUnsetRatioModel = true
	snapshot.Tokens[0].AutoGroups = `["default"]`
	snapshot.Tokens[0].CrossGroupRetry = true
	snapshot.Channels = []nodebilling.SnapshotChannel{
		{
			ID: 33, Type: constant.ChannelTypeOpenAI, Name: "multi-channel", Key: "k1\nk2",
			OpenAIOrganization: &org, Models: "gpt-4o-mini", Groups: "default, missing-group",
			AutoBan: &autoBan, Tag: &tag, HeaderOverride: &headerOverride, ParamOverride: &paramOverride,
			ChannelInfo: &nodebilling.SnapshotChannelInfo{
				IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: string(constant.MultiKeyModePolling),
				MultiKeyStatusList: map[int]int{0: common.ChannelStatusEnabled, 1: common.ChannelStatusEnabled},
			},
		},
		{
			ID: 36, Type: constant.ChannelTypeOpenAI, Name: "orphan", Key: "unused", Models: "orphan-model",
		},
		{
			ID: 34, Type: constant.ChannelTypeOpenAI, Name: "backup-channel", Key: "k-backup",
			Models: "gpt-4o-mini", Groups: "default", AutoBan: &autoBan,
		},
	}
	snapshot.Abilities = []nodebilling.SnapshotAbility{
		{ChannelID: 33, Model: "gpt-4o-mini", Group: "default"},
		{ChannelID: 34, Model: "gpt-4o-mini", Group: "default"},
		{ChannelID: 36, Model: "orphan-model", Group: "default"},
	}
	require.NoError(t, ApplyDataNodeSnapshot(snapshot))
	orphan, err := GetRandomSatisfiedChannel("default", "orphan-model", 0, nil)
	require.NoError(t, err)
	assert.Nil(t, orphan)
	require.NoError(t, db.Model(&Ability{}).Where("channel_id = ?", 36).Count(&count).Error)
	assert.Zero(t, count)
	assert.True(t, IsAdmin(11))
	settingMap, err = GetUserSetting(11, true)
	require.NoError(t, err)
	assert.True(t, settingMap.AcceptUnsetRatioModel)

	// In-memory replica serves token lookups even without querying SQLite.
	token, err = GetTokenByKey(rawKey, false)
	require.NoError(t, err)
	assert.Equal(t, `["default"]`, token.AutoGroups)
	assert.True(t, token.CrossGroupRetry)
	_, err = GetTokenByKey("unknown-key", false)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	cachedCh, err := CacheGetChannel(33)
	require.NoError(t, err)
	assert.True(t, cachedCh.ChannelInfo.IsMultiKey)
	assert.True(t, cachedCh.GetAutoBan())
	assert.Equal(t, "org-123", *cachedCh.OpenAIOrganization)
	assert.Equal(t, headerOverride, *cachedCh.HeaderOverride)
	assert.Equal(t, paramOverride, *cachedCh.ParamOverride)
	assert.NotEmpty(t, GetModelSupportEndpointTypes("gpt-4o-mini"))

	// Local cooldown deprioritizes failing channels and keys without mutating the snapshot.
	MarkDataNodeChannelKeyCooldown(33, 0, time.Minute)
	key, idx, keyErr := cachedCh.GetNextEnabledKey()
	require.Nil(t, keyErr)
	assert.Equal(t, 1, idx)
	assert.Equal(t, "k2", key)

	MarkDataNodeChannelCooldown(33, time.Minute)
	assert.True(t, IsDataNodeChannelInCooldown(33))
	selected, err := GetRandomSatisfiedChannel("default", "gpt-4o-mini", 0, nil)
	require.NoError(t, err)
	require.NotNil(t, selected)
	assert.Equal(t, 34, selected.Id)
	MarkDataNodeChannelCooldown(34, time.Minute)
	fallback, err := GetRandomSatisfiedChannel("default", "gpt-4o-mini", 0, nil)
	require.NoError(t, err)
	require.NotNil(t, fallback, "cooldown must fall back when all candidates are cooling down")
	ClearDataNodeChannelCooldown(33)
	ClearDataNodeChannelCooldown(34)
	assert.False(t, IsDataNodeChannelInCooldown(33))

	// Data node plugin restriction permits only built-in static-API-key providers
	// and rejects unsupported task plugin channels or non-static credentials.
	prevDisabled := jsplugin.DefaultRegistry.Snapshot().DisabledFactory
	t.Cleanup(func() { jsplugin.DefaultRegistry.SetDisabledFactoryKeys(prevDisabled) })
	jsplugin.DefaultRegistry.RestrictToStaticAPIKeyProviders()
	_, xaiOK := jsplugin.DefaultRegistry.ActiveFactory("xai-api")
	_, codexOK := jsplugin.DefaultRegistry.ActiveFactory("codex")
	assert.True(t, xaiOK)
	assert.False(t, codexOK)

	xaiSetting := `{"task_plugin_key":"xai-api"}`
	codexSetting := `{"task_plugin_key":"codex"}`
	xaiCred, err := (jsplugin.Credential{Plugin: "xai-api", Data: json.RawMessage(`{"api_key":"sk-xai-static"}`)}).Line()
	require.NoError(t, err)
	expiringCred, err := (jsplugin.Credential{Plugin: "xai-api", Data: json.RawMessage(`{"api_key":"sk-xai-exp"}`), ExpiresAt: 1_900_000_000}).Line()
	require.NoError(t, err)

	snapshot.Channels = []nodebilling.SnapshotChannel{{
		ID: 35, Type: constant.ChannelTypeTaskPlugin, Name: "xai-node", Key: xaiCred,
		Setting: &xaiSetting, Models: "grok-3", Groups: "default",
	}}
	snapshot.Abilities = []nodebilling.SnapshotAbility{{ChannelID: 35, Model: "grok-3", Group: "default"}}
	require.NoError(t, ApplyDataNodeSnapshot(snapshot))
	assert.NotEmpty(t, GetModelSupportEndpointTypes("grok-3"))
	selected, err = GetRandomSatisfiedChannel("default", "grok-3", 0, nil)
	require.NoError(t, err)
	require.NotNil(t, selected)
	assert.Equal(t, 35, selected.Id)

	for _, bad := range []nodebilling.SnapshotChannel{
		{ID: 36, Type: constant.ChannelTypeTaskPlugin, Name: "nil-setting", Key: "sk", Models: "m", Groups: "default"},
		{ID: 37, Type: constant.ChannelTypeTaskPlugin, Name: "codex-ch", Key: "sk", Setting: &codexSetting, Models: "m", Groups: "default"},
		{ID: 38, Type: constant.ChannelTypeTaskPlugin, Name: "expiring-ch", Key: expiringCred, Setting: &xaiSetting, Models: "m", Groups: "default"},
	} {
		snapshot.Channels = []nodebilling.SnapshotChannel{bad}
		snapshot.Abilities = []nodebilling.SnapshotAbility{{ChannelID: bad.ID, Model: bad.Models, Group: "default"}}
		assert.Error(t, ApplyDataNodeSnapshot(snapshot), bad.Name)
	}
}
