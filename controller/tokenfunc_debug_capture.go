package controller

import (
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/trace_setting"
	"github.com/gin-gonic/gin"
)

// 调用追踪 L3 抓包任务的接口（TokenFunc 二开）：保存前的时间相关校验与审计、进度、整渠道估算。

const errRequestPolicyConflict = "The configuration was modified by someone else. Please refresh and try again."

// prepareRequestPolicyUpdate 保存请求策略前调用，处理抓包任务：
//   - 必须带 expected 原值（任务整组存一个选项，缺了就可能整批覆盖别人的修改）；比对在写入事务里加行锁完成；
//   - 依赖当前时间的校验（有效期 ≤ 24h、生效 ≤ 20 个）并剔除已过期任务；
//   - 创建人与创建时间由服务端打戳：新任务记当前管理员与当前时间，已有任务沿用原值，客户端提交的值一律忽略。
//
// 返回保存成功后要写的审计参数（无抓包任务变更时为 nil）。
func prepareRequestPolicyUpdate(c *gin.Context, options, expected map[string]string) (map[string]any, bool) {
	value, ok := options[trace_setting.OptionKeyDebugCaptures]
	if !ok {
		return nil, true
	}
	original, hasExpected := expected[trace_setting.OptionKeyDebugCaptures]
	if !hasExpected {
		common.ApiErrorT(c, "Saving capture tasks requires the value you started editing from. Please refresh and try again.")
		return nil, false
	}
	now := time.Now()
	normalized, err := trace_setting.PrepareDebugCapturesForSave(value, now)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return nil, false
	}
	before, _ := trace_setting.ParseDebugCaptures(original)
	after, _ := trace_setting.ParseDebugCaptures(normalized)
	after = trace_setting.StampDebugCaptures(after, before, c.GetInt("id"), now)
	encoded, err := common.Marshal(after)
	if err != nil {
		common.ApiError(c, err)
		return nil, false
	}
	options[trace_setting.OptionKeyDebugCaptures] = string(encoded)
	return auditDebugCaptureChanges(before, after, now), true
}

// writeRequestPolicyConflict 保存冲突（库中当前值与 expected 不一致）返回 409
func writeRequestPolicyConflict(c *gin.Context) {
	c.JSON(http.StatusConflict, gin.H{"success": false, "message": errRequestPolicyConflict})
}

// auditDebugCaptureChanges 按任务 id 对比：新建 / 修改 / 停止（含提前停止与到期清理）
func auditDebugCaptureChanges(before, after []trace_setting.DebugCapture, now time.Time) map[string]any {
	previous := make(map[string]trace_setting.DebugCapture, len(before))
	for _, capture := range before {
		previous[capture.ID] = capture
	}
	var created, changed, stopped []map[string]any
	for _, capture := range after {
		old, existed := previous[capture.ID]
		delete(previous, capture.ID)
		switch {
		case !existed:
			created = append(created, auditDebugCapture(capture))
		case !sameDebugCapture(old, capture):
			changed = append(changed, auditDebugCapture(capture))
		}
	}
	for _, capture := range previous {
		entry := auditDebugCapture(capture)
		entry["expired"] = !capture.Active(now)
		stopped = append(stopped, entry)
	}
	if len(created)+len(changed)+len(stopped) == 0 {
		return nil
	}
	return map[string]any{
		"created": len(created), "changed": len(changed), "stopped": len(stopped),
		"created_tasks": created, "changed_tasks": changed, "stopped_tasks": stopped,
	}
}

// sameDebugCapture 字段逐一比较（Estimate 是指针，不能直接用 ==）
func sameDebugCapture(a, b trace_setting.DebugCapture) bool {
	ea, eb := a.Estimate, b.Estimate
	a.Estimate, b.Estimate = nil, nil
	if a != b || (ea == nil) != (eb == nil) {
		return false
	}
	return ea == nil || *ea == *eb
}

func auditDebugCapture(capture trace_setting.DebugCapture) map[string]any {
	entry := map[string]any{
		"id": capture.ID, "channel_id": capture.ChannelID, "user_id": capture.UserID, "token_id": capture.TokenID,
		"reason": capture.Reason, "expires_at": capture.ExpiresAt, "channel_only": capture.ChannelOnly(),
	}
	if capture.Estimate != nil {
		entry["estimate_requests"] = capture.Estimate.Requests
		entry["estimate_users"] = capture.Estimate.Users
	}
	return entry
}

// GetDebugCaptureProgress 返回当前配置中各抓包任务的进度
func GetDebugCaptureProgress(c *gin.Context) {
	captures := trace_setting.DebugCaptures()
	ids := make([]string, 0, len(captures))
	for _, capture := range captures {
		ids = append(ids, capture.ID)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": service.GetDebugCaptureProgress(ids)})
}

// GetDebugCaptureEstimate 估算渠道近 24 小时的请求数与用户数，整渠道抓包创建前确认用
func GetDebugCaptureEstimate(c *gin.Context) {
	channelID, err := strconv.Atoi(c.Query("channel_id"))
	if err != nil || channelID <= 0 {
		common.ApiErrorT(c, "Invalid channel ID")
		return
	}
	requests, users, err := model.EstimateChannelTraffic(channelID, time.Now())
	if err != nil {
		// 估算超时或失败不阻断创建：返回 -1，界面提示「无法估算」后仍可确认
		common.SysLog(common.LogText("debug capture estimate failed: channel_id=%d, error=%v", channelID, err))
		requests, users = -1, -1
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": trace_setting.DebugCaptureEstimate{Requests: requests, Users: users}})
}

// GetDebugCaptureTokens 列出指定用户的令牌（不含密钥），新建抓包任务时按用户下拉选令牌。
// 访问令牌需要 user:read（列出任意用户的令牌名属于用户管理的只读权限，不是读系统选项）
func GetDebugCaptureTokens(c *gin.Context) {
	userID, err := strconv.Atoi(c.Query("user_id"))
	if err != nil || userID <= 0 {
		common.ApiErrorT(c, "Invalid user ID")
		return
	}
	options, err := model.ListDebugCaptureTokenOptions(userID)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": options})
}
