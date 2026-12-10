package operation_setting

import (
	"fmt"
	"math"
	"strconv"
)

// USDExchangeRateOptionKey 挂牌汇率在 option 表中的 key（沿用上游字段名，避免迁移）
const USDExchangeRateOptionKey = "USDExchangeRate"

// ValidateUSDExchangeRate 挂牌汇率同时决定人民币充值应付金额与人民币展示，必须是有限正数
func ValidateUSDExchangeRate(value string) error {
	number, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) || number <= 0 {
		return fmt.Errorf("%s must be a finite number greater than zero", USDExchangeRateOptionKey)
	}
	return nil
}
