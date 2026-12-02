package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestChannelOwnerNameUsesAdaptorChannelName(t *testing.T) {
	tests := []struct {
		name        string
		channelType int
		expected    string
	}{
		{
			name:        "openai",
			channelType: constant.ChannelTypeOpenAI,
			expected:    "openai",
		},
		{
			name:        "codex",
			channelType: constant.ChannelTypeCodex,
			expected:    "codex",
		},
		{
			name:        "openrouter",
			channelType: constant.ChannelTypeOpenRouter,
			expected:    "openrouter",
		},
		{
			name:        "azure fallback",
			channelType: constant.ChannelTypeAzure,
			expected:    "azure",
		},
		{
			name:        "sub2api without alias keeps adaptor name",
			channelType: constant.ChannelTypeSub2API,
			expected:    "sub2api",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, channelOwnerName(tt.channelType))
		})
	}
}

func TestBuildOpenAIModelOverridesOwnedBy(t *testing.T) {
	modelItem := buildOpenAIModel("gpt-5.4", map[string]string{"gpt-5.4": "openai"})
	require.Equal(t, "gpt-5.4", modelItem.Id)
	require.Equal(t, "openai", modelItem.OwnedBy)
}

func TestBuildOpenAIModelFallsBackToCustomForUnknownModels(t *testing.T) {
	modelItem := buildOpenAIModel("custom-test-model", nil)
	require.Equal(t, "custom-test-model", modelItem.Id)
	require.Equal(t, "custom", modelItem.OwnedBy)
}

func TestGetModelListGroupsUsesUserGroupWhenTokenGroupIsEmpty(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")

	groups, err := getModelListGroups(ctx)
	require.NoError(t, err)

	require.Equal(t, "default", groups.userGroup)
	require.Empty(t, groups.tokenGroup)
	require.Equal(t, []string{"default"}, groups.ownerGroups)
}

func TestGetModelListGroupsUsesExplicitTokenGroup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "vip")

	groups, err := getModelListGroups(ctx)
	require.NoError(t, err)

	require.Equal(t, "default", groups.userGroup)
	require.Equal(t, "vip", groups.tokenGroup)
	require.Equal(t, []string{"vip"}, groups.ownerGroups)
}

func TestGetModelListGroupsUsesFilteredTokenAutoGroupsSnapshot(t *testing.T) {
	originalMax := setting.GetMaxTokenAutoGroups()
	originalUsableGroups := setting.UserUsableGroups2JSONString()
	originalRatios := ratio_setting.GroupRatio2JSONString()
	require.NoError(t, setting.UpdateMaxTokenAutoGroups("1"))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	t.Cleanup(func() {
		require.NoError(t, setting.UpdateMaxTokenAutoGroups(fmt.Sprintf("%d", originalMax)))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalUsableGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalRatios))
	})

	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "auto")
	common.SetContextKey(ctx, constant.ContextKeyTokenAutoGroups, []string{"vip", "default"})

	groups, err := getModelListGroups(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"vip"}, groups.ownerGroups)

	common.SetContextKey(ctx, constant.ContextKeyTokenAutoGroups, []string{"vip"})
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default"}`))
	groups, err = getModelListGroups(ctx)
	require.NoError(t, err)
	require.Empty(t, groups.ownerGroups)
}

// withOwnedByAliases 注入 owned_by 别名映射，用例结束后清空（TokenFunc 二开）
func withOwnedByAliases(t *testing.T, aliasesJSON string) {
	t.Helper()
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		model_setting.OwnedByAliasesOptionKey: aliasesJSON,
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			model_setting.OwnedByAliasesOptionKey: "{}",
		}))
	})
}

func TestChannelOwnerNameUsesConfiguredAlias(t *testing.T) {
	withOwnedByAliases(t, `{"59":"custom","1":"  "}`)

	require.Equal(t, "custom", channelOwnerName(constant.ChannelTypeSub2API), "配置了别名的渠道类型用别名")
	require.Equal(t, "openai", channelOwnerName(constant.ChannelTypeOpenAI), "别名为空白视为未配置")
	require.Equal(t, "openrouter", channelOwnerName(constant.ChannelTypeOpenRouter), "未配置的渠道类型保持 adaptor 名")
}

func TestValidateOwnedByAliasesJSON(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "valid mapping", value: `{"59":"custom"}`, wantErr: false},
		{name: "empty string passes", value: "", wantErr: false},
		{name: "empty object passes", value: "{}", wantErr: false},
		{name: "array rejected", value: "[]", wantErr: true},
		{name: "non numeric key rejected", value: `{"abc":"x"}`, wantErr: true},
		{name: "zero channel type rejected", value: `{"0":"x"}`, wantErr: true},
		{name: "channel type beyond dummy rejected", value: fmt.Sprintf(`{"%d":"x"}`, constant.ChannelTypeDummy), wantErr: true},
		{name: "empty alias rejected", value: `{"59":""}`, wantErr: true},
		{name: "alias with space rejected", value: `{"59":"a b"}`, wantErr: true},
		{name: "alias too long rejected", value: fmt.Sprintf(`{"59":"%s"}`, string(make([]byte, 65))), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := model_setting.ValidateOwnedByAliasesJSON(tt.value)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

// retrieveModelAs 以 userId 的身份请求 GET /v1/models/:model 并返回原始响应体
func retrieveModelAs(t *testing.T, userId int, modelName string) []byte {
	t.Helper()
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models/"+modelName, nil)
	ctx.Params = gin.Params{{Key: "model", Value: modelName}}
	ctx.Set("id", userId)

	RetrieveModel(ctx, constant.ChannelTypeOpenAI)

	require.Equal(t, http.StatusOK, recorder.Code)
	return recorder.Body.Bytes()
}

func TestRetrieveModelFollowsPreferredChannelOwnerAndTokenScope(t *testing.T) {
	withSelfUseModeEnabled(t)
	db := setupModelListControllerTestDB(t)

	require.NoError(t, db.Create(&model.User{
		Id:       1004,
		Username: "retrieve-model-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)
	require.NoError(t, db.Create(&model.Channel{
		Id:     702,
		Type:   constant.ChannelTypeSub2API,
		Key:    "sub2api-key",
		Status: common.ChannelStatusEnabled,
		Name:   "sub2api-channel",
		Group:  "default",
		Models: "gpt-5.4",
	}).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "default",
		Model:     "gpt-5.4",
		ChannelId: 702,
		Enabled:   true,
	}).Error)
	model.InitChannelCache()

	t.Run("without alias returns adaptor name", func(t *testing.T) {
		var payload dto.OpenAIModels
		require.NoError(t, common.Unmarshal(retrieveModelAs(t, 1004, "gpt-5.4"), &payload))
		require.Equal(t, "gpt-5.4", payload.Id)
		require.Equal(t, "sub2api", payload.OwnedBy)
	})

	t.Run("with alias returns configured owner", func(t *testing.T) {
		withOwnedByAliases(t, `{"59":"custom"}`)
		var payload dto.OpenAIModels
		require.NoError(t, common.Unmarshal(retrieveModelAs(t, 1004, "gpt-5.4"), &payload))
		require.Equal(t, "custom", payload.OwnedBy)
	})

	t.Run("model outside token scope is not found even if statically known", func(t *testing.T) {
		_, statik := openAIModelsMap["gpt-4o"]
		require.True(t, statik, "gpt-4o 应在静态表里，否则本用例失去意义")
		var payload struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		require.NoError(t, common.Unmarshal(retrieveModelAs(t, 1004, "gpt-4o"), &payload))
		require.Equal(t, "model_not_found", payload.Error.Code)
	})
}
