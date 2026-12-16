package model

import (
	"fmt"
	"os"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/nodebilling"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/gorm"
)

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
// the original key never reaches this node. Pricing options are applied to
// memory only after the replica transaction commits.
func ApplyDataNodeSnapshot(snapshot *nodebilling.Snapshot) error {
	if snapshot == nil {
		return fmt.Errorf("data node snapshot is nil")
	}
	now := time.Now().Unix()
	err := DB.Transaction(func(tx *gorm.DB) error {
		for _, model := range []any{&Token{}, &Ability{}, &Channel{}, &User{}} {
			if err := tx.Unscoped().Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(model).Error; err != nil {
				return err
			}
		}
		for _, u := range snapshot.Users {
			setting, err := common.Marshal(dto.UserSetting{RecordIpLog: u.RecordIP, Language: u.Language})
			if err != nil {
				return err
			}
			user := User{
				Id: u.ID, Username: u.Username, Password: "!data-node-snapshot!",
				AffCode: fmt.Sprintf("dn%d", u.ID), Status: common.UserStatusEnabled,
				Group: u.Group, Setting: string(setting), AuthVersion: 1, CreatedAt: now,
			}
			if err := tx.Create(&user).Error; err != nil {
				return err
			}
		}
		for _, t := range snapshot.Tokens {
			token := Token{
				Id: t.ID, UserId: t.UserID, Key: t.Lookup, Name: t.Name,
				Status: common.TokenStatusEnabled, ExpiredTime: t.Expires,
				RemainQuota: t.RemainQuota, UnlimitedQuota: t.Unlimited,
				ModelLimitsEnabled: t.LimitsEnabled, ModelLimits: t.Models,
				AllowIps: t.AllowIPs, Group: t.Group, CreatedTime: now,
			}
			if err := tx.Create(&token).Error; err != nil {
				return err
			}
		}
		for _, c := range snapshot.Channels {
			channel := Channel{
				Id: c.ID, Type: c.Type, Name: c.Name, Key: c.Key,
				Status: common.ChannelStatusEnabled, Models: c.Models, Group: c.Groups,
				Priority: c.Priority, Weight: c.Weight, ModelMapping: c.ModelMapping,
				StatusCodeMapping: c.StatusMapping, BaseURL: c.BaseURL,
				Other: c.Other, OtherSettings: c.OtherSettings, Setting: c.Setting,
				CreatedTime: now,
			}
			if err := tx.Create(&channel).Error; err != nil {
				return err
			}
		}
		for _, a := range snapshot.Abilities {
			ability := Ability{
				Group: a.Group, Model: a.Model, ChannelId: a.ChannelID,
				Enabled: true, Priority: a.Priority, Weight: a.Weight,
			}
			if err := tx.Create(&ability).Error; err != nil {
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
	constant.CountToken = snapshot.CountToken
	common.LogConsumeEnabled = snapshot.LogConsume
	if common.MemoryCacheEnabled {
		InitChannelCache()
	}
	return nil
}
