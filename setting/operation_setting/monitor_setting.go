package operation_setting

import (
	"fmt"
	"os"
	"strconv"

	"github.com/QuantumNous/new-api/setting/config"
)

type MonitorSetting struct {
	AutoTestChannelEnabled bool    `json:"auto_test_channel_enabled"`
	AutoTestChannelMinutes float64 `json:"auto_test_channel_minutes"`
	ChannelTestMode        string  `json:"channel_test_mode"`
	ChannelTestConcurrency int     `json:"channel_test_concurrency"`

	// TokenFunc 二开：外部渠道健康态。快探 = GET 接口可用性（api 维度，独立任务，只作信息与触发推理确认，不直接暂停派发）；
	// 推理维度由上游定时测试（外部渠道在任何测试模式下都入选）、relay 结果与手动测试写入。
	// 失败先分范围：渠道级证据（401 / 连不上 / 渠道配置坏 / 账户关键词）计入渠道，其余（5xx、探测 4xx）只计入该模型。
	// 连续失败达 FailThreshold 进入 failed（暂停派发），failed 态下连续成功达 RecoverThreshold 恢复；推理成功同时恢复 api 维度。
	ExternalChannelFastProbeEnabled          bool `json:"external_channel_fast_probe_enabled"`
	ExternalChannelFastProbeSeconds          int  `json:"external_channel_fast_probe_seconds"`
	ExternalChannelFastProbeFailThreshold    int  `json:"external_channel_fast_probe_fail_threshold"`
	ExternalChannelFastProbeRecoverThreshold int  `json:"external_channel_fast_probe_recover_threshold"`
	ExternalChannelInferenceFailThreshold    int  `json:"external_channel_inference_fail_threshold"`
	ExternalChannelInferenceRecoverThreshold int  `json:"external_channel_inference_recover_threshold"`
	// 模型级屏蔽：关闭时模型级证据并入渠道级（v1 行为）
	ExternalChannelModelHealthEnabled    bool `json:"external_channel_model_health_enabled"`
	ExternalChannelModelFailThreshold    int  `json:"external_channel_model_fail_threshold"`
	ExternalChannelModelReprobesPerRound int  `json:"external_channel_model_reprobes_per_round"`
	// 升级：同渠道 failed 模型数 ≥ min(EscalateFailedModels, 渠道模型数)，且其中 ≥ min(2, 该数) 个在窗口内进入 failed，整渠道暂停
	ExternalChannelEscalateFailedModels  int `json:"external_channel_escalate_failed_models"`
	ExternalChannelEscalateWindowSeconds int `json:"external_channel_escalate_window_seconds"`
}

const (
	ChannelTestModeScheduledAll    = "scheduled_all"
	ChannelTestModeAutoBanOnly     = "auto_ban_only"
	ChannelTestModePassiveRecovery = "passive_recovery"

	ChannelTestConcurrencyOptionKey = "monitor_setting.channel_test_concurrency"
	DefaultChannelTestConcurrency   = 1
	MaxChannelTestConcurrency       = 32

	// 外部渠道探测的下限与默认值
	MinExternalChannelFastProbeSeconds     = 5
	DefaultExternalChannelFastProbeSeconds = 30
	// MinAutoTestChannelMinutes 定时测试间隔下限（30 秒），外部渠道的推理探测也走它
	MinAutoTestChannelMinutes = 0.5
	// MinExternalChannelEscalateWindowSeconds 升级窗口下限
	MinExternalChannelEscalateWindowSeconds = 60
)

// 默认配置
var monitorSetting = MonitorSetting{
	AutoTestChannelEnabled: false,
	AutoTestChannelMinutes: 10,
	ChannelTestMode:        ChannelTestModeScheduledAll,
	ChannelTestConcurrency: DefaultChannelTestConcurrency,

	ExternalChannelFastProbeEnabled:          false,
	ExternalChannelFastProbeSeconds:          DefaultExternalChannelFastProbeSeconds,
	ExternalChannelFastProbeFailThreshold:    3,
	ExternalChannelFastProbeRecoverThreshold: 2,
	ExternalChannelInferenceFailThreshold:    2,
	ExternalChannelInferenceRecoverThreshold: 1,
	ExternalChannelModelHealthEnabled:        true,
	ExternalChannelModelFailThreshold:        2,
	ExternalChannelModelReprobesPerRound:     10,
	ExternalChannelEscalateFailedModels:      3,
	ExternalChannelEscalateWindowSeconds:     600,
}

// ExternalProbeOptionKeys 外部渠道探测的 option key（请求策略白名单与前端共用）
var ExternalProbeOptionKeys = []string{
	"monitor_setting.external_channel_fast_probe_enabled",
	"monitor_setting.external_channel_fast_probe_seconds",
	"monitor_setting.external_channel_fast_probe_fail_threshold",
	"monitor_setting.external_channel_fast_probe_recover_threshold",
	"monitor_setting.external_channel_inference_fail_threshold",
	"monitor_setting.external_channel_inference_recover_threshold",
	"monitor_setting.external_channel_model_health_enabled",
	"monitor_setting.external_channel_model_fail_threshold",
	"monitor_setting.external_channel_model_reprobes_per_round",
	"monitor_setting.external_channel_escalate_failed_models",
	"monitor_setting.external_channel_escalate_window_seconds",
}

// ValidateExternalProbeOptions 校验请求策略里提交的外部渠道探测配置（秒数不低于下限，阈值至少为 1）
func ValidateExternalProbeOptions(raw map[string]string) error {
	for _, key := range []string{"monitor_setting.external_channel_fast_probe_enabled", "monitor_setting.external_channel_model_health_enabled"} {
		if _, err := strconv.ParseBool(raw[key]); err != nil {
			return fmt.Errorf("invalid boolean: %s", key)
		}
	}
	minimums := map[string]int{
		"monitor_setting.external_channel_fast_probe_seconds":           MinExternalChannelFastProbeSeconds,
		"monitor_setting.external_channel_fast_probe_fail_threshold":    1,
		"monitor_setting.external_channel_fast_probe_recover_threshold": 1,
		"monitor_setting.external_channel_inference_fail_threshold":     1,
		"monitor_setting.external_channel_inference_recover_threshold":  1,
		"monitor_setting.external_channel_model_fail_threshold":         1,
		"monitor_setting.external_channel_model_reprobes_per_round":     0,
		"monitor_setting.external_channel_escalate_failed_models":       1,
		"monitor_setting.external_channel_escalate_window_seconds":      MinExternalChannelEscalateWindowSeconds,
	}
	for key, minimum := range minimums {
		value, err := strconv.Atoi(raw[key])
		if err != nil || value < minimum {
			return fmt.Errorf("%s must be an integer no less than %d", key, minimum)
		}
	}
	return nil
}

// normalizeExternalProbeSetting 把低于下限的值拉回下限，避免库里的脏值把探测打成高频
func normalizeExternalProbeSetting(setting *MonitorSetting) {
	setting.ExternalChannelFastProbeSeconds = max(setting.ExternalChannelFastProbeSeconds, MinExternalChannelFastProbeSeconds)
	setting.ExternalChannelFastProbeFailThreshold = max(setting.ExternalChannelFastProbeFailThreshold, 1)
	setting.ExternalChannelFastProbeRecoverThreshold = max(setting.ExternalChannelFastProbeRecoverThreshold, 1)
	setting.ExternalChannelInferenceFailThreshold = max(setting.ExternalChannelInferenceFailThreshold, 1)
	setting.ExternalChannelInferenceRecoverThreshold = max(setting.ExternalChannelInferenceRecoverThreshold, 1)
	setting.ExternalChannelModelFailThreshold = max(setting.ExternalChannelModelFailThreshold, 1)
	setting.ExternalChannelModelReprobesPerRound = max(setting.ExternalChannelModelReprobesPerRound, 0)
	setting.ExternalChannelEscalateFailedModels = max(setting.ExternalChannelEscalateFailedModels, 1)
	setting.ExternalChannelEscalateWindowSeconds = max(setting.ExternalChannelEscalateWindowSeconds, MinExternalChannelEscalateWindowSeconds)
}

func init() {
	// 注册到全局配置管理器
	config.GlobalConfig.Register("monitor_setting", &monitorSetting)
}

func GetMonitorSetting() *MonitorSetting {
	if os.Getenv("CHANNEL_TEST_FREQUENCY") != "" {
		frequency, err := strconv.Atoi(os.Getenv("CHANNEL_TEST_FREQUENCY"))
		if err == nil && frequency > 0 {
			monitorSetting.AutoTestChannelEnabled = true
			monitorSetting.AutoTestChannelMinutes = float64(frequency)
			monitorSetting.ChannelTestMode = ChannelTestModeScheduledAll
		}
	}
	if enabled, ok := os.LookupEnv("CHANNEL_TEST_ENABLED"); ok {
		parsed, err := strconv.ParseBool(enabled)
		if err == nil {
			monitorSetting.AutoTestChannelEnabled = parsed
		}
	}
	switch monitorSetting.ChannelTestMode {
	case ChannelTestModeAutoBanOnly, ChannelTestModePassiveRecovery:
	default:
		monitorSetting.ChannelTestMode = ChannelTestModeScheduledAll
	}
	monitorSetting.ChannelTestConcurrency = NormalizeChannelTestConcurrency(monitorSetting.ChannelTestConcurrency)
	normalizeExternalProbeSetting(&monitorSetting)
	return &monitorSetting
}

func NormalizeChannelTestConcurrency(concurrency int) int {
	if concurrency < 1 {
		return DefaultChannelTestConcurrency
	}
	if concurrency > MaxChannelTestConcurrency {
		return MaxChannelTestConcurrency
	}
	return concurrency
}

func ValidateChannelTestConcurrency(value string) error {
	concurrency, err := strconv.Atoi(value)
	if err != nil || concurrency < 1 || concurrency > MaxChannelTestConcurrency {
		return fmt.Errorf("channel test concurrency must be between 1 and %d", MaxChannelTestConcurrency)
	}
	return nil
}
