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
