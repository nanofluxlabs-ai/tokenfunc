package model

import "time"

// EstimateChannelTraffic 估算渠道近 24 小时的请求数与用户数（消费 + 错误日志），供整渠道抓包创建前确认（TokenFunc 二开）
func EstimateChannelTraffic(channelID int, now time.Time) (requests int64, users int64, err error) {
	since := now.Add(-24 * time.Hour).Unix()
	query := LOG_DB.Model(&Log{}).
		Where("channel_id = ? AND created_at >= ? AND type IN ?", channelID, since, []int{LogTypeConsume, LogTypeError})
	if err = query.Count(&requests).Error; err != nil {
		return 0, 0, err
	}
	err = LOG_DB.Model(&Log{}).
		Where("channel_id = ? AND created_at >= ? AND type IN ?", channelID, since, []int{LogTypeConsume, LogTypeError}).
		Distinct("user_id").Count(&users).Error
	return requests, users, err
}
