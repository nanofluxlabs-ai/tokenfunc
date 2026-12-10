package model

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// GetUpstreamErrorOverride 解析渠道级上游错误策略覆盖；未配置或 JSON 不合法时返回 nil（不合法只记日志，不影响转发）
func (channel *Channel) GetUpstreamErrorOverride() *operation_setting.UpstreamErrorOverride {
	if channel == nil || channel.UpstreamErrorOverride == nil || *channel.UpstreamErrorOverride == "" {
		return nil
	}
	override, err := operation_setting.ParseUpstreamErrorOverride(*channel.UpstreamErrorOverride)
	if err != nil {
		common.SysLog(common.LogText("failed to parse upstream error override: channel_id=%d, error=%v", channel.Id, err))
		return nil
	}
	return override
}
