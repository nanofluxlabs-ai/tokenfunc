package controller

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/trace_setting"
	"github.com/gin-gonic/gin"
)

func GetRequestPolicy(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"options": model.CurrentRequestPolicy().Options,
		// TokenFunc 二开：内置上游错误识别表（只读，在代码里维护），前端展示用
		"upstream_error_builtin_rules": operation_setting.BuiltinUpstreamErrorRules(),
	}})
}

func UpdateRequestPolicy(c *gin.Context) {
	var request struct {
		Options map[string]string `json:"options"`
		// TokenFunc 二开：客户端编辑时看到的原值，与当前值不一致即拒绝保存（防并发覆盖）
		Expected map[string]string `json:"expected"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	// TokenFunc 二开：抓包任务的时间相关校验、并发冲突检测与审计参数
	captureAudit, ok := prepareRequestPolicyUpdate(c, request.Options, request.Expected)
	if !ok {
		return
	}
	// TokenFunc 二开：保存前抓一份当前值（含默认值），保存后只把真正变化的键连同前后值写进审计；
	// 否则这次保存只留下中间件兜底的一条 generic 记录，事后查不出改了哪个开关
	previousOptions := model.CurrentRequestPolicy().Options
	if err := model.UpdateRequestPolicyOptionsExpect(request.Options, request.Expected); err != nil {
		if errors.Is(err, model.ErrRequestPolicyConflict) {
			writeRequestPolicyConflict(c)
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
		return
	}
	if captureAudit != nil {
		recordManageAudit(c, "trace.debug_capture.update", captureAudit)
	}
	// 抓包任务上面已按任务逐条记录，不再重复进逐键差异
	changedKeys := make([]string, 0, len(request.Options))
	for key, value := range request.Options {
		if key != trace_setting.OptionKeyDebugCaptures && previousOptions[key] != value {
			changedKeys = append(changedKeys, key)
		}
	}
	if len(changedKeys) > 0 {
		slices.Sort(changedKeys)
		changes := make([]map[string]any, 0, len(changedKeys))
		for _, key := range changedKeys {
			changes = append(changes, auditOptionChange(key, previousOptions[key], request.Options[key]))
		}
		recordManageAudit(c, "request_policy.update", map[string]any{"keys": strings.Join(changedKeys, ", "), "options": changes})
	}
	GetRequestPolicy(c)
}
