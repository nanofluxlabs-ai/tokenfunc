package controller

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
)

// exchangeRateReferenceSourceURL 参考汇率数据源：欧央行参考汇率的公开镜像，免 key；测试时改写为 httptest 地址
var exchangeRateReferenceSourceURL = "https://api.frankfurter.dev/v1/latest?from=USD&to=CNY"

const (
	exchangeRateReferenceSourceName = "European Central Bank reference rate"
	exchangeRateReferenceTimeout    = 10 * time.Second
	exchangeRateReferenceBodyLimit  = 64 << 10
	// exchangeRateSuggestedMarkup 建议挂牌价在市场价上浮 2%，覆盖收人民币付美元那部分渠道的汇率敞口
	exchangeRateSuggestedMarkup = 1.02
)

type exchangeRateReferencePayload struct {
	Date  string             `json:"date"`
	Rates map[string]float64 `json:"rates"`
}

// GetExchangeRateReference 拉取市场汇率给管理员做参考，返回市场价与建议挂牌价；只读，不改任何设置（TokenFunc 二开）
func GetExchangeRateReference(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), exchangeRateReferenceTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, exchangeRateReferenceSourceURL, nil)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	response, err := service.GetHttpClient().Do(request)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadGateway, fmt.Errorf("exchange rate source unreachable: %w", err))
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		common.ApiErrorStatus(c, http.StatusBadGateway, fmt.Errorf("exchange rate source returned HTTP %d", response.StatusCode))
		return
	}
	var payload exchangeRateReferencePayload
	if err := common.DecodeJson(io.LimitReader(response.Body, exchangeRateReferenceBodyLimit), &payload); err != nil {
		common.ApiErrorStatus(c, http.StatusBadGateway, fmt.Errorf("exchange rate source returned invalid data: %w", err))
		return
	}
	marketRate := payload.Rates["CNY"]
	if marketRate <= 0 || math.IsNaN(marketRate) || math.IsInf(marketRate, 0) {
		common.ApiErrorStatus(c, http.StatusBadGateway, fmt.Errorf("exchange rate source returned no USD/CNY rate"))
		return
	}
	common.ApiSuccess(c, gin.H{
		"source":         exchangeRateReferenceSourceName,
		"date":           payload.Date,
		"market_rate":    marketRate,
		"suggested_rate": math.Round(marketRate*exchangeRateSuggestedMarkup*100) / 100,
		"current_rate":   operation_setting.USDExchangeRate,
	})
}
