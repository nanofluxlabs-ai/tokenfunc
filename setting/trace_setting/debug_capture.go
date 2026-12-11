package trace_setting

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
)

// L3 抓包任务（TokenFunc 二开）：受控抓取请求与响应原文，写系统日志经 CLS 采集。
// 任务整组存在一个请求策略选项里（JSON 数组），不建表；控制靠「范围 + 有效期」，不设条数上限。

const OptionKeyDebugCaptures = "trace_setting.debug_captures"

const (
	// MaxDebugCaptureTTL 单个任务最长有效期
	MaxDebugCaptureTTL = 24 * time.Hour
	// MaxActiveDebugCaptures 同时生效的任务上限
	MaxActiveDebugCaptures = 20
	// maxStoredDebugCaptures 结构校验时的总条数上限（含已过期未清理的）
	maxStoredDebugCaptures = 50
	maxDebugCaptureReason  = 200
	maxDebugCaptureID      = 64
	// debugCaptureClockSkew 保存校验对有效期上限放宽的时间，容忍前端与服务器时钟差
	debugCaptureClockSkew = time.Minute
)

// DebugCaptureEstimate 整渠道抓取时，创建前对近 24 小时流量的估算（随配置保存，进入配置变更审计）
type DebugCaptureEstimate struct {
	Requests int64 `json:"requests"`
	Users    int64 `json:"users"`
}

// DebugCapture 一个抓包任务。channel / user / token 至少一个非 0，多个同时填写时按 AND 匹配。
type DebugCapture struct {
	ID        string                `json:"id"`
	ChannelID int                   `json:"channel_id"`
	UserID    int                   `json:"user_id"`
	TokenID   int                   `json:"token_id"`
	Reason    string                `json:"reason"`
	CreatedBy int                   `json:"created_by"`
	CreatedAt int64                 `json:"created_at"`
	ExpiresAt int64                 `json:"expires_at"`
	Estimate  *DebugCaptureEstimate `json:"estimate,omitempty"`
}

// ChannelOnly 只限定了渠道（会抓取该渠道全部用户的原文）
func (d DebugCapture) ChannelOnly() bool {
	return d.ChannelID > 0 && d.UserID == 0 && d.TokenID == 0
}

// Active 在给定时刻是否生效
func (d DebugCapture) Active(now time.Time) bool {
	return d.ExpiresAt > now.Unix()
}

// ParseDebugCaptures 结构校验：不依赖当前时间，供每次请求策略快照重建调用
func ParseDebugCaptures(text string) ([]DebugCapture, error) {
	text = strings.TrimSpace(text)
	if text == "" || text == "null" {
		return nil, nil
	}
	var captures []DebugCapture
	if err := common.UnmarshalJsonStr(text, &captures); err != nil {
		return nil, fmt.Errorf("debug captures must be a JSON array: %w", err)
	}
	if len(captures) > maxStoredDebugCaptures {
		return nil, fmt.Errorf("too many debug captures: %d > %d", len(captures), maxStoredDebugCaptures)
	}
	seen := make(map[string]struct{}, len(captures))
	for i, capture := range captures {
		if !isCaptureID(capture.ID) {
			return nil, fmt.Errorf("debug capture #%d: invalid id %q", i+1, capture.ID)
		}
		if _, ok := seen[capture.ID]; ok {
			return nil, fmt.Errorf("debug capture #%d: duplicate id %q", i+1, capture.ID)
		}
		seen[capture.ID] = struct{}{}
		if capture.ChannelID < 0 || capture.UserID < 0 || capture.TokenID < 0 {
			return nil, fmt.Errorf("debug capture %q: scope ids must not be negative", capture.ID)
		}
		if capture.ChannelID == 0 && capture.UserID == 0 && capture.TokenID == 0 {
			return nil, fmt.Errorf("debug capture %q: at least one of channel, user or token is required", capture.ID)
		}
		reason := strings.TrimSpace(capture.Reason)
		if reason == "" || utf8.RuneCountInString(reason) > maxDebugCaptureReason {
			return nil, fmt.Errorf("debug capture %q: reason is required and at most %d characters", capture.ID, maxDebugCaptureReason)
		}
		if capture.ExpiresAt <= 0 {
			return nil, fmt.Errorf("debug capture %q: expires_at is required", capture.ID)
		}
	}
	return captures, nil
}

// PrepareDebugCapturesForSave 保存接口专用的时间相关校验：有效期不超过 24 小时、生效任务不超过 20 个，
// 并剔除已过期任务（历史由配置变更审计保留）。返回规范化后的 JSON 文本。
func PrepareDebugCapturesForSave(text string, now time.Time) (string, error) {
	captures, err := ParseDebugCaptures(text)
	if err != nil {
		return "", err
	}
	kept := make([]DebugCapture, 0, len(captures))
	limit := now.Add(MaxDebugCaptureTTL + debugCaptureClockSkew).Unix()
	for _, capture := range captures {
		if !capture.Active(now) {
			continue
		}
		if capture.ExpiresAt > limit {
			return "", fmt.Errorf("debug capture %q: validity must not exceed 24 hours", capture.ID)
		}
		capture.Reason = strings.TrimSpace(capture.Reason)
		kept = append(kept, capture)
	}
	if len(kept) > MaxActiveDebugCaptures {
		return "", fmt.Errorf("too many active debug captures: %d > %d", len(kept), MaxActiveDebugCaptures)
	}
	encoded, err := common.Marshal(kept)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// StampDebugCaptures 服务端打戳：新任务的创建人 / 创建时间记为当前管理员与当前时间，已有任务沿用 before 中的原值
func StampDebugCaptures(after, before []DebugCapture, operatorID int, now time.Time) []DebugCapture {
	previous := make(map[string]DebugCapture, len(before))
	for _, capture := range before {
		previous[capture.ID] = capture
	}
	stamped := make([]DebugCapture, len(after))
	for i, capture := range after {
		if old, ok := previous[capture.ID]; ok {
			capture.CreatedBy, capture.CreatedAt = old.CreatedBy, old.CreatedAt
		} else {
			capture.CreatedBy, capture.CreatedAt = operatorID, now.Unix()
		}
		stamped[i] = capture
	}
	return stamped
}

func isCaptureID(id string) bool {
	if id == "" || len(id) > maxDebugCaptureID {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

type parsedCaptures struct {
	text     string
	captures []DebugCapture
}

var cachedCaptures atomic.Pointer[parsedCaptures]

// DebugCaptures 当前配置的全部任务（含已过期未清理的，调用方按 Active 过滤）；文本未变时复用解析结果
func DebugCaptures() []DebugCapture {
	text := setting.DebugCaptures
	if parsed := cachedCaptures.Load(); parsed != nil && parsed.text == text {
		return parsed.captures
	}
	// 配置写入前已通过结构校验，这里失败只可能来自测试直接改写，按无任务处理
	captures, _ := ParseDebugCaptures(text)
	cachedCaptures.Store(&parsedCaptures{text: text, captures: captures})
	return captures
}
