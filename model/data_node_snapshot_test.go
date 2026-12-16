package model

import (
	"maps"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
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
}
