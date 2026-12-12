package model

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/trace_setting"
)

// GetTraceOverride 解析渠道级调用追踪覆盖；未配置或 JSON 不合法时返回 nil（不合法只记日志，不影响转发）
func (channel *Channel) GetTraceOverride() *trace_setting.TraceOverride {
	if channel == nil || channel.TraceOverride == nil || *channel.TraceOverride == "" {
		return nil
	}
	override, err := trace_setting.ParseTraceOverride(*channel.TraceOverride)
	if err != nil {
		common.SysLog(common.LogText("failed to parse trace override: channel_id=%d, error=%v", channel.Id, err))
		return nil
	}
	return override
}
