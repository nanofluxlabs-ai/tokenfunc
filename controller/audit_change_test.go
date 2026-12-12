package controller

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestAuditOptionChangeRecordsValuesByKeyKind(t *testing.T) {
	cases := []struct {
		name   string
		key    string
		before string
		after  string
		want   map[string]any
	}{
		{
			name:   "plain value keeps both sides",
			key:    "QuotaForNewUser",
			before: "100",
			after:  "200",
			want:   map[string]any{"key": "QuotaForNewUser", "before": "100", "after": "200"},
		},
		{
			name:   "secret only records whether it is set",
			key:    "payment_setting.epay_merchant_private_key",
			before: "",
			after:  "MIIEvQIBADANBg",
			want:   map[string]any{"key": "payment_setting.epay_merchant_private_key", "before": "", "after": auditRedactedValue},
		},
		{
			name:   "lower-case token suffix is also redacted",
			key:    "telegram.bot_token",
			before: "123:abc",
			after:  "456:def",
			want:   map[string]any{"key": "telegram.bot_token", "before": auditRedactedValue, "after": auditRedactedValue},
		},
		{
			name:   "public key is not a secret",
			key:    "payment_setting.epay_platform_public_key",
			before: "pub-1",
			after:  "pub-2",
			want:   map[string]any{"key": "payment_setting.epay_platform_public_key", "before": "pub-1", "after": "pub-2"},
		},
		{
			name:   "json objects record only changed keys",
			key:    "GroupRatio",
			before: `{"default":1,"vip":0.8,"gone":2}`,
			after:  `{"default":1,"vip":0.5,"new":3}`,
			want: map[string]any{"key": "GroupRatio", "diff": map[string]any{
				"vip":  map[string]any{"from": float64(0.8), "to": float64(0.5)},
				"gone": map[string]any{"from": float64(2), "to": nil},
				"new":  map[string]any{"from": nil, "to": float64(3)},
			}},
		},
		{
			name:   "first write of a json object diffs against an empty object",
			key:    "tokenfunc_group_setting.channel_groups",
			before: "",
			after:  `{"pool_a":{"label":"A","order":0}}`,
			want: map[string]any{"key": "tokenfunc_group_setting.channel_groups", "diff": map[string]any{
				"pool_a": map[string]any{"from": nil, "to": map[string]any{"label": "A", "order": float64(0)}},
			}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, auditOptionChange(tc.key, tc.before, tc.after))
		})
	}
}

func TestAuditOptionChangeSummarizesOversizedValues(t *testing.T) {
	long := strings.Repeat("x", auditValueMaxBytes+1)
	change := auditOptionChange("SystemText", "short", long)
	assert.Equal(t, "short", change["before"])
	after, ok := change["after"].(string)
	require.True(t, ok)
	assert.True(t, strings.HasPrefix(after, "[4097 bytes, sha256 "), after)
	assert.NotContains(t, after, "xxxx")
}

func TestAuditValuesDiffCapsEntriesAndIgnoresEqualValues(t *testing.T) {
	before := map[string]any{"same": 1, "float": float64(2)}
	after := map[string]any{"same": float64(1), "float": 2}
	for i := range auditDiffMaxEntries + 5 {
		after[strings.Repeat("k", i+1)] = i
	}
	diff, omitted := auditValuesDiff(before, after)
	assert.Equal(t, 5, omitted)
	assert.Len(t, diff, auditDiffMaxEntries)
	assert.NotContains(t, diff, "same")
	assert.NotContains(t, diff, "float")
}

func TestAuditModelPricingChangesDiffsConfiguredValuesPerModel(t *testing.T) {
	before := &model.ModelPricingSnapshot{Entries: []model.ModelPricingEntry{
		{ModelName: "gpt-x", Configured: model.PricingValues{"billing_setting.billing_mode": "expr", "billing_setting.billing_expr": "input*1"}},
	}}
	after := &model.ModelPricingSnapshot{Entries: []model.ModelPricingEntry{
		{ModelName: "gpt-x", Configured: model.PricingValues{"billing_setting.billing_mode": "expr", "billing_setting.billing_expr": "input*2"}},
		{ModelName: "new-model", Configured: model.PricingValues{"ModelRatio": float64(1.5)}},
	}}
	changes := auditModelPricingChanges(before, after)
	require.Len(t, changes, 2)
	assert.Equal(t, map[string]any{"model": "gpt-x", "diff": map[string]any{
		"billing_setting.billing_expr": map[string]any{"from": "input*1", "to": "input*2"},
	}}, changes[0])
	assert.Equal(t, map[string]any{"model": "new-model", "diff": map[string]any{
		"ModelRatio": map[string]any{"from": nil, "to": float64(1.5)},
	}}, changes[1])
	assert.Nil(t, auditModelPricingChanges(before, nil))
}

// 保存请求策略只记一条 generic 时事后查不出改了哪个开关：改了的键要带前后值，没改的键不进审计
func TestUpdateRequestPolicyAuditsChangedKeysWithBeforeAndAfter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.AuditLog{}, &model.User{}, &model.SystemTask{}))
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousRedis := common.RedisEnabled
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	const modeKey = "tokenfunc_upstream_error_setting.mode"
	const builtinKey = "tokenfunc_upstream_error_setting.builtin_rules_enabled"
	before := model.CurrentRequestPolicy().Options
	previousMode, previousBuiltin := before[modeKey], before[builtinKey]
	require.NotEqual(t, "enforce", previousMode)
	// 测试进程里 OptionMap 可能还没初始化，保存会往里写
	common.OptionMapRWMutex.Lock()
	previousOptionMap := common.OptionMap
	common.OptionMap = maps.Clone(before)
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		require.NoError(t, model.UpdateRequestPolicyOptions(map[string]string{modeKey: previousMode}))
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousOptionMap
		common.OptionMapRWMutex.Unlock()
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		common.RedisEnabled = previousRedis
	})

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	body := `{"options":{"` + modeKey + `":"enforce","` + builtinKey + `":"` + previousBuiltin + `"},"expected":{}}`
	c.Request = httptest.NewRequest(http.MethodPatch, "/api/option/request_policy", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("id", 1)
	c.Set("role", common.RoleRootUser)
	c.Set("username", "root")
	UpdateRequestPolicy(c)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

	var audits []model.AuditLog
	require.NoError(t, db.Where("action = ?", "request_policy.update").Find(&audits).Error)
	require.Len(t, audits, 1)
	assert.Equal(t, "Updated request policy: "+modeKey, audits[0].Content)
	require.NotNil(t, audits[0].Other.Op)
	params, err := common.Marshal(audits[0].Other.Op.Params)
	require.NoError(t, err)
	assert.Contains(t, string(params), `"keys":"`+modeKey+`"`)
	assert.Contains(t, string(params), `{"after":"enforce","before":"`+previousMode+`","key":"`+modeKey+`"}`)
	assert.NotContains(t, string(params), builtinKey, "未变化的键不进审计")
}
