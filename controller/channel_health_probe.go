package controller

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

// 外部渠道探测（TokenFunc 二开）：
//   - 快探 external_fast_probe（独立系统任务）：GET base_url + fast_probe_url，只看接口是否可达（2xx）；
//     不直接暂停派发，连败进入 failed 时触发一次推理确认
//   - 推理探测：并入上游定时测试 channel_test，外部渠道经 probeExternalChannelInference 做活性探针 + 坏模型定向复探，
//     交给状态机软屏蔽，不走上游自动禁用
// 结果交给 service 状态机；多实例去重与进度上报由系统任务框架负责。

const (
	externalFastProbeTimeout       = 10 * time.Second
	externalProbeUserAgent         = "tokenfunc/channel-probe"
	channelHealthEventRetention    = 30 * 24 * time.Hour
	postCreateChannelCheckParallel = 4
)

// externalProbeSummary 一轮探测的结果，作为系统任务 result 持久化
type externalProbeSummary struct {
	Probed    int `json:"probed"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
	Paused    int `json:"paused"`
	Resumed   int `json:"resumed"`
}

func (s *externalProbeSummary) add(ok bool, transition service.ChannelHealthTransition) {
	s.Probed++
	if ok {
		s.Succeeded++
	} else {
		s.Failed++
	}
	if transition.Paused {
		s.Paused++
	}
	if transition.Resumed {
		s.Resumed++
	}
}

// ---- 快探 ----

type externalFastProbeHandler struct{}

func (externalFastProbeHandler) Type() string { return model.SystemTaskTypeExternalFastProbe }

func (externalFastProbeHandler) Enabled() bool {
	return operation_setting.GetMonitorSetting().ExternalChannelFastProbeEnabled
}

func (externalFastProbeHandler) Interval() time.Duration {
	return time.Duration(operation_setting.GetMonitorSetting().ExternalChannelFastProbeSeconds) * time.Second
}

func (externalFastProbeHandler) NewPayload() any { return nil }

func (externalFastProbeHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	summary, err := runExternalFastProbeTask(ctx, service.NewSystemTaskProgressReporter(task, runnerID))
	if err != nil {
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, err)
		return
	}
	finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, summary, nil)
}

// probeChannelEndpoint 对渠道做一次 GET 探测：网络错误 / 超时 / 5xx 为临时故障，401 为永久故障，404 / 429 等不计入
func probeChannelEndpoint(ctx context.Context, channel *model.Channel) (service.ChannelHealthVerdict, string) {
	probePath := channel.GetFastProbeURL()
	url := probePath
	if !strings.HasPrefix(probePath, "http://") && !strings.HasPrefix(probePath, "https://") {
		url = strings.TrimRight(channel.GetBaseURL(), "/") + "/" + strings.TrimLeft(probePath, "/")
	}
	probeCtx, cancel := context.WithTimeout(ctx, externalFastProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, url, nil)
	if err != nil {
		return service.ChannelHealthVerdictTransient, "invalid probe url: " + err.Error()
	}
	key, _, keyErr := channel.GetNextEnabledKey()
	if keyErr != nil {
		key = channel.Key
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("x-api-key", key)
	req.Header.Set("User-Agent", externalProbeUserAgent)
	settings := channel.GetSetting()
	client, err := service.GetHttpClientWithProxySettings(settings.Proxy, settings)
	if err != nil {
		return service.ChannelHealthVerdictTransient, "http client: " + err.Error()
	}
	resp, err := client.Do(req)
	if err != nil {
		return service.ChannelHealthVerdictTransient, err.Error()
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	return service.ClassifyChannelApiProbeStatus(resp.StatusCode), fmt.Sprintf("HTTP %d", resp.StatusCode)
}

func runExternalFastProbeTask(ctx context.Context, report func(processed, total int)) (externalProbeSummary, error) {
	summary := externalProbeSummary{}
	channels, err := model.GetExternalChannels()
	if err != nil {
		return summary, err
	}
	targets := make([]*model.Channel, 0, len(channels))
	for _, channel := range channels {
		if channel.Status == common.ChannelStatusManuallyDisabled {
			continue
		}
		targets = append(targets, channel)
	}
	total := len(targets)
	if report != nil {
		report(0, total)
	}
	for i, channel := range targets {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}
		verdict, detail := probeChannelEndpoint(ctx, channel)
		transition, recordErr := service.RecordChannelApiProbe(channel, verdict, detail)
		if recordErr != nil {
			common.SysLog(fmt.Sprintf("failed to record api probe: channel_id=%d, error=%v", channel.Id, recordErr))
		}
		// 接口探测不直接暂停派发：进入 failed 时发一次推理确认，由确认结果决定
		if transition.EnteredFailed {
			go confirmExternalChannelInference(channel)
		}
		summary.add(verdict == service.ChannelHealthVerdictOK, transition)
		if report != nil {
			report(i+1, total)
		}
		if common.RequestInterval > 0 && i < total-1 {
			select {
			case <-ctx.Done():
				return summary, ctx.Err()
			case <-time.After(common.RequestInterval):
			}
		}
	}
	pruneChannelHealthRows()
	return summary, nil
}

// pruneChannelHealthRows 顺带清理：已删除渠道的健康行、过期事件
func pruneChannelHealthRows() {
	if err := model.DeleteOrphanChannelHealthRows(); err != nil {
		common.SysLog("failed to delete orphan channel health rows: " + err.Error())
	}
	before := time.Now().Add(-channelHealthEventRetention).Unix()
	if err := model.PruneChannelHealthEvents(before); err != nil {
		common.SysLog("failed to prune channel health events: " + err.Error())
	}
}

// ---- 推理探测（定时测试里的外部渠道分支） ----

// externalInferenceTest 一次外部渠道推理测试的判定结果
type externalInferenceTest struct {
	verdict      service.ChannelHealthVerdict
	scope        service.ChannelHealthScope
	detail       string
	usingKey     string
	milliseconds int64
}

// runExternalInferenceTest 用指定模型发一次真实推理并分类；ctx 取消时返回 false
func runExternalInferenceTest(ctx context.Context, channel *model.Channel, testUserID int, modelName string) (externalInferenceTest, bool) {
	tik := time.Now()
	result := testChannel(ctx, channel, testUserID, modelName, "", shouldUseStreamForAutomaticChannelTest(channel))
	test := externalInferenceTest{milliseconds: time.Since(tik).Milliseconds()}
	if ctx.Err() != nil {
		return test, false
	}
	test.verdict = service.ClassifyChannelHealthFailure(result.newAPIError, service.ChannelHealthFailureFromProbe)
	test.scope = service.ClassifyChannelHealthScope(result.newAPIError, test.verdict)
	switch {
	case result.newAPIError != nil:
		test.detail = result.newAPIError.MaskSensitiveErrorWithStatusCode()
	case result.localErr != nil:
		// 本地错误（不支持测试、未定价等）是网关配置问题，不是渠道不可用
		test.verdict = service.ChannelHealthVerdictIgnore
		test.detail = result.localErr.Error()
	}
	if test.verdict == service.ChannelHealthVerdictIgnore {
		common.SysLog(fmt.Sprintf("inference probe ignored: channel_id=%d, model=%s, detail=%s", channel.Id, modelName, common.LocalLogPreview(test.detail)))
	}
	if result.context != nil {
		test.usingKey = common.GetContextKeyString(result.context, constant.ContextKeyChannelKey)
	}
	return test, true
}

// probeExternalChannelInference 定时测试对外部渠道的处置：用测试模型做一次活性探针，再对被屏蔽的模型做定向复探；
// 结果只写健康状态机（软屏蔽），不调 DisableChannel、不看响应时间阈值。
// 被上游自动禁用过的外部渠道推理成功即启用（同受 AutomaticEnableChannelEnabled 控制）。
func probeExternalChannelInference(ctx context.Context, channel *model.Channel, testUserID int) channelTestSummary {
	summary := channelTestSummary{}
	testModel := service.ExternalChannelTestModel(channel)
	test, done := runExternalInferenceTest(ctx, channel, testUserID, testModel)
	if !done {
		return summary
	}
	summary.Tested++
	ok := test.verdict == service.ChannelHealthVerdictOK
	if ok {
		summary.Succeeded++
		channel.UpdateResponseTime(test.milliseconds)
	} else {
		summary.Failed++
	}
	if _, err := service.RecordChannelInferenceProbe(channel, testModel, test.verdict, test.scope, test.detail); err != nil {
		common.SysLog(fmt.Sprintf("failed to record inference probe: channel_id=%d, error=%v", channel.Id, err))
	}
	// 接口探测只证明接口可达，不据此启用；这里是推理成功
	if ok && service.ShouldEnableChannel(nil, channel.Status) {
		service.EnableChannel(channel.Id, test.usingKey, channel.Name)
		summary.Enabled++
	}
	reprobeFailedChannelModels(ctx, channel, testUserID, testModel)
	return summary
}

// reprobeFailedChannelModels 定向复探：对该渠道上被屏蔽的模型逐个测一次，最久没测的优先，每轮有上限；成功即恢复该模型
func reprobeFailedChannelModels(ctx context.Context, channel *model.Channel, testUserID int, testModel string) {
	setting := operation_setting.GetMonitorSetting()
	limit := setting.ExternalChannelModelReprobesPerRound
	if !setting.ExternalChannelModelHealthEnabled || limit <= 0 {
		return
	}
	failed, err := model.ListFailedChannelModels(channel.Id, limit+1)
	if err != nil {
		common.SysLog(fmt.Sprintf("failed to list failed channel models: channel_id=%d, error=%v", channel.Id, err))
		return
	}
	probed := 0
	for _, state := range failed {
		if probed >= limit || ctx.Err() != nil {
			return
		}
		// 测试模型刚测过，不重复
		if state.Model == testModel {
			continue
		}
		probed++
		test, done := runExternalInferenceTest(ctx, channel, testUserID, state.Model)
		if !done {
			return
		}
		if _, err := service.RecordChannelInferenceProbe(channel, state.Model, test.verdict, test.scope, test.detail); err != nil {
			common.SysLog(fmt.Sprintf("failed to record model reprobe: channel_id=%d, model=%s, error=%v", channel.Id, state.Model, err))
		}
	}
}

// ---- 接口探测失败后的推理确认 ----

// externalProbeConfirming 正在确认中的渠道，同一渠道不并发确认
var externalProbeConfirming sync.Map

// confirmExternalChannelInference 接口探测进入 failed 后用测试模型确认一次推理：
// 渠道级失败说明渠道确实不可用（两个独立证据），整渠道暂停；测试模型 5xx 只计入该模型；
// 成功说明接口探测误判，api 维度随推理恢复并记 probe_conflict。
func confirmExternalChannelInference(channel *model.Channel) {
	if model.IsChannelDispatchPaused(channel.Id) {
		return
	}
	if _, running := externalProbeConfirming.LoadOrStore(channel.Id, struct{}{}); running {
		return
	}
	defer externalProbeConfirming.Delete(channel.Id)
	testUserID, err := resolveChannelTestUserID(nil)
	if err != nil {
		common.SysLog("probe confirmation skipped: " + err.Error())
		return
	}
	testModel := service.ExternalChannelTestModel(channel)
	test, done := runExternalInferenceTest(context.Background(), channel, testUserID, testModel)
	if !done {
		return
	}
	if err := service.RecordChannelProbeConfirmation(channel, testModel, test.verdict, test.scope, test.detail); err != nil {
		common.SysLog(fmt.Sprintf("failed to record probe confirmation: channel_id=%d, error=%v", channel.Id, err))
	}
}

// ---- 新建渠道后的首次检查 ----

// startPostCreateChannelChecks 新建渠道后在后台启动一次探测。做成变量是为了让渠道新建的测试桩掉它：
// 探测 goroutine 会在测试清理换掉 model.DB 之后才跑到 GetChannelById，直接空指针 panic 拖垮整个包。
var startPostCreateChannelChecks = func(channelIds []int) {
	go runPostCreateChannelChecks(channelIds)
}

// runPostCreateChannelChecks 新建渠道后异步测一次：写响应时间；外部渠道同时跑一次快探与推理结果记录。
// 不触发自动禁用，与手动测试语义一致。
func runPostCreateChannelChecks(channelIds []int) {
	if len(channelIds) == 0 {
		return
	}
	testUserID, err := resolveChannelTestUserID(nil)
	if err != nil {
		common.SysLog("post-create channel check skipped: " + err.Error())
		return
	}
	semaphore := make(chan struct{}, postCreateChannelCheckParallel)
	for _, channelId := range channelIds {
		semaphore <- struct{}{}
		go func(channelId int) {
			defer func() { <-semaphore }()
			channel, err := model.GetChannelById(channelId, true)
			if err != nil {
				return
			}
			ctx := context.Background()
			tik := time.Now()
			result := testChannel(ctx, channel, testUserID, "", "", shouldUseStreamForAutomaticChannelTest(channel))
			if result.localErr == nil {
				channel.UpdateResponseTime(time.Since(tik).Milliseconds())
			}
			if !channel.GetIsExternal() {
				return
			}
			if result.localErr == nil && result.newAPIError == nil {
				service.RecordChannelManualTestSuccess(channel, service.ExternalChannelTestModel(channel))
			}
			verdict, detail := probeChannelEndpoint(ctx, channel)
			if _, err := service.RecordChannelApiProbe(channel, verdict, detail); err != nil {
				common.SysLog(fmt.Sprintf("failed to record post-create api probe: channel_id=%d, error=%v", channel.Id, err))
			}
		}(channelId)
	}
	for range postCreateChannelCheckParallel {
		semaphore <- struct{}{}
	}
}
