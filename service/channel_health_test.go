package service

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// 外部渠道健康态只支持 PostgreSQL，测试跑在真实 PG 上
func setupChannelHealthPostgres(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not configured")
	}
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	tables := []any{
		&model.User{}, &model.Channel{}, &model.Ability{}, &model.Option{},
		&model.ChannelHealthState{}, &model.ChannelHealthEvent{},
	}
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	previousMemoryCache := common.MemoryCacheEnabled
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	common.MemoryCacheEnabled = false
	t.Cleanup(func() {
		require.NoError(t, db.Migrator().DropTable(tables...))
		require.NoError(t, sqlDB.Close())
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SetDatabaseTypes(previousMain, previousLog)
		common.MemoryCacheEnabled = previousMemoryCache
	})
	require.NoError(t, db.Migrator().DropTable(tables...))
	require.NoError(t, db.AutoMigrate(tables...))
	// 进程内的暂停 / 待清除集合跨用例共享，空表重建一次，避免上个用例同 Id 渠道的状态残留
	model.ReloadChannelHealthStates()
	root := &model.User{Username: "root", Password: "password123", DisplayName: "root", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AffCode: "root"}
	require.NoError(t, model.DB.Create(root).Error)
}

func newHealthTestChannel(t *testing.T, id int, external bool) *model.Channel {
	t.Helper()
	channel := &model.Channel{
		Id: id, Type: constant.ChannelTypeOpenAI, Key: "sk-test", Status: common.ChannelStatusEnabled,
		Name: "channel-" + string(rune('a'+id)), Models: "gpt-4o-mini", Group: "default", IsExternal: &external,
	}
	require.NoError(t, channel.Insert())
	return channel
}

// upstreamErr 模拟上游返回的错误（与 relay 错误处理里的类型一致）
func upstreamErr(statusCode int, message string) *types.NewAPIError {
	return types.WithOpenAIError(types.OpenAIError{Message: message, Type: "upstream_error"}, statusCode)
}

func eventKinds(t *testing.T, channelId int) []string {
	t.Helper()
	events, err := model.GetChannelHealthEvents(channelId, 50)
	require.NoError(t, err)
	kinds := make([]string, 0, len(events))
	for i := len(events) - 1; i >= 0; i-- {
		kinds = append(kinds, events[i].Kind)
	}
	return kinds
}

// 接口探测只作信息：连败达阈值进入 failed 但不暂停派发（由调用方触发推理确认），failed 态下连续成功达恢复阈值恢复
func TestChannelHealthApiProbeEntersFailedWithoutPausingDispatch(t *testing.T) {
	setupChannelHealthPostgres(t)
	channel := newHealthTestChannel(t, 1, true)

	for i := range 2 {
		transition, err := RecordChannelApiProbe(channel, ChannelHealthVerdictTransient, "HTTP 502")
		require.NoError(t, err, "failure %d", i)
		assert.False(t, transition.EnteredFailed)
	}
	state, err := model.GetChannelHealthState(channel.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthUnknown, state.ApiHealth)
	assert.Equal(t, 2, state.ApiFailCount)

	transition, err := RecordChannelApiProbe(channel, ChannelHealthVerdictTransient, "HTTP 502")
	require.NoError(t, err)
	assert.True(t, transition.EnteredFailed, "第三次失败进入 failed，调用方据此发推理确认")
	assert.False(t, transition.Paused)
	state, err = model.GetChannelHealthState(channel.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthFailed, state.ApiHealth)
	assert.Equal(t, "HTTP 502", state.LastApiError)
	assert.False(t, state.DispatchPaused, "api 维度不参与派发判定")
	assert.False(t, model.IsChannelDispatchPaused(channel.Id))

	// failed 态下连续成功达到恢复阈值（默认 2）才恢复
	_, err = RecordChannelApiProbe(channel, ChannelHealthVerdictOK, "HTTP 200")
	require.NoError(t, err)
	state, err = model.GetChannelHealthState(channel.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthFailed, state.ApiHealth)
	_, err = RecordChannelApiProbe(channel, ChannelHealthVerdictOK, "HTTP 200")
	require.NoError(t, err)
	state, err = model.GetChannelHealthState(channel.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthOK, state.ApiHealth)
	assert.Equal(t, 0, state.ApiFailCount)
	assert.Empty(t, state.LastApiError)

	assert.Equal(t, []string{
		model.ChannelHealthEventProbeFailed, model.ChannelHealthEventProbeFailed,
		model.ChannelHealthEventApiFailed, model.ChannelHealthEventApiRecovered,
	}, eventKinds(t, channel.Id))
}

func TestChannelHealthRelayFailuresPauseInferenceAndOneSuccessResumes(t *testing.T) {
	setupChannelHealthPostgres(t)
	channel := newHealthTestChannel(t, 2, true)

	// 限流不计数
	RecordExternalChannelRelayFailure(channel, "", upstreamErr(429, "rate limited"))
	state, err := model.GetChannelHealthState(channel.Id)
	require.NoError(t, err)
	assert.Equal(t, 0, state.InferenceFailCount)

	RecordExternalChannelRelayFailure(channel, "", upstreamErr(502, "bad gateway"))
	RecordExternalChannelRelayFailure(channel, "", upstreamErr(503, "unavailable"))
	state, err = model.GetChannelHealthState(channel.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthFailed, state.InferenceHealth)
	assert.Equal(t, model.ChannelHealthUnknown, state.ApiHealth)
	assert.True(t, model.IsChannelDispatchPaused(channel.Id))

	// relay 一次成功直接恢复，不受恢复阈值约束
	RecordExternalChannelRelaySuccess(channel, "")
	state, err = model.GetChannelHealthState(channel.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthOK, state.InferenceHealth)
	assert.Equal(t, 0, state.InferenceFailCount)
	assert.False(t, model.IsChannelDispatchPaused(channel.Id))
	assert.Equal(t, []string{
		model.ChannelHealthEventRelayFailed, model.ChannelHealthEventDispatchPaused, model.ChannelHealthEventDispatchResumed,
	}, eventKinds(t, channel.Id))
}

// relay 首次尝试拿到的 channel 只有 Id / Type / Name（与 controller.getChannel 一致），钩子须按 Id 识别外部渠道；
// 中间的成功要清零计数，否则相隔很久的两次 5xx 也会暂停派发
func TestChannelHealthRelaySuccessClearsFailuresForBareChannel(t *testing.T) {
	setupChannelHealthPostgres(t)
	channel := newHealthTestChannel(t, 3, true)
	bare := &model.Channel{Id: channel.Id, Type: channel.Type, Name: channel.Name}

	// 与生产一致：失败路径（ProcessChannelError）传缓存里的完整渠道，成功路径传 relay 循环里的精简渠道
	RecordExternalChannelRelayFailure(channel, "", upstreamErr(503, "upstream unavailable"))
	RecordExternalChannelRelaySuccess(bare, "")
	RecordExternalChannelRelayFailure(channel, "", upstreamErr(502, "bad gateway"))

	state, err := model.GetChannelHealthState(channel.Id)
	require.NoError(t, err)
	assert.Equal(t, 1, state.InferenceFailCount)
	assert.NotEqual(t, model.ChannelHealthFailed, state.InferenceHealth)
	assert.False(t, model.IsChannelDispatchPaused(channel.Id))

	// 重启或其他实例写入后：待清除集合从库重建，relay 成功仍能清零
	require.NoError(t, model.DB.Model(&model.ChannelHealthState{}).Where("channel_id = ?", channel.Id).Update("inference_fail_count", 1).Error)
	model.ReloadChannelHealthStates()
	RecordExternalChannelRelaySuccess(bare, "")
	state, err = model.GetChannelHealthState(channel.Id)
	require.NoError(t, err)
	assert.Equal(t, 0, state.InferenceFailCount)
	assert.False(t, model.IsChannelInferencePending(channel.Id))
}

// 只按标准状态码与错误类型判定：429 与真实流量 4xx、网关自身错误不计入；401、余额耗尽立即暂停；探测的 4xx 按渠道不可用处理。
// 上游把内容安全、限流包成 500 的按临时故障计数（不解析错误文本）
func TestClassifyChannelHealthFailure(t *testing.T) {
	cases := []struct {
		name   string
		err    *types.NewAPIError
		source ChannelHealthFailureSource
		want   ChannelHealthVerdict
	}{
		{"成功", nil, ChannelHealthFailureFromRelay, ChannelHealthVerdictOK},
		{"网关自身错误", types.NewError(errors.New("count token failed"), types.ErrorCodeCountTokenFailed), ChannelHealthFailureFromRelay, ChannelHealthVerdictIgnore},
		{"传输失败", types.NewError(errors.New("dial tcp: connection refused"), types.ErrorCodeDoRequestFailed), ChannelHealthFailureFromRelay, ChannelHealthVerdictTransient},
		{"渠道密钥不可用", types.NewError(errors.New("no available key"), types.ErrorCodeChannelNoAvailableKey), ChannelHealthFailureFromRelay, ChannelHealthVerdictPermanent},
		{"内容安全包成 500 按状态码计临时故障", upstreamErr(500, "[1301][系统检测到输入或生成内容可能包含不安全或敏感内容]"), ChannelHealthFailureFromRelay, ChannelHealthVerdictTransient},
		{"并发限流包成 500 按状态码计临时故障", upstreamErr(500, "Concurrency limit exceeded for user, please retry later"), ChannelHealthFailureFromRelay, ChannelHealthVerdictTransient},
		{"429 限流", upstreamErr(429, "Rate limit reached for requests"), ChannelHealthFailureFromRelay, ChannelHealthVerdictIgnore},
		{"429 额度耗尽", upstreamErr(429, "You exceeded your current quota, please check your plan and billing details."), ChannelHealthFailureFromRelay, ChannelHealthVerdictPermanent},
		{"401 密钥失效", upstreamErr(401, "Incorrect API key provided"), ChannelHealthFailureFromRelay, ChannelHealthVerdictPermanent},
		{"403 余额不足", upstreamErr(403, "Your credit balance is too low to access the API"), ChannelHealthFailureFromRelay, ChannelHealthVerdictPermanent},
		{"503 上游不可用", upstreamErr(503, "Service temporarily unavailable"), ChannelHealthFailureFromRelay, ChannelHealthVerdictTransient},
		{"504 网关超时", upstreamErr(504, "gateway timeout"), ChannelHealthFailureFromProbe, ChannelHealthVerdictTransient},
		{"真实流量 400", upstreamErr(400, "messages: invalid role"), ChannelHealthFailureFromRelay, ChannelHealthVerdictIgnore},
		{"真实流量 404 与模型无关仍忽略", upstreamErr(404, "route not found"), ChannelHealthFailureFromRelay, ChannelHealthVerdictIgnore},
		{"真实流量 404 模型不存在", upstreamErr(404, "model not found"), ChannelHealthFailureFromRelay, ChannelHealthVerdictModelMissing},
		{"探测 400 模型不存在", upstreamErr(400, "unsupported model"), ChannelHealthFailureFromProbe, ChannelHealthVerdictModelMissing},
		{"探测 404", upstreamErr(404, "no available accounts supporting model"), ChannelHealthFailureFromProbe, ChannelHealthVerdictTransient},
		{"探测 429", upstreamErr(429, "too many requests"), ChannelHealthFailureFromProbe, ChannelHealthVerdictIgnore},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ClassifyChannelHealthFailure(tc.err, tc.source))
		})
	}

	apiCases := map[int]ChannelHealthVerdict{
		200: ChannelHealthVerdictOK, 204: ChannelHealthVerdictOK,
		401: ChannelHealthVerdictPermanent,
		403: ChannelHealthVerdictTransient, 408: ChannelHealthVerdictTransient, 502: ChannelHealthVerdictTransient,
		404: ChannelHealthVerdictIgnore, 429: ChannelHealthVerdictIgnore, 400: ChannelHealthVerdictIgnore,
	}
	for status, want := range apiCases {
		assert.Equal(t, want, ClassifyChannelApiProbeStatus(status), "status %d", status)
	}
}

// 永久故障不等阈值，一次即暂停；忽略类结果不碰状态、不写事件
func TestChannelHealthPermanentFailurePausesImmediatelyAndIgnoredLeavesStateUntouched(t *testing.T) {
	setupChannelHealthPostgres(t)
	channel := newHealthTestChannel(t, 7, true)

	RecordExternalChannelRelayFailure(channel, "", upstreamErr(429, "rate limited"))
	RecordExternalChannelRelayFailure(channel, "", upstreamErr(400, "invalid request"))
	_, err := RecordChannelInferenceProbe(channel, "", ChannelHealthVerdictIgnore, ChannelHealthScopeChannel, "rate limited")
	require.NoError(t, err)
	states, err := model.GetChannelHealthStates([]int{channel.Id})
	require.NoError(t, err)
	assert.Empty(t, states, "忽略类结果不落库")
	assert.Empty(t, eventKinds(t, channel.Id))

	RecordExternalChannelRelayFailure(channel, "", upstreamErr(401, "Incorrect API key provided"))
	assert.True(t, model.IsChannelDispatchPaused(channel.Id))
	state, err := model.GetChannelHealthState(channel.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthFailed, state.InferenceHealth)
	assert.Equal(t, []string{model.ChannelHealthEventDispatchPaused}, eventKinds(t, channel.Id))

	// 接口探测的永久故障立即进入 failed，但不暂停派发（交给推理确认）
	other := newHealthTestChannel(t, 8, true)
	transition, err := RecordChannelApiProbe(other, ChannelHealthVerdictPermanent, "HTTP 401")
	require.NoError(t, err)
	assert.True(t, transition.EnteredFailed)
	assert.False(t, transition.Paused)
}

func TestChannelHealthInferenceProbeRecoverThresholdAndManualTestShortcut(t *testing.T) {
	setupChannelHealthPostgres(t)
	channel := newHealthTestChannel(t, 3, true)

	for range 2 {
		_, err := RecordChannelInferenceProbe(channel, "", ChannelHealthVerdictTransient, ChannelHealthScopeChannel, "timeout")
		require.NoError(t, err)
	}
	assert.True(t, model.IsChannelDispatchPaused(channel.Id))

	// 推理恢复阈值默认 1：一次成功即恢复
	transition, err := RecordChannelInferenceProbe(channel, "", ChannelHealthVerdictOK, ChannelHealthScopeChannel, "")
	require.NoError(t, err)
	assert.True(t, transition.Resumed)

	for range 2 {
		_, err := RecordChannelInferenceProbe(channel, "", ChannelHealthVerdictTransient, ChannelHealthScopeChannel, "timeout")
		require.NoError(t, err)
	}
	assert.True(t, model.IsChannelDispatchPaused(channel.Id))
	// 手动测试成功也直接恢复
	RecordChannelManualTestSuccess(channel, "")
	assert.False(t, model.IsChannelDispatchPaused(channel.Id))
}

func TestChannelHealthIgnoresNonExternalChannels(t *testing.T) {
	setupChannelHealthPostgres(t)
	channel := newHealthTestChannel(t, 4, false)

	for range 5 {
		transition, err := RecordChannelApiProbe(channel, ChannelHealthVerdictTransient, "HTTP 500")
		require.NoError(t, err)
		assert.False(t, transition.Paused)
	}
	RecordExternalChannelRelayFailure(channel, "", upstreamErr(500, "boom"))
	states, err := model.GetChannelHealthStates([]int{channel.Id})
	require.NoError(t, err)
	assert.Empty(t, states)
	assert.False(t, model.IsChannelDispatchPaused(channel.Id))
	assert.Empty(t, eventKinds(t, channel.Id))
}

// DB 分发路径（GetChannel）的门在 model 包测试里覆盖（需要 initCol）
func TestChannelHealthDispatchGateSkipsPausedChannelInMemoryCache(t *testing.T) {
	setupChannelHealthPostgres(t)
	paused := newHealthTestChannel(t, 5, true)
	healthy := newHealthTestChannel(t, 6, true)
	_, err := RecordChannelInferenceProbe(paused, "", ChannelHealthVerdictPermanent, ChannelHealthScopeChannel, "HTTP 401")
	require.NoError(t, err)
	require.True(t, model.IsChannelDispatchPaused(paused.Id))

	// 内存缓存分发路径：集合随 InitChannelCache 重建
	common.MemoryCacheEnabled = true
	model.InitChannelCache()
	t.Cleanup(func() { common.MemoryCacheEnabled = false; model.InitChannelCache() })
	for range 10 {
		selected, err := model.GetRandomSatisfiedChannel("default", "gpt-4o-mini", 0, nil)
		require.NoError(t, err)
		require.NotNil(t, selected)
		assert.Equal(t, healthy.Id, selected.Id)
	}

	// 两个都暂停时无可用渠道
	_, err = RecordChannelInferenceProbe(healthy, "", ChannelHealthVerdictPermanent, ChannelHealthScopeChannel, "HTTP 401")
	require.NoError(t, err)
	selected, err := model.GetRandomSatisfiedChannel("default", "gpt-4o-mini", 0, nil)
	require.NoError(t, err)
	assert.Nil(t, selected)

	// 列表装配：外部渠道带健康态，非外部渠道为 nil
	plain := newHealthTestChannel(t, 7, false)
	channels := []*model.Channel{paused, healthy, plain}
	require.NoError(t, model.AttachChannelHealthStates(channels))
	require.NotNil(t, paused.HealthState)
	assert.True(t, paused.HealthState.DispatchPaused)
	assert.Nil(t, plain.HealthState)
}

// 推理成功证明接口可达：推理维度最终判定为 ok 时联动恢复 api 维度；反向不联动；unknown 不动
func TestChannelHealthInferenceSuccessRestoresApiDimension(t *testing.T) {
	setupChannelHealthPostgres(t)
	failApi := func(channel *model.Channel) {
		for range 3 {
			_, err := RecordChannelApiProbe(channel, ChannelHealthVerdictTransient, "HTTP 502")
			require.NoError(t, err)
		}
		state, err := model.GetChannelHealthState(channel.Id)
		require.NoError(t, err)
		require.Equal(t, model.ChannelHealthFailed, state.ApiHealth)
	}

	// 定时测试推理一次成功：api failed → ok，计数与错误清零，探测时间不动，记一条 api 维度的恢复事件
	channel := newHealthTestChannel(t, 1, true)
	failApi(channel)
	before, err := model.GetChannelHealthState(channel.Id)
	require.NoError(t, err)
	_, err = RecordChannelInferenceProbe(channel, "", ChannelHealthVerdictOK, ChannelHealthScopeChannel, "")
	require.NoError(t, err)
	state, err := model.GetChannelHealthState(channel.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthOK, state.ApiHealth)
	assert.Equal(t, model.ChannelHealthOK, state.InferenceHealth)
	assert.Equal(t, 0, state.ApiFailCount)
	assert.Empty(t, state.LastApiError)
	assert.Equal(t, before.LastApiProbeAt, state.LastApiProbeAt)
	assert.False(t, model.IsChannelDispatchPaused(channel.Id))
	assert.Equal(t, []string{
		model.ChannelHealthEventProbeFailed, model.ChannelHealthEventProbeFailed,
		model.ChannelHealthEventApiFailed, model.ChannelHealthEventApiRecovered,
	}, eventKinds(t, channel.Id))
	events, err := model.GetChannelHealthEvents(channel.Id, 1)
	require.NoError(t, err)
	require.Len(t, events, 1)
	assert.Equal(t, model.ChannelHealthDimensionApi, events[0].Dimension)
	assert.Equal(t, model.ChannelHealthSourceScheduledTest, events[0].Source)

	// 两维度都 failed 时 relay（精简渠道）一次成功同时恢复：api failed 的渠道也在待清除集合里
	both := newHealthTestChannel(t, 2, true)
	failApi(both)
	RecordExternalChannelRelayFailure(both, "", upstreamErr(502, "bad gateway"))
	RecordExternalChannelRelayFailure(both, "", upstreamErr(503, "unavailable"))
	require.True(t, model.IsChannelInferencePending(both.Id))
	RecordExternalChannelRelaySuccess(&model.Channel{Id: both.Id, Type: both.Type, Name: both.Name}, "")
	state, err = model.GetChannelHealthState(both.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthOK, state.ApiHealth)
	assert.Equal(t, model.ChannelHealthOK, state.InferenceHealth)
	assert.False(t, model.IsChannelDispatchPaused(both.Id))
	assert.False(t, model.IsChannelInferencePending(both.Id))

	// 推理恢复阈值 > 1 时以推理维度的最终判定为准：未达阈值不恢复 api
	setting := operation_setting.GetMonitorSetting()
	previous := setting.ExternalChannelInferenceRecoverThreshold
	setting.ExternalChannelInferenceRecoverThreshold = 2
	t.Cleanup(func() { setting.ExternalChannelInferenceRecoverThreshold = previous })
	slow := newHealthTestChannel(t, 3, true)
	failApi(slow)
	for range 2 {
		_, err := RecordChannelInferenceProbe(slow, "", ChannelHealthVerdictTransient, ChannelHealthScopeChannel, "timeout")
		require.NoError(t, err)
	}
	transition, err := RecordChannelInferenceProbe(slow, "", ChannelHealthVerdictOK, ChannelHealthScopeChannel, "")
	require.NoError(t, err)
	assert.False(t, transition.Resumed)
	state, err = model.GetChannelHealthState(slow.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthFailed, state.ApiHealth)
	assert.Equal(t, model.ChannelHealthFailed, state.InferenceHealth)
	transition, err = RecordChannelInferenceProbe(slow, "", ChannelHealthVerdictOK, ChannelHealthScopeChannel, "")
	require.NoError(t, err)
	assert.True(t, transition.Resumed)
	state, err = model.GetChannelHealthState(slow.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthOK, state.ApiHealth)
	assert.Equal(t, model.ChannelHealthOK, state.InferenceHealth)
	setting.ExternalChannelInferenceRecoverThreshold = previous

	// 反向不联动：推理失败不碰 api
	reverse := newHealthTestChannel(t, 4, true)
	_, err = RecordChannelApiProbe(reverse, ChannelHealthVerdictOK, "HTTP 200")
	require.NoError(t, err)
	for range 2 {
		_, err := RecordChannelInferenceProbe(reverse, "", ChannelHealthVerdictTransient, ChannelHealthScopeChannel, "timeout")
		require.NoError(t, err)
	}
	state, err = model.GetChannelHealthState(reverse.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthOK, state.ApiHealth)
	assert.Equal(t, model.ChannelHealthFailed, state.InferenceHealth)

	// 从未探测过的 api 维度保持 unknown
	fresh := newHealthTestChannel(t, 5, true)
	RecordChannelManualTestSuccess(fresh, "")
	state, err = model.GetChannelHealthState(fresh.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthUnknown, state.ApiHealth)
	assert.Equal(t, model.ChannelHealthOK, state.InferenceHealth)
	assert.Empty(t, eventKinds(t, fresh.Id))
}

// 外部渠道的测试模型：配置优先；留空时挑基准价最低的按量计费模型，按次计费 / 未定价的跳过；都没有定价时取第一个
func TestExternalChannelTestModelPicksCheapestPricedModel(t *testing.T) {
	previousRatio, previousCompletion, previousPrice := ratio_setting.ModelRatio2JSONString(), ratio_setting.CompletionRatio2JSONString(), ratio_setting.ModelPrice2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(previousRatio))
		require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(previousCompletion))
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(previousPrice))
	})
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"tf-big":5,"tf-mini":0.5,"tf-output-heavy":0.4}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"tf-big":4,"tf-mini":4,"tf-output-heavy":10}`))
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"tf-image":0.01}`))

	configured := " tf-big "
	cases := []struct {
		name      string
		models    string
		testModel *string
		want      string
	}{
		{name: "配置优先", models: "tf-mini,tf-big", testModel: &configured, want: "tf-big"},
		{name: "按倍率×(1+补全倍率)取最低，按次计费跳过", models: "tf-image,tf-big,tf-output-heavy,tf-mini", want: "tf-mini"},
		{name: "都未定价取第一个", models: "tf-unknown-a,tf-unknown-b", want: "tf-unknown-a"},
		{name: "没有模型", models: "", want: ""},
	}
	for _, tc := range cases {
		channel := &model.Channel{Models: tc.models, TestModel: tc.testModel}
		assert.Equal(t, tc.want, ExternalChannelTestModel(channel), tc.name)
	}
}

// 单 key 外部渠道的 relay 失败只进健康状态机（软屏蔽），不再被上游自动禁用改 status；非外部渠道保持上游行为
func TestProcessChannelErrorLeavesExternalChannelToHealthStateMachine(t *testing.T) {
	setupChannelHealthPostgres(t)
	previousAutoDisable, previousErrorLog := common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled
	common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled = true, false
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled, constant.ErrorLogEnabled = previousAutoDisable, previousErrorLog
	})
	external := newHealthTestChannel(t, 1, true)
	internal := newHealthTestChannel(t, 2, false)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	for _, channel := range []*model.Channel{external, internal} {
		ProcessChannelError(c, types.ChannelError{ChannelId: channel.Id, ChannelName: channel.Name, AutoBan: true}, upstreamErr(http.StatusUnauthorized, "invalid api key"), nil)
	}

	require.Eventually(t, func() bool {
		state, err := model.GetChannelHealthState(external.Id)
		return err == nil && state.DispatchPaused
	}, 5*time.Second, 50*time.Millisecond, "401 是永久故障，外部渠道立即暂停派发")
	require.Eventually(t, func() bool {
		loaded, err := model.GetChannelById(internal.Id, true)
		return err == nil && loaded.Status == common.ChannelStatusAutoDisabled
	}, 5*time.Second, 50*time.Millisecond, "非外部渠道仍被上游自动禁用")
	loaded, err := model.GetChannelById(external.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusEnabled, loaded.Status)
}

func newMultiModelHealthChannel(t *testing.T, id int, models string) *model.Channel {
	t.Helper()
	external := true
	channel := &model.Channel{
		Id: id, Type: constant.ChannelTypeOpenAI, Key: "sk-test", Status: common.ChannelStatusEnabled,
		Name: "multi-" + models, Models: models, Group: "default", IsExternal: &external,
	}
	require.NoError(t, channel.Insert())
	return channel
}

func TestClassifyChannelHealthScope(t *testing.T) {
	cases := []struct {
		name string
		err  *types.NewAPIError
		want ChannelHealthScope
	}{
		{name: "401 是渠道级", err: upstreamErr(http.StatusUnauthorized, "invalid key"), want: ChannelHealthScopeChannel},
		{name: "连不上上游是渠道级", err: types.NewError(errors.New("dial tcp: connection refused"), types.ErrorCodeDoRequestFailed), want: ChannelHealthScopeChannel},
		{name: "5xx 只算该模型", err: upstreamErr(http.StatusBadGateway, "bad gateway"), want: ChannelHealthScopeModel},
		{name: "408 只算该模型", err: upstreamErr(http.StatusRequestTimeout, "timeout"), want: ChannelHealthScopeModel},
	}
	for _, tc := range cases {
		verdict := ClassifyChannelHealthFailure(tc.err, ChannelHealthFailureFromRelay)
		assert.Equal(t, tc.want, ClassifyChannelHealthScope(tc.err, verdict), tc.name)
	}
}

// 单个模型连续 5xx 只屏蔽该模型：两条分发路径上其余模型照常派发到该渠道；该模型 relay 一次成功即清除
func TestChannelModelHealthBlocksOnlyTheFailingModel(t *testing.T) {
	setupChannelHealthPostgres(t)
	model.InitColumnNames()
	channel := newMultiModelHealthChannel(t, 1, "gpt-4o-mini,gpt-4o,o3")

	RecordExternalChannelRelayFailure(channel, "gpt-4o", upstreamErr(http.StatusBadGateway, "bad gateway"))
	assert.False(t, model.IsChannelModelDispatchPaused(channel.Id, "gpt-4o"), "未达模型级阈值（默认 2）")
	RecordExternalChannelRelayFailure(channel, "gpt-4o", upstreamErr(http.StatusServiceUnavailable, "unavailable"))
	assert.True(t, model.IsChannelModelDispatchPaused(channel.Id, "gpt-4o"))
	assert.False(t, model.IsChannelDispatchPaused(channel.Id), "单个模型坏不暂停整渠道")
	assert.False(t, model.IsChannelModelDispatchPaused(channel.Id, "gpt-4o-mini"))

	// DB 分发路径
	selected, err := model.GetRandomSatisfiedChannel("default", "gpt-4o", 0, nil)
	require.NoError(t, err)
	assert.Nil(t, selected, "该模型在唯一渠道上被屏蔽")
	selected, err = model.GetRandomSatisfiedChannel("default", "gpt-4o-mini", 0, nil)
	require.NoError(t, err)
	require.NotNil(t, selected)
	assert.Equal(t, channel.Id, selected.Id)

	// 内存缓存分发路径：集合随 InitChannelCache 从库重建
	common.MemoryCacheEnabled = true
	model.InitChannelCache()
	t.Cleanup(func() { common.MemoryCacheEnabled = false; model.InitChannelCache() })
	selected, err = model.GetRandomSatisfiedChannel("default", "gpt-4o", 0, nil)
	require.NoError(t, err)
	assert.Nil(t, selected)
	selected, err = model.GetRandomSatisfiedChannel("default", "o3", 0, nil)
	require.NoError(t, err)
	require.NotNil(t, selected)

	// 列表装配带上模型级状态
	channels := []*model.Channel{channel}
	require.NoError(t, model.AttachChannelHealthStates(channels))
	require.Len(t, channel.ModelHealthStates, 1)
	assert.Equal(t, "gpt-4o", channel.ModelHealthStates[0].Model)
	assert.Equal(t, model.ChannelHealthFailed, channel.ModelHealthStates[0].InferenceHealth)
	assert.True(t, channel.ModelHealthStates[0].DispatchPaused)
	require.NotNil(t, channel.HealthState)
	assert.False(t, channel.HealthState.DispatchPaused, "渠道级行与模型级行同表，渠道级不受模型级影响")

	// 精简渠道（relay 首次尝试只带 Id）上该模型一次成功即清除，表里不再留行
	RecordExternalChannelRelaySuccess(&model.Channel{Id: channel.Id, Type: channel.Type, Name: channel.Name}, "gpt-4o")
	assert.False(t, model.IsChannelModelDispatchPaused(channel.Id, "gpt-4o"))
	assert.False(t, model.IsChannelModelPending(channel.Id, "gpt-4o"))
	states, err := model.GetChannelModelHealthStates([]int{channel.Id})
	require.NoError(t, err)
	assert.Empty(t, states[channel.Id])

	events, err := model.GetChannelHealthEvents(channel.Id, 10)
	require.NoError(t, err)
	kinds := make([]string, 0, len(events))
	for i := len(events) - 1; i >= 0; i-- {
		assert.Equal(t, "gpt-4o", events[i].Model)
		kinds = append(kinds, events[i].Kind)
	}
	assert.Equal(t, []string{model.ChannelHealthEventRelayFailed, model.ChannelHealthEventModelPaused, model.ChannelHealthEventModelResumed}, kinds)
}

// 升级规则：failed 模型数 ≥ min(3, 渠道模型数) 且至少 min(2, 该数) 个在窗口内 → 整渠道暂停；渠道级证据直达暂停；开关关闭退回渠道级
func TestChannelModelHealthEscalationAndChannelEvidence(t *testing.T) {
	setupChannelHealthPostgres(t)
	failModel := func(channel *model.Channel, modelName string) {
		for range 2 {
			RecordExternalChannelRelayFailure(channel, modelName, upstreamErr(http.StatusBadGateway, "bad gateway"))
		}
	}

	big := newMultiModelHealthChannel(t, 1, "m1,m2,m3,m4")
	failModel(big, "m1")
	failModel(big, "m2")
	assert.False(t, model.IsChannelDispatchPaused(big.Id), "两个模型坏还不到阈值 3")
	failModel(big, "m3")
	assert.True(t, model.IsChannelDispatchPaused(big.Id), "三个模型短时间内一起坏，升级为整渠道暂停")
	state, err := model.GetChannelHealthState(big.Id)
	require.NoError(t, err)
	assert.Contains(t, state.LastInferenceError, "m1, m2, m3")
	assert.Contains(t, eventKinds(t, big.Id), model.ChannelHealthEventEscalated)

	// 两个模型的小渠道：两个都坏即升级
	small := newMultiModelHealthChannel(t, 2, "s1,s2")
	failModel(small, "s1")
	assert.False(t, model.IsChannelDispatchPaused(small.Id))
	failModel(small, "s2")
	assert.True(t, model.IsChannelDispatchPaused(small.Id))

	// 窗口外坏掉的模型不算「一起坏」
	stale := newMultiModelHealthChannel(t, 3, "t1,t2,t3")
	failModel(stale, "t1")
	failModel(stale, "t2")
	require.NoError(t, model.DB.Model(&model.ChannelHealthState{}).Where("channel_id = ? AND model <> ''", stale.Id).Update("failed_since", common.GetTimestamp()-3600).Error)
	failModel(stale, "t3")
	assert.False(t, model.IsChannelDispatchPaused(stale.Id), "只有 t3 在窗口内")

	// 401 带模型名也直接暂停整渠道
	keyBroken := newMultiModelHealthChannel(t, 4, "k1,k2")
	RecordExternalChannelRelayFailure(keyBroken, "k1", upstreamErr(http.StatusUnauthorized, "invalid api key"))
	assert.True(t, model.IsChannelDispatchPaused(keyBroken.Id))
	assert.False(t, model.IsChannelModelDispatchPaused(keyBroken.Id, "k1"), "渠道级证据不记到模型上")

	// 模型级开关关闭：5xx 按 v1 计入渠道级
	setting := operation_setting.GetMonitorSetting()
	previous := setting.ExternalChannelModelHealthEnabled
	setting.ExternalChannelModelHealthEnabled = false
	t.Cleanup(func() { setting.ExternalChannelModelHealthEnabled = previous })
	legacy := newMultiModelHealthChannel(t, 5, "l1,l2")
	failModel(legacy, "l1")
	assert.True(t, model.IsChannelDispatchPaused(legacy.Id))
	assert.False(t, model.IsChannelModelDispatchPaused(legacy.Id, "l1"))
}

// 手动恢复派发清掉渠道级与全部模型级状态；推理确认失败整渠道暂停，成功则 api 恢复并记 probe_conflict
func TestChannelHealthManualResumeAndProbeConfirmation(t *testing.T) {
	setupChannelHealthPostgres(t)
	channel := newMultiModelHealthChannel(t, 1, "a,b,c,d")
	for range 2 {
		RecordExternalChannelRelayFailure(channel, "a", upstreamErr(http.StatusBadGateway, "bad gateway"))
	}
	RecordExternalChannelRelayFailure(channel, "", upstreamErr(http.StatusUnauthorized, "invalid api key"))
	require.True(t, model.IsChannelDispatchPaused(channel.Id))
	require.True(t, model.IsChannelModelDispatchPaused(channel.Id, "a"))

	changed, err := ResumeChannelDispatch(channel)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.False(t, model.IsChannelDispatchPaused(channel.Id))
	assert.False(t, model.IsChannelModelDispatchPaused(channel.Id, "a"))
	events, err := model.GetChannelHealthEvents(channel.Id, 2)
	require.NoError(t, err)
	for _, event := range events {
		assert.Equal(t, model.ChannelHealthSourceManual, event.Source)
	}
	changed, err = ResumeChannelDispatch(channel)
	require.NoError(t, err)
	assert.False(t, changed, "没有可清除的状态")

	// 接口探测失败 + 推理确认渠道级失败（连不上）：两个独立证据，整渠道立即暂停
	confirmFail := newMultiModelHealthChannel(t, 2, "x,z")
	require.NoError(t, RecordChannelProbeConfirmation(confirmFail, "x", ChannelHealthVerdictTransient, ChannelHealthScopeChannel, "dial tcp: connection refused"))
	assert.True(t, model.IsChannelDispatchPaused(confirmFail.Id))

	// 推理确认只是测试模型 5xx：只计入该模型，不拖停整渠道
	badTestModel := newMultiModelHealthChannel(t, 4, "x,z")
	for range 2 {
		require.NoError(t, RecordChannelProbeConfirmation(badTestModel, "x", ChannelHealthVerdictTransient, ChannelHealthScopeModel, "HTTP 502"))
	}
	assert.False(t, model.IsChannelDispatchPaused(badTestModel.Id))
	assert.True(t, model.IsChannelModelDispatchPaused(badTestModel.Id, "x"))

	// 接口探测失败但推理确认成功：api 随推理恢复，记 probe_conflict 提示检查探测地址
	conflict := newMultiModelHealthChannel(t, 3, "y")
	for range 3 {
		_, err := RecordChannelApiProbe(conflict, ChannelHealthVerdictTransient, "HTTP 404")
		require.NoError(t, err)
	}
	require.NoError(t, RecordChannelProbeConfirmation(conflict, "y", ChannelHealthVerdictOK, ChannelHealthScopeChannel, ""))
	state, err := model.GetChannelHealthState(conflict.Id)
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthOK, state.ApiHealth)
	assert.False(t, state.DispatchPaused)
	assert.Contains(t, eventKinds(t, conflict.Id), model.ChannelHealthEventProbeConflict)
}

func upstreamModelMissingErr(modelName string) *types.NewAPIError {
	return types.WithOpenAIError(types.OpenAIError{
		Message: fmt.Sprintf("Model %q is not available for this group", modelName),
		Type:    "invalid_request_error",
		Code:    "model_not_found",
	}, http.StatusNotFound)
}

// 上游不提供该模型：错误码或 400/404 文案命中即判 model_missing（只认上游返回），其余 4xx 仍忽略
func TestClassifyUpstreamModelMissing(t *testing.T) {
	cases := []struct {
		name string
		err  *types.NewAPIError
		want ChannelHealthVerdict
	}{
		{name: "上游 404 + model_not_found", err: upstreamModelMissingErr("gpt-4o"), want: ChannelHealthVerdictModelMissing},
		{name: "上游 404 文案 model not found", err: upstreamErr(http.StatusNotFound, "The model gpt-9 model not found"), want: ChannelHealthVerdictModelMissing},
		{name: "上游 400 文案 does not exist", err: upstreamErr(http.StatusBadRequest, "The model `claude-9` does not exist"), want: ChannelHealthVerdictModelMissing},
		{name: "上游 400 参数错仍忽略", err: upstreamErr(http.StatusBadRequest, "Invalid value for 'temperature'"), want: ChannelHealthVerdictIgnore},
		{name: "网关自身 404 不算", err: types.NewErrorWithStatusCode(errors.New("model not found"), types.ErrorCodeModelNotFound, http.StatusNotFound), want: ChannelHealthVerdictIgnore},
	}
	for _, tc := range cases {
		verdict := ClassifyChannelHealthFailure(tc.err, ChannelHealthFailureFromRelay)
		assert.Equal(t, tc.want, verdict, tc.name)
		if verdict == ChannelHealthVerdictModelMissing {
			assert.Equal(t, ChannelHealthScopeModel, ClassifyChannelHealthScope(tc.err, verdict), tc.name)
		}
	}
}

// 上游不提供该模型：一次即暂停该模型、记原因与事件（同原因不重复）、不计入升级；成功清除原因；模型级关闭时忽略
func TestChannelModelHealthUpstreamModelMissing(t *testing.T) {
	setupChannelHealthPostgres(t)
	channel := newMultiModelHealthChannel(t, 1, "a,b,c,d")

	RecordExternalChannelRelayFailure(channel, "a", upstreamModelMissingErr("a"))
	assert.True(t, model.IsChannelModelDispatchPaused(channel.Id, "a"), "一次即暂停")
	assert.False(t, model.IsChannelDispatchPaused(channel.Id))
	state, err := model.GetChannelModelHealthState(channel.Id, "a")
	require.NoError(t, err)
	assert.Equal(t, model.ChannelHealthFailReasonModelMissing, state.FailReason)
	RecordExternalChannelRelayFailure(channel, "a", upstreamModelMissingErr("a"))
	events, err := model.GetChannelHealthEvents(channel.Id, 10)
	require.NoError(t, err)
	require.Len(t, events, 1, "同一原因不重复记事件 / 通知")
	assert.Equal(t, model.ChannelHealthEventModelMissing, events[0].Kind)
	assert.Equal(t, "a", events[0].Model)

	// 3 个模型都是配置问题也不升级整渠道：剩下唯一的真实模型 d 坏了才升级
	RecordExternalChannelRelayFailure(channel, "b", upstreamModelMissingErr("b"))
	RecordExternalChannelRelayFailure(channel, "c", upstreamModelMissingErr("c"))
	assert.False(t, model.IsChannelDispatchPaused(channel.Id), "model_missing 不计入升级")
	for range 2 {
		RecordExternalChannelRelayFailure(channel, "d", upstreamErr(http.StatusBadGateway, "bad gateway"))
	}
	assert.True(t, model.IsChannelDispatchPaused(channel.Id), "唯一真实模型故障，升级整渠道")

	// 成功一次即恢复并清原因
	RecordExternalChannelRelaySuccess(channel, "a")
	assert.False(t, model.IsChannelModelDispatchPaused(channel.Id, "a"))
	state, err = model.GetChannelModelHealthState(channel.Id, "a")
	require.NoError(t, err)
	assert.Empty(t, state.FailReason)

	// 列表装配带原因
	channels := []*model.Channel{channel}
	require.NoError(t, model.AttachChannelHealthStates(channels))
	reasons := map[string]string{}
	for _, row := range channel.ModelHealthStates {
		reasons[row.Model] = row.FailReason
	}
	assert.Equal(t, model.ChannelHealthFailReasonModelMissing, reasons["b"])
	assert.Empty(t, reasons["d"])

	// 模型级关闭：配置问题不算到整渠道，直接忽略
	setting := operation_setting.GetMonitorSetting()
	previous := setting.ExternalChannelModelHealthEnabled
	setting.ExternalChannelModelHealthEnabled = false
	t.Cleanup(func() { setting.ExternalChannelModelHealthEnabled = previous })
	legacy := newMultiModelHealthChannel(t, 2, "x,y")
	RecordExternalChannelRelayFailure(legacy, "x", upstreamModelMissingErr("x"))
	assert.False(t, model.IsChannelDispatchPaused(legacy.Id))
	assert.False(t, model.IsChannelModelDispatchPaused(legacy.Id, "x"))
	assert.Empty(t, eventKinds(t, legacy.Id))
}
