package jsplugin

import "slices"

// TokenFunc 二开：二开控制台页与文档中心同样是插件路由不能进入的命名空间，
// 否则插件路由会抢走这些页面的刷新与直接访问。新增二开顶级页面时同步加在这里。
func init() {
	reservedRouteNamespaces = append(reservedRouteNamespaces,
		"/docs",
		"/enterprise",
		"/enterprise-billing",
		"/enterprise-leads",
		"/finance",
		"/log-archive",
		"/promoter-center",
		"/promoters",
		"/quotes",
		"/reconciliation",
	)
}

// tokenfuncReservedKeys 是二开在网关根路径上额外占用的顶级段（如 /enterprise/employee/me 公开接口），
// 上游 pluginkit.NewAPIReservedKeys 的固定表不含它们；插件 key 不能取这些值已由上面的命名空间规则保证。
var tokenfuncReservedKeys = []string{"enterprise"}

// TokenFuncReservedKeys 返回二开额外保留的插件 key，供路由测试与上游保留键表合并比对。
func TokenFuncReservedKeys() []string {
	return slices.Clone(tokenfuncReservedKeys)
}
