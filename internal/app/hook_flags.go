//go:build !hub

package app

import "flag"

const supportsLocalHooks = true
const supportsAgentCommand = supportsNetwork

var (
	noPanic         = flag.Bool("nopanic", false, "未开启详细日志时，允许在无法加载 Hook 的情况下继续运行")
	hotReload       = flag.Bool("hotreload", false, "监视 Hook 文件变化并自动重新加载")
	hooksURLPrefix  = flag.String("urlprefix", "hooks", "本地 Hook 的 URL 前缀（访问路径为 /前缀/Hook标识）")
	asTemplate      = flag.Bool("template", false, "将 Hook 配置文件作为 Go 模板解析")
	maxMultipartMem = flag.Int64("max-multipart-mem", 1<<20, "解析 multipart 表单时的内存上限（字节），超出后缓存到磁盘")
	httpMethods     = flag.String("http-methods", "", `默认允许的 HTTP 方法（例如 POST），多个方法用逗号分隔`)
)

func registerLocalHookFlags() {
	flag.Var(&hooksFiles, "hooks", "Hook 配置文件路径（JSON 或 YAML），可重复指定以加载多个文件")
	flag.Var(&hooksDirectories, "hooks-dir", "包含 JSON 或 YAML Hook 配置的目录，可重复指定；自动监视目录变化")
}
