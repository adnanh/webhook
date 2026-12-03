# webhook

**Webhook 自动化与内网执行服务。**

使用 Go 编写，支持回调认证、参数提取、命令执行、Admin 可视化管理，以及 Hub/Agent 跨内网执行和 HTTP/TCP/UDP 转发。适合自动部署、内部运维和多节点自动化。

本项目保持 `webhook` 命令和已有配置兼容，使用 [Go Modules](go.mod) 管理依赖，当前版本线为 1.x。从历史 2.x 构建升级时，请先阅读[项目来源与迁移说明](docs/Project-Origin.md)。

在线阅读也可访问[仓库文档](https://github.com/xtulnx/webhook/blob/master/docs/README.md)。

**[完整中文文档](docs/README.md) · [可运行演示](examples/README.md) · [参数参考](docs/Webhook-Parameters.md) · [开发与目录迁移](docs/Development.md)**

## 安装或更新最新版

Linux / macOS：

```sh
curl -fsSL https://raw.githubusercontent.com/xtulnx/webhook/master/scripts/install.sh | sh
```

Windows PowerShell：

```powershell
& ([scriptblock]::Create((Invoke-WebRequest -UseBasicParsing https://raw.githubusercontent.com/xtulnx/webhook/master/scripts/install.ps1).Content))
```

重复执行即可更新，脚本自动识别平台并校验 SHA256。Windows 提供 [CMD 入口](scripts/install.cmd)；自定义目录、指定版本和服务重启说明见[安装文档](docs/Operations.md#安装和构建)。

## 生成自己的配置

使用内置分类模板，无需记忆字段或安装额外脚本。YAML 带中文注释，JSON 不含注释；生成文件默认拒绝覆盖。

```sh
webhook config template list
webhook config init --dir ./local
webhook config admin --config ./local/webhook.yaml # 临时编辑总配置和 Hooks，不启动业务服务
webhook config template hook --output ./local/new-hook.yaml
# 按注释编辑新 Hook 的 ID、命令和规则，再通过 hooks add --from 添加。
webhook config template global hub admin --output hub.yaml
webhook config template global agent --format json --output agent.json
```

全局、Hook 数组/单对象、Hub/Agent/级联、Admin、TLS、本地测试上下文均有模板。完整用途及“查看 → 填写 → 校验 → 应用”流程见 [CLI 配置管理](docs/CLI-Management.md)。Hub/Agent 启动前必须配置真实地址和独立令牌；生成模板不会自动启动服务。

## 快速体验

从仓库根目录运行，需要 Go 和 curl：

```sh
make demo
./build/webhook -c examples/basic/webhook.yaml
```

另一个终端发送请求：

```sh
curl 'http://127.0.0.1:9000/hooks/hello?env=dev' \
  -H 'Content-Type: application/json' \
  -H 'X-Demo-Token: local-demo-only' -H 'X-Trace: trace-001' \
  --data '{"user":{"name":"小明"}}'
```

响应：`{"arguments":["小明","dev","POST"],"trace":"trace-001"}`。错误 token 返回 403；GET 返回 405。演示只打印输入，不做真实部署。Windows 与纯 Go 构建步骤见[快速开始](docs/Quickstart.md)。

## 能力一览

| 方向 | 功能与文档 |
| --- | --- |
| 请求输入 | JSON、XML、表单、multipart、原始 body；[参数、环境和临时文件映射](docs/Referencing-Request-Values.md) |
| 认证规则 | [AND/OR/NOT、值、正则、HMAC、IP、Scalr](docs/Hook-Rules.md) |
| 命令控制 | [同步/异步、输出回传、超时、每 Hook 并发](docs/Hook-Definition.md) |
| 配置管理 | [YAML 总配置、多文件、目录自动发现、热加载、状态](docs/Configuration.md)与[模板](docs/Templates.md) |
| 管理界面 | [TOTP 登录、JWT 会话、在线 Hook 编辑、认证 API](docs/Admin.md) |
| 内网执行 | [Hub/Agent、公开 Hook 路由、授权 TCP/UDP、级联、临时共享](docs/Network.md) |
| 运行维护 | [TLS、可信代理、IP 控制、请求限制、日志、systemd、安装和更新回滚](docs/Operations.md) |

![Admin 管理界面](images/img02.webp)

默认普通服务监听 `0.0.0.0:9000`，Hook 路径为 `/hooks/<id>`。默认没有触发规则就允许执行，生产接入请配置签名和访问控制。随附本机演示绑定 `127.0.0.1`。

## 源码与依赖

```sh
go mod download
go build -o build/webhook ./cmd/webhook
go test ./...
go vet ./...
```

代码组织为 `cmd/webhook` 命令入口、`internal/app` 应用及多个 `internal` 功能包。根目录 `go build` 继续兼容；参考配置已移至 [examples/config](examples/config/)。

依赖默认使用 `go.mod` / `go.sum`，不再提交 vendor。vendor 仍是 Go 支持的离线分发方式；按需 `go mod vendor`，取舍与迁移说明见[开发指南](docs/Development.md#vendor-是不是过时了)。Go module 为 `github.com/xtulnx/webhook`。最低语言版本保持 Go 1.21，推荐使用仍受支持的稳定 Go 工具链。

已有组网和 OSS 场景保留在 [docs/examples](docs/examples/)。贡献方式见 [CONTRIBUTING.md](CONTRIBUTING.md)。项目沿用 [MIT License](LICENSE)。

## 项目来源

本项目起源于 [adnanh/webhook](https://github.com/adnanh/webhook)，感谢 Adnan Hajdarevic 和上游贡献者提供基础实现。原始提交历史及版权声明继续保留，详见[来源与致谢](docs/Project-Origin.md#来源与致谢)。
