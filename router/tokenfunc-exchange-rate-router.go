package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"

	"github.com/gin-gonic/gin"
)

// registerExchangeRateRoutes 挂牌汇率的参考行情接口（TokenFunc 二开）；汇率本身通过 /api/option 保存，只有 Root 能改，参考接口同样只给 Root
func registerExchangeRateRoutes(apiRouter *gin.RouterGroup) {
	exchangeRateRoute := apiRouter.Group("/tokenfunc/exchange-rate", middleware.RootAuth())
	exchangeRateRoute.GET("/reference", controller.GetExchangeRateReference)
}
