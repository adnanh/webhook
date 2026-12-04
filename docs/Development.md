# 开发、目录与依赖管理

## 当前结构

```text
cmd/webhook/main.go         标准命令入口，只传递构建版本信息
webhook.go                 兼容入口：保留 go build / go run .
internal/
  app/                     CLI、服务启动、总配置、Admin、执行控制、平台适配
    adminui/               embed 资源，随二进制分发，无运行时前端依赖
    testdata/              集成测试命令与 JSON/YAML 模板，Go 不当作独立包扫描
  hook/                    Hook 定义、规则、请求解析与参数提取
  middleware/              请求 ID、日志与调试
  network/                 Hub/Agent、认证、HTTP/TCP 隧道、节点状态
  pidfile/                 平台相关 PID 文件管理
  update/                  清单、签名、下载校验、替换和回滚
examples/
  config/                  完整配置和历史模板样例
  demo-hook/               跨平台、无发布副作用的演示命令
  basic/ signature/ files/ execution/ hotreload/ admin/ network/
docs/                      中文文档入口 README.md
  examples/                既有组网/OSS 发布场景，保留原路径
scripts/                   shell / PowerShell 安装脚本
.github/workflows/         多系统 CI 与 Release
```

按照 [Go 官方模块组织建议](https://go.dev/doc/modules/layout)，命令集中在 `cmd`，不可供其他模块导入的实现放在 `internal`，无需为了目录数量拆成多个 Go module。此仓库保持一个 go.mod，没有引入没有实际需求的 `pkg/` 或 go.work。应用层仍是进程级 CLI，使用全局 flag，不承诺作为可反复启动的库使用。

模块路径为 `github.com/xtulnx/webhook`，代码中的内部 import 同步迁移到本仓库；二进制名称和配置格式继续保持兼容。来源与版本迁移见[项目说明](Project-Origin.md)。`go 1.21` 是语言兼容下限；`toolchain go1.26.11` 建议使用已修复已知标准库漏洞的工具链。生产制品应使用[仍受支持且包含安全补丁的 Go](https://go.dev/doc/devel/release#policy)，CI 的 stable 构建承担发布验证，Go 1.21 仅承担兼容性验证。

WebSocket 依赖固定为官方修复提交 `d67f41855da4` 对应的伪版本 `v1.5.4-0.20240701034025-d67f41855da4`，修复 [GO-2026-6278](https://pkg.go.dev/vuln/GO-2026-6278)。当前正式标签 latest 仍为 v1.5.3，不能通过重新安装 latest 获得这项修复。其依赖带入 x/net，并按模块版本选择同步更新 x/sys；go.mod/go.sum 一起维护。

## vendor 是不是过时了？

**vendor 没有被 Go 废弃，也不是错误用法。** Go Modules 同时支持模块缓存和 vendoring；Go 官方仍提供 `go mod vendor` 与 `-mod=vendor`。对于需要离线交付、把依赖源码一并审计或不能访问模块代理的环境，vendor 仍有价值。[官方模块参考](https://go.dev/ref/mod#vendoring)

此仓库的默认流程改为维护 `go.mod` 和 `go.sum`，移除已跟踪的 vendor 源码，避免把业务改动淹没在依赖副本里。`go.sum` 负责内容校验，`go.mod` 描述模块版本与依赖图；移除 vendor 不等于取消版本固定。构建自动下载缺失依赖，`go mod download` 可提前预热缓存。

```sh
go mod download
go mod verify
go build ./cmd/webhook
go test ./...
# 调整依赖或 import 后检查生成差异：
go mod tidy
git diff -- go.mod go.sum
```

`go get module@version` 只用于有意调整依赖版本，不再作为每次 build/test 的前置“安装”动作。普通构建测试不会主动 tidy 或升级依赖。

确需离线分发时，在联网、可信的准备环境生成完整源码包，再交付离线机器：

```sh
go mod vendor
# vendor/ 默认被 .gitignore 忽略，可纳入单独离线源码归档。
# 离线机器同样需要兼容 Go 工具链：
GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off go build -mod=vendor ./cmd/webhook
```

存在 vendor 时 Go 可能默认使用 vendor，因此本地临时生成后若要回到模块模式，删除自己生成的目录或显式 `-mod=mod`。离线需要提前准备 Go 工具链，只有 vendor 并不能满足自动下载工具链的需求。

## 迁移兼容性

- `go build`、`go run .` 保留兼容；新增规范入口 `./cmd/webhook`。推荐输出到 `build/`。
- 旧的根目录 `hooks*.example` 和 `webhook.yaml.example` 移到 `examples/config/`；引用这些文件的自定义脚本需要更新路径。默认实际配置名 `hooks.json` 行为不变。
- 根目录 `adminui/` 随应用移到 `internal/app/adminui/`，embed 路径仍相对同一包，不影响最终二进制。
- `test/` 移到 `internal/app/testdata/`，集成测试仍编译辅助命令，并同时验证 JSON/YAML。
- 旧的 `go test -run ... .` 应改成 `go test -run ... ./internal/app`；`go test ./...` 保持不变。
- `internal/buildinfo` 统一源码构建版本 `1.0.0-dev` 和仓库身份；正式发布的版本来自 tag，覆盖两个入口的 `main.version`。
- 保留 `make install` 的 INSTALL_DIR / BINARY_NAME 自定义以及 release-linux/release-linux-x86/release-windows。
- 发布仍可使用 `-X main.version=...`、`-X main.updateManifestPublicKey=...`；两个入口使用同一套应用逻辑。
- 不再使用 Go 1.14 的遗留 Travis 配置，统一 GitHub Actions。

## 常用命令

```sh
make build             # build/webhook，Windows 为 build/webhook.exe
make demo              # 额外编译 build/demo-hook
make smoke             # Python 标准库驱动的完整演示验证
make test              # go test ./...
make vet               # go vet ./...
go test -race ./...    # 支持 race 的平台可用
make install INSTALL_DIR="$HOME/.local/bin"
make release-linux-x86
make release OS='darwin linux' ARCHS='amd64 arm64'
make release-windows
```

Release 目标按 `go tool dist list` 过滤不支持的平台组合；构建失败立即停止，多个 release 目标不会互相清空前一次归档。`make clean` 显式清理 build、dist 及根目录二进制。Make 打包命令需要 POSIX shell、Go 和 Python 3，使用 `scripts/release.py` 生成归档；Windows 原生优先使用 Go 命令或 GitHub Actions。四类命令与矩阵见[四类型发行归档](Operations.md#四类型发行归档)。

代码执行 gofmt，测试跟随所属包，平台代码保持 `_windows.go`、`_unix.go` 等后缀和 build tags。测试专用 socket 辅助函数已放入 `_test.go`，不进入正式程序。

## 发布和签名

`.github/workflows/build.yml` 在分支推送和 PR 时运行，也作为 Release 的可复用检查流程。Ubuntu 覆盖 Go 1.21 兼容下限，Linux / macOS / Windows 覆盖 stable；使用 go.sum 缓存依赖及构建结果，同一分支新任务取消过期 CI。检查包含 build、test、vet、离线安装器测试，以及 Linux 上的发布流程测试与演示 smoke。Windows 安装测试分别运行 Windows PowerShell 5.1 和 PowerShell 7，校验与解压不依赖模块自动发现；失败场景同时验证错误原因与旧文件保留。安装和发布流程测试也可本地执行：

```sh
python3 scripts/test-installers.py
python3 scripts/test-release.py
# 在 PowerShell 5.1 / 7 中验证实际 SHA256、文件句柄释放和 ZIP 函数：
# ./scripts/test-install-powershell.ps1
```

`.github/workflows/release.yml` 在推送 `v*` tag 或手动指定**已存在的 tag** 时发布。手动输入 `1.0.0` 会归一化为 `v1.0.0`，所有检查、构建和清单都使用该 tag 对应的同一提交，避免把运行工作流的分支误发为指定版本。文档中的 `vX.Y.Z` 均应替换为实际新版本。

发布构建按 5 个系统分组复用工具链，15 个平台分别生成 full/webhook/hub/agent，共 60 个 tar.gz；Windows 另外生成四类的 386 / amd64 / arm64 ZIP，共 12 个。Linux ARM 使用 GOARM=6（ARMv6 / ARMv7）。所有二进制禁用 CGO、使用 trimpath 并注入版本。Release 包含 checksums.txt、两份更新清单及各自签名、三个安装入口 `install.sh` / `install.ps1` / `install.cmd`，共 80 个资产。旧 `update-manifest.json` 仅引用 15 个 full tar.gz，`update-manifest-v2.json` 引用全部 60 个 tar.gz，保持历史更新器兼容。

签名使用 GitHub secret `UPDATE_SIGNING_PRIVATE_KEY`（PEM Ed25519 私钥），构建使用 repository variable `UPDATE_MANIFEST_PUBLIC_KEY`（Base64 编码的原始 32 字节公钥；格式以 `internal/update` 实现为准）。私钥留在 CI secret 或独立签名系统，不能提交仓库。正式版与预发布版都必须配置签名：缺少任一项或公钥格式不正确时，prepare 阶段直接失败；公私钥不匹配或签名失败时，拒绝公开发行。不再生成未签名占位文件。已有未签名历史制品不受此工作流变更追溯修改。

发布前拒绝零字节资产，再创建草稿，全部资产上传后才公开，避免安装脚本看到不完整的 latest；正式版本显式标记为 Latest，避免历史上游 2.x tag 影响当前 1.x 版本的默认安装；带 `-rc.1` 等后缀的版本自动标为 prerelease，不参与默认 latest 安装。失败的草稿可重新运行补齐，已公开的版本拒绝覆盖，应使用新 tag 修复。工作流默认仅有 contents:read，只有 publish 任务有 contents:write。

```sh
# 示例仅注入版本，未注入受信公钥；不要把私钥传给 -ldflags。
go build -trimpath -ldflags='-s -w -X main.version=1.0.0' -o build/webhook ./cmd/webhook
./build/webhook -version
```

### rc.1 后的签名收尾

2026-12-02 复核的 `v1.0.0-rc.1` 发行流程成功，但两份签名为空白占位，四类程序在线检查均为 `verified: false`。源码签名专项已通过，不表示该发布已签名。完成受信发布时：

1. 在可信环境生成并保管 Ed25519 密钥。进入 GitHub 仓库 **Settings → Secrets and variables → Actions**，将完整 PEM 私钥放入 secret `UPDATE_SIGNING_PRIVATE_KEY`，将对应原始 32 字节公钥的 Base64 放入 variable `UPDATE_MANIFEST_PUBLIC_KEY`。不要提交私钥，也不要把 PEM 公钥直接填入该 variable。
2. 配置完成后，为已复核提交创建并推送新 tag，例如 `v1.0.0-rc.2`，等待 release 工作流成功。公钥在构建时注入，不能只给旧清单补签名；不覆盖已公开的 rc.1。
3. 下载新版本的本机类型归档，核对 checksums.txt 和 `-build-info`，再运行新程序的 `update check --version v1.0.0-rc.2 --json`，应得到匹配的类型及 `verified: true`。其余类型同样检查。
4. rc.1 程序没有内置这把公钥，配置 CI 不会追溯改变旧程序。首次迁移使用独立可信渠道核验的新程序及既有 `--self --target` 更新流程，保留类型与备份；以后保持公钥即可使用默认受信在线更新。程序更新仍不自动重启服务。

Linux 原生 CI 与交叉发行均已具备，真实 systemd 服务安装、启停、宽限期退出和卸载仍须在获准的隔离 Linux 环境执行，参见 [Linux systemd 服务管理](CLI-Management.md#linux-systemd-服务管理)。该验收不通过时不宣布服务部署收尾完成。

发布新 tag 前跑测试、静态检查和演示，检查归档包含正确平台二进制，且已配置的签名公钥能验证发布清单。安装/更新回滚流程见[运维](Operations.md)。

2026-12-03 新增独立的发布检查任务，执行四种构建的 race 与 govulncheck、前端配置表单测试，以及隔离 CI runner 上的真实 root → nobody UID/GID 切换。该任务随 Release 的可复用 CI 一起执行，失败会阻止制品构建。它不等于目标环境的 systemd 部署验收。完整手动操作与通过标准见[正式发布验收](Release-Readiness.md)。
