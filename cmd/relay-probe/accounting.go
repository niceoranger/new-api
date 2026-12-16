package main

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

func seedProbeDatabase(db *gorm.DB, baseURL, channelKey, fullClientKey string) error {
	tokenKey := strings.TrimPrefix(fullClientKey, "sk-")
	return db.Transaction(func(tx *gorm.DB) error {
		user := &model.User{
			Id:          probeUserID,
			Username:    "synthetic-probe",
			DisplayName: "Synthetic probe",
			Role:        common.RoleCommonUser,
			Status:      common.UserStatusEnabled,
			Group:       probeGroup,
			Quota:       probeWalletQuota,
			AuthVersion: 1,
		}
		if err := tx.Create(user).Error; err != nil {
			return err
		}
		token := &model.Token{
			Id:          probeTokenID,
			UserId:      probeUserID,
			Key:         tokenKey,
			Name:        "synthetic-probe",
			Status:      common.TokenStatusEnabled,
			RemainQuota: probeWalletQuota,
			ExpiredTime: -1,
		}
		if err := tx.Create(token).Error; err != nil {
			return err
		}
		channel := &model.Channel{
			Id:      probeChannelID,
			Type:    constant.ChannelTypeOpenAI,
			Key:     channelKey,
			Status:  common.ChannelStatusEnabled,
			Name:    "Synthetic loopback",
			Group:   probeGroup,
			Models:  probeModel,
			BaseURL: &baseURL,
		}
		if err := tx.Create(channel).Error; err != nil {
			return err
		}
		ability := &model.Ability{
			Group:     probeGroup,
			Model:     probeModel,
			ChannelId: probeChannelID,
			Enabled:   true,
			Weight:    100,
		}
		return tx.Create(ability).Error
	})
}

func readSnapshot(db *gorm.DB) (baseline, error) {
	var user model.User
	if err := db.First(&user, probeUserID).Error; err != nil {
		return baseline{}, errors.New("probe user not found")
	}
	var token model.Token
	if err := db.First(&token, probeTokenID).Error; err != nil {
		return baseline{}, errors.New("probe token not found")
	}
	var channel model.Channel
	if err := db.First(&channel, probeChannelID).Error; err != nil {
		return baseline{}, errors.New("probe channel not found")
	}
	var logs []model.Log
	if err := db.Where("type = ?", model.LogTypeConsume).Find(&logs).Error; err != nil {
		return baseline{}, errors.New("probe consume logs unavailable")
	}
	var logQuota int64
	seen := map[string]struct{}{}
	for i := range logs {
		logQuota += int64(logs[i].Quota)
		if logs[i].RequestId != "" {
			seen[logs[i].RequestId] = struct{}{}
		}
	}
	return baseline{
		userQuota:          user.Quota,
		userUsedQuota:      user.UsedQuota,
		userRequests:       user.RequestCount,
		tokenRemainQuota:   token.RemainQuota,
		tokenUsedQuota:     token.UsedQuota,
		channelUsedQuota:   channel.UsedQuota,
		consumeLogs:        len(logs),
		consumeLogQuota:    logQuota,
		distinctRequestIds: len(seen),
	}, nil
}
