package middleware

import (
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// DebugCapture L3 抓包中间件（TokenFunc 二开）：必须注册在 Distribute 之后（用户 / 令牌已知）、
// ResponseBodyFilter 之前。这样抓包 writer 位于过滤器内层，拿到的是客户端实际收到的字节；
// 收尾 defer 在过滤器写完之后、BodyStorageCleanup 清理请求体之前执行。没有生效任务时不做任何事。
func DebugCapture() gin.HandlerFunc {
	return func(c *gin.Context) {
		session := service.BeginDebugCapture(c)
		if session == nil {
			c.Next()
			return
		}
		defer service.FinishDebugCapture(c, session)
		c.Next()
	}
}
