package model_setting

// TokenFunc 二开：/v1/models 的 owned_by 对外别名。
//
// 上游把模型优先命中的渠道类型 adaptor 名直接当 owned_by 输出，sub2api / newapi 这类中转渠道
// 会把后端供应商暴露给调用方。这里按渠道类型配置一张「渠道类型 → 对外名」映射，
// 输出时先查映射，未配置的类型保持上游行为。
//
// 注意：映射按渠道类型整体生效。号池类渠道可能同时转发多家厂商的模型，统一映射成某一家
// 厂商名会把其他厂商的模型标错；推荐配中性值（如 custom）。这是配置者的责任，代码不按模型名推断。

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/types"
)

// OwnedByAliasesOptionKey 系统设置里映射表的完整键名，值是 {"<渠道类型>":"<对外名>"} 的 JSON
const OwnedByAliasesOptionKey = "tokenfunc_model_setting.owned_by_aliases"

// OwnedByAliasMaxLength 对外名的最大长度（按 rune）
const OwnedByAliasMaxLength = 64

// TokenFuncModelSetting 二开的模型相关设置，目前只有 owned_by 别名一项
type TokenFuncModelSetting struct {
	OwnedByAliases *types.RWMap[int, string] `json:"owned_by_aliases"`
}

var tokenFuncModelSetting = TokenFuncModelSetting{
	OwnedByAliases: types.NewRWMap[int, string](),
}

func init() {
	config.GlobalConfig.Register("tokenfunc_model_setting", &tokenFuncModelSetting)
}

// GetOwnedByAlias 返回渠道类型配置的对外名；未配置或配置为空白时返回 false
func GetOwnedByAlias(channelType int) (string, bool) {
	aliases := tokenFuncModelSetting.OwnedByAliases
	if aliases == nil {
		return "", false
	}
	alias, ok := aliases.Get(channelType)
	if !ok {
		return "", false
	}
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return "", false
	}
	return alias, true
}

// ValidateOwnedByAliasesJSON 保存前校验映射表：键必须是合法渠道类型，值必须是 1-64 个不含空白与控制字符的字符
func ValidateOwnedByAliasesJSON(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	var aliases map[string]string
	if err := common.UnmarshalJsonStr(value, &aliases); err != nil {
		return common.NewMessage("Model owner aliases must be a JSON object of channel type to owner name")
	}
	for key, alias := range aliases {
		channelType, err := strconv.Atoi(key)
		if err != nil || channelType <= 0 || channelType >= constant.ChannelTypeDummy {
			return common.NewMessage("Model owner aliases contain an unknown channel type {{key}}", map[string]any{"key": key})
		}
		if !isValidOwnedByAlias(alias) {
			return common.NewMessage("Model owner alias for channel type {{key}} must be 1-64 characters without spaces", map[string]any{"key": key})
		}
	}
	return nil
}

func isValidOwnedByAlias(alias string) bool {
	if alias == "" || utf8.RuneCountInString(alias) > OwnedByAliasMaxLength {
		return false
	}
	for _, r := range alias {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}
