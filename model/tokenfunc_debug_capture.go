package model

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// estimateTimeout 整渠道流量估算的查询上限：logs 只有 channel_id 单列索引，热门渠道扫描可能很慢，
// 超时就放弃估算（由界面提示「无法估算」），不能拖住管理接口
const estimateTimeout = 3 * time.Second

// EstimateChannelTraffic 估算渠道近 24 小时的请求数与用户数（消费 + 错误日志），供整渠道抓包创建前确认（TokenFunc 二开）
func EstimateChannelTraffic(channelID int, now time.Time) (requests int64, users int64, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), estimateTimeout)
	defer cancel()
	since := now.Add(-24 * time.Hour).Unix()
	scope := func() *gorm.DB {
		return LOG_DB.WithContext(ctx).Model(&Log{}).
			Where("channel_id = ? AND created_at >= ? AND type IN ?", channelID, since, []int{LogTypeConsume, LogTypeError})
	}
	if err = scope().Count(&requests).Error; err != nil {
		return 0, 0, err
	}
	err = scope().Distinct("user_id").Count(&users).Error
	return requests, users, err
}

// maxDebugCaptureTokenOptions 抓包任务按用户选令牌时最多返回的令牌数（按 id 倒序，新令牌在前）
const maxDebugCaptureTokenOptions = 500

// DebugCaptureTokenOption 抓包任务选令牌用的精简信息，不含令牌密钥
type DebugCaptureTokenOption struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Status int    `json:"status"`
}

// ListDebugCaptureTokenOptions 列出某个用户的令牌（id / 名称 / 状态），供管理员新建抓包任务时下拉选择（TokenFunc 二开）
func ListDebugCaptureTokenOptions(userID int) ([]DebugCaptureTokenOption, error) {
	options := make([]DebugCaptureTokenOption, 0)
	err := DB.Model(&Token{}).Select("id", "name", "status").
		Where("user_id = ?", userID).Order("id desc").Limit(maxDebugCaptureTokenOptions).
		Find(&options).Error
	return options, err
}
