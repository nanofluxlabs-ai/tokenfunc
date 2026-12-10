package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 模型广场只展示访问者所在用户分组可见的渠道分组与模型，没有模型的分组不出现；
// 游客按 default 用户分组看、价格为基准倍率（牌价），登录用户按自己分组的覆盖价，企业折扣不会串到别人。
func TestGetPricingShowsOnlyViewerVisibleGroups(t *testing.T) {
	setupCreditBillingPostgres(t)
	// 定价缓存要联 channels 表，并预加载模型与供应商元数据
	extra := []any{&model.Channel{}, &model.Model{}, &model.Vendor{}}
	require.NoError(t, model.DB.AutoMigrate(extra...))
	t.Cleanup(func() { require.NoError(t, model.DB.Migrator().DropTable(extra...)) })

	previousRatio := ratio_setting.GroupRatio2JSONString()
	previousMatrix := ratio_setting.GroupGroupRatio2JSONString()
	previousUsable := setting.UserUsableGroups2JSONString()
	groupCfg := config.GlobalConfig.Get("group_ratio_setting")
	require.NotNil(t, groupCfg)
	previousSpecial := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup.MarshalJSONString()
	t.Cleanup(func() {
		_ = ratio_setting.UpdateGroupRatioByJSONString(previousRatio)
		_ = ratio_setting.UpdateGroupGroupRatioByJSONString(previousMatrix)
		_ = setting.UpdateUserUsableGroupsByJSONString(previousUsable)
		_ = config.UpdateConfigFromMap(groupCfg, map[string]string{"group_special_usable_group": previousSpecial})
		model.InvalidatePricingCache()
	})
	// empty_pool 只配了倍率、没有渠道挂模型
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"ent_pool":1.5,"empty_pool":2}`))
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"default":{"default":0.8},"ent_std":{"ent_pool":1.2}}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"auto":"Auto"}`))
	require.NoError(t, config.UpdateConfigFromMap(groupCfg, map[string]string{
		"group_special_usable_group": `{"ent_std":{"+:ent_pool":"Acme pool","+:empty_pool":"Empty pool"}}`,
	}))

	channel := &model.Channel{Type: 1, Key: "sk-pricing-test", Name: "pricing-test", Status: 1}
	require.NoError(t, model.DB.Create(channel).Error)
	abilities := []model.Ability{
		{Group: "default", Model: "gpt-public", ChannelId: channel.Id, Enabled: true},
		{Group: "ent_pool", Model: "ent-only", ChannelId: channel.Id, Enabled: true},
	}
	require.NoError(t, model.DB.Create(&abilities).Error)
	model.InvalidatePricingCache()

	call := func(userGroup string) map[string]any {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
		if userGroup != "" {
			common.SetContextKey(c, constant.ContextKeyUserGroup, userGroup)
		}
		GetPricing(c)
		require.Equal(t, http.StatusOK, recorder.Code)
		body := map[string]any{}
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body), recorder.Body.String())
		return body
	}
	keysOf := func(value any) []string {
		entries, _ := value.(map[string]any)
		keys := make([]string, 0, len(entries))
		for key := range entries {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		return keys
	}
	modelsOf := func(body map[string]any) []string {
		items, _ := body["data"].([]any)
		names := make([]string, 0, len(items))
		for _, item := range items {
			entry, _ := item.(map[string]any)
			names = append(names, entry["model_name"].(string))
		}
		sort.Strings(names)
		return names
	}

	anonymous := call("")
	assert.Equal(t, []string{"auto", "default"}, keysOf(anonymous["usable_group"]), "游客只看到 default 用户分组可见的渠道分组")
	assert.EqualValues(t, common.QuotaPerUnit, anonymous["quota_per_unit"], "定价接口直接给出额度换算口径")
	assert.EqualValues(t, operation_setting.USDExchangeRate, anonymous["usd_exchange_rate"])
	assert.Equal(t, operation_setting.GetQuotaDisplayType(), anonymous["display_currency"])
	assert.Equal(t, []string{"gpt-public"}, modelsOf(anonymous), "游客只看到可见分组上的模型")
	assert.Equal(t, map[string]any{"default": 1.0}, anonymous["group_ratio"], "游客看牌价，不取 default 用户分组的覆盖价")

	member := call("default")
	assert.Equal(t, []string{"gpt-public"}, modelsOf(member))
	assert.Equal(t, map[string]any{"default": 0.8}, member["group_ratio"], "default 用户分组登录后看自己的覆盖价")

	enterprise := call("ent_std")
	assert.Equal(t, []string{"auto", "ent_pool"}, keysOf(enterprise["usable_group"]), "企业用户只看到自己勾选的池；没模型的 empty_pool 与同名的 ent_std 不出现")
	assert.Equal(t, []string{"ent-only"}, modelsOf(enterprise))
	assert.Equal(t, map[string]any{"ent_pool": 1.2}, enterprise["group_ratio"], "企业用户看自己的覆盖价，default 池不可见")
}
