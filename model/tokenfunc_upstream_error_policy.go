package model

import "github.com/QuantumNous/new-api/setting/operation_setting"

// TokenFunc 二开：上游错误策略的运行时读取口。
//
// 返回当前生效的全局配置快照；对象在 Store 后不再改写，可安全并发读，调用方不要修改。
// 不直接读 operation_setting 里注册的结构体：option 写入时它会被原地反射改写，slice / map 字段并发读有竞态。
func CurrentUpstreamErrorPolicy() *operation_setting.UpstreamErrorSetting {
	if setting := CurrentRequestPolicy().UpstreamError; setting != nil {
		return setting
	}
	// 启动早期或测试夹具里快照可能还没建出来，退回默认值的副本
	fallback := *operation_setting.GetUpstreamErrorSetting()
	return &fallback
}
