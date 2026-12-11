package controller

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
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
	GetRequestPolicy(c)
}
