package controller

import (
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

func filterPricingByUsableGroups(pricing []model.Pricing, usableGroup map[string]string) []model.Pricing {
	if len(pricing) == 0 {
		return pricing
	}
	if len(usableGroup) == 0 {
		return []model.Pricing{}
	}

	filtered := make([]model.Pricing, 0, len(pricing))
	for _, item := range pricing {
		// The pricing cache is shared by all viewers.
		groups := make([]string, 0, len(item.EnableGroup))
		for _, group := range item.EnableGroup {
			if _, ok := usableGroup[group]; ok || group == "all" {
				groups = append(groups, group)
			}
		}
		if len(groups) > 0 {
			item.EnableGroup = groups
			filtered = append(filtered, item)
		}
	}
	return filtered
}

// GetPricing 模型广场数据。TokenFunc 二开：只展示访问者所在用户分组可见的渠道分组及其模型，与令牌分组下拉同源；
// 游客按新注册用户的默认用户分组（default）看，价格一律是渠道分组基准倍率（牌价），登录用户按自己分组的覆盖价；
// 没有任何模型的分组不展示。
func GetPricing(c *gin.Context) {
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	viewerGroup := userGroup
	if viewerGroup == "" {
		viewerGroup = setting.DefaultGroupKey
	}
	usableGroup := service.GetUserUsableGroups(viewerGroup)
	pricing := filterPricingByUsableGroups(model.GetPricing(), usableGroup)

	// 只保留有模型挂着的分组；auto 留给自动分组链展示
	groupsWithModels := map[string]struct{}{"auto": {}}
	for _, item := range pricing {
		for _, group := range item.EnableGroup {
			groupsWithModels[group] = struct{}{}
		}
	}
	groupDescriptions := map[string]string{}
	for _, entry := range setting.ListChannelGroups() {
		if _, ok := usableGroup[entry.Key]; !ok {
			continue
		}
		usableGroup[entry.Key] = entry.Label
		if entry.Description != "" {
			groupDescriptions[entry.Key] = entry.Description
		}
	}
	for group := range usableGroup {
		if _, ok := groupsWithModels[group]; !ok {
			delete(usableGroup, group)
			delete(groupDescriptions, group)
		}
	}

	groupRatio := ratio_setting.GetGroupRatioCopy()
	for group := range groupRatio {
		if _, ok := usableGroup[group]; !ok {
			delete(groupRatio, group)
			continue
		}
		if userGroup == "" {
			continue
		}
		if ratio, ok := ratio_setting.GetGroupGroupRatio(userGroup, group); ok {
			groupRatio[group] = ratio
		}
	}

	unitInfo := currentQuotaUnitInfo()
	c.JSON(200, gin.H{
		"success":            true,
		"data":               pricing,
		"vendors":            model.GetVendors(),
		"group_ratio":        groupRatio,
		"usable_group":       usableGroup,
		"group_descriptions": groupDescriptions,
		"supported_endpoint": model.GetSupportedEndpointMap(),
		"auto_groups":        service.GetUserAutoGroup(viewerGroup),
		"model_order":        service.BuildModelSquareOrder(pricing),
		"pricing_version":    "a42d372ccf0b5dd13ecf71203521f9d2",
		// TokenFunc 二开：价格字段均为 USD / 1M tokens，这里给出额度与人民币的换算口径
		"quota_per_unit":    unitInfo.QuotaPerUnit,
		"usd_exchange_rate": unitInfo.USDExchangeRate,
		"display_currency":  unitInfo.DisplayCurrency,
	})
}

type modelSquareUsage struct {
	ModelName  string `json:"model_name"`
	Icon       string `json:"icon,omitempty"`
	VendorName string `json:"vendor_name,omitempty"`
	VendorIcon string `json:"vendor_icon,omitempty"`
	Requests   int64  `json:"requests"`
	Tokens     int64  `json:"tokens"`
}

// GetModelSquareUsage lists every model of the model square, whichever group
// can see it, with its usage for the order preview.
func GetModelSquareUsage(c *gin.Context) {
	days := c.DefaultQuery("days", "7")
	if err := operation_setting.ValidateModelSquareOption("model_square_setting.sort_days", days); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, err)
		return
	}
	dayCount, _ := strconv.Atoi(days)
	totals, err := service.GetModelUsageTotals(dayCount)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	usage := make(map[string]model.ModelUsageTotal, len(totals))
	for _, total := range totals {
		usage[total.ModelName] = total
	}
	pricing := model.GetPricing()
	vendors := make(map[int]model.PricingVendor)
	for _, vendor := range model.GetVendors() {
		vendors[vendor.ID] = vendor
	}
	rows := make([]modelSquareUsage, 0, len(pricing))
	for _, item := range pricing {
		vendor := vendors[item.VendorID]
		total := usage[item.ModelName]
		rows = append(rows, modelSquareUsage{
			ModelName:  item.ModelName,
			Icon:       item.Icon,
			VendorName: vendor.Name,
			VendorIcon: vendor.Icon,
			Requests:   total.Requests,
			Tokens:     total.Tokens,
		})
	}
	common.ApiSuccess(c, rows)
}

func ResetModelRatio(c *gin.Context) {
	defaultStr := ratio_setting.DefaultModelRatio2JSONString()
	err := model.UpdateOption("ModelRatio", defaultStr)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	err = ratio_setting.UpdateModelRatioByJSONString(defaultStr)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccessT(c, "Model ratios reset", nil)
}
