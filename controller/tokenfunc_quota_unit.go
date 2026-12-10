package controller

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// quotaUnitInfo 随用量 / 定价接口一起返回，告诉调用方内部额度单位怎么换算成货币（TokenFunc 二开）。
// 客户曾按日志反解出错误的 quota_per_unit，这里把换算口径直接给出来：quota ÷ quota_per_unit = USD，USD × usd_exchange_rate = CNY。
type quotaUnitInfo struct {
	QuotaPerUnit    float64 `json:"quota_per_unit"`
	USDExchangeRate float64 `json:"usd_exchange_rate"`
	// DisplayCurrency 站点当前的展示类型（USD / CNY / TOKENS / CUSTOM），浏览器端的个人切换不在此体现
	DisplayCurrency string `json:"display_currency"`
}

func currentQuotaUnitInfo() quotaUnitInfo {
	return quotaUnitInfo{
		QuotaPerUnit:    common.QuotaPerUnit,
		USDExchangeRate: operation_setting.USDExchangeRate,
		DisplayCurrency: operation_setting.GetQuotaDisplayType(),
	}
}

// pagedQuotaResponse 分页日志响应：保持 page / page_size / total / items 不变，附带额度换算口径
type pagedQuotaResponse struct {
	*common.PageInfo
	quotaUnitInfo
}

func newPagedQuotaResponse(pageInfo *common.PageInfo) pagedQuotaResponse {
	return pagedQuotaResponse{PageInfo: pageInfo, quotaUnitInfo: currentQuotaUnitInfo()}
}
