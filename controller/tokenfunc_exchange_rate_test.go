package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func exchangeRateReferenceRequest(t *testing.T, sourceHandler http.HandlerFunc) (int, map[string]any) {
	t.Helper()
	source := httptest.NewServer(sourceHandler)
	t.Cleanup(source.Close)
	previousURL := exchangeRateReferenceSourceURL
	exchangeRateReferenceSourceURL = source.URL
	t.Cleanup(func() { exchangeRateReferenceSourceURL = previousURL })
	service.InitHttpClient()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/tokenfunc/exchange-rate/reference", nil)
	GetExchangeRateReference(ctx)
	body := map[string]any{}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body), recorder.Body.String())
	return recorder.Code, body
}

func TestExchangeRateReferenceSuggestsMarkupOverMarketRate(t *testing.T) {
	previousRate := operation_setting.USDExchangeRate
	operation_setting.USDExchangeRate = 6.68
	t.Cleanup(func() { operation_setting.USDExchangeRate = previousRate })

	status, body := exchangeRateReferenceRequest(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"amount":1.0,"base":"USD","date":"2026-12-10","rates":{"CNY":7.05}}`))
	})

	require.Equal(t, http.StatusOK, status)
	require.Equal(t, true, body["success"])
	data := body["data"].(map[string]any)
	assert.Equal(t, "2026-12-10", data["date"])
	assert.InDelta(t, 7.05, data["market_rate"], 1e-9)
	assert.InDelta(t, 7.19, data["suggested_rate"], 1e-9, "市场价上浮 2% 并保留两位")
	assert.InDelta(t, 6.68, data["current_rate"], 1e-9, "带回当前挂牌汇率供对比")
	assert.Equal(t, 6.68, operation_setting.USDExchangeRate, "参考接口只读，不改挂牌汇率")
}

func TestExchangeRateReferenceRejectsSourceFailures(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"source returns server error": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		},
		"source omits the CNY rate": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"date":"2026-12-10","rates":{"EUR":0.9}}`))
		},
		"source returns malformed json": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"rates":`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			status, body := exchangeRateReferenceRequest(t, handler)
			assert.Equal(t, http.StatusBadGateway, status)
			assert.Equal(t, false, body["success"])
		})
	}
}
