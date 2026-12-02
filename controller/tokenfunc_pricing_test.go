package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 分组定价迁移后基线 UserUsableGroups 只剩 auto。模型广场对未登录用户必须按 default 用户分组展示，
// 否则空分组会把所有模型过滤掉；登录的企业用户仍只看到自己勾选的渠道分组。
func TestGetPricingAnonymousUsesDefaultUserGroup(t *testing.T) {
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
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"ent_pool":1.5}`))
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"default":{"default":0.8}}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"auto":"Auto"}`))
	require.NoError(t, config.UpdateConfigFromMap(groupCfg, map[string]string{
		"group_special_usable_group": `{"ent_std":{"+:ent_pool":"Acme pool"}}`,
	}))

	channel := &model.Channel{Type: 1, Key: "sk-pricing-test", Name: "pricing-test", Status: 1}
	require.NoError(t, model.DB.Create(channel).Error)
	abilities := []model.Ability{
		{Group: "default", Model: "gpt-public", ChannelId: channel.Id, Enabled: true},
		{Group: "ent_pool", Model: "ent-only", ChannelId: channel.Id, Enabled: true},
	}
	require.NoError(t, model.DB.Create(&abilities).Error)
	model.InvalidatePricingCache()

	enterpriseUser := newCreditBillingUser(t, "pricing-ent", 100, 0)
	require.NoError(t, model.DB.Model(enterpriseUser).Update("group", "ent_std").Error)

	call := func(userId int) map[string]any {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
		if userId != 0 {
			c.Set("id", userId)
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

	anonymous := call(0)
	assert.Equal(t, []string{"auto", "default"}, keysOf(anonymous["usable_group"]), "游客可见分组与新注册用户一致")
	assert.Equal(t, []string{"gpt-public"}, modelsOf(anonymous), "企业专属池的模型不对游客暴露")
	assert.Equal(t, map[string]any{"default": 0.8}, anonymous["group_ratio"], "倍率按 GroupGroupRatio[default] 覆盖")

	enterprise := call(enterpriseUser.Id)
	assert.Equal(t, []string{"auto", "ent_pool", "ent_std"}, keysOf(enterprise["usable_group"]))
	assert.Equal(t, []string{"ent-only"}, modelsOf(enterprise), "登录用户不受游客回退影响")
	assert.Equal(t, map[string]any{"ent_pool": 1.5}, enterprise["group_ratio"])
}
