# 部署与运维

## 安装和构建

源码构建：[快速开始](Quickstart.md)。规范命令为 `go build -o build/webhook ./cmd/webhook`，根目录 `go build` 继续可用。以下脚本自动识别系统和架构，安装或更新到 GitHub Releases 的最新正式版本；重复执行同一命令即可更新，不需要 Go 环境。

Linux、macOS、FreeBSD、OpenBSD：

```sh
curl -fsSL https://raw.githubusercontent.com/xtulnx/webhook/master/scripts/install.sh -o install.sh
sh install.sh
webhook -version
```

默认安装到 `/usr/local/bin`，无写权限时使用 sudo。安装到用户目录、不需要 sudo：

```sh
WEBHOOK_INSTALL_DIR="$HOME/.local/bin" sh install.sh
# 若尚未配置 PATH：
export PATH="$HOME/.local/bin:$PATH"
```

Windows 使用 PowerShell 5.1 或更新版本，默认安装到 `%LOCALAPPDATA%\Programs\webhook`，并添加到用户 PATH，无需管理员权限：

```powershell
Invoke-WebRequest -UseBasicParsing https://raw.githubusercontent.com/xtulnx/webhook/master/scripts/install.ps1 -OutFile install.ps1
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\install.ps1
# 新开终端后可直接运行：
webhook -version
```

SHA256 校验和 ZIP 解压直接使用 .NET，不依赖 `Get-FileHash` / `Expand-Archive` 的模块自动发现，无需另外安装 tar；旧 Release 若只有 tar.gz，在系统已有 `tar.exe` 时自动回退安装。下载后可以先审阅脚本；执行策略仅对本次 PowerShell 进程生效。仓库中还提供 CMD/双击入口，需将 `install.cmd` 和 `install.ps1` 放在同一目录：

```bat
scripts\install.cmd
scripts\install.cmd -Version v1.0.0 -InstallDir "D:\Tools\webhook"
```

以上版本号仅作格式示例，需替换为真实发布版本。PowerShell 可直接使用 `-Version`、`-InstallDir`、`-Repo`、`-BinaryName`、`-Type` 参数；两个平台均支持以下环境变量：

| 环境变量 | 默认值 / 作用 |
| --- | --- |
| `WEBHOOK_REPO` | `xtulnx/webhook`，格式为 owner/repo |
| `WEBHOOK_VERSION` | `latest`，也可指定 `vX.Y.Z` 或 `X.Y.Z`；预发布版本需显式指定 |
| `WEBHOOK_INSTALL_DIR` | Unix `/usr/local/bin`；Windows `%LOCALAPPDATA%\Programs\webhook` |
| `WEBHOOK_BINARY_NAME` | `webhook` / `webhook.exe`，仅文件名，Windows 自动补 `.exe` |
| `WEBHOOK_TYPE` | 首次安装默认 full；已有安装默认保持目标类型，可选 full/webhook/hub/agent |

```sh
WEBHOOK_VERSION=v1.0.0 WEBHOOK_INSTALL_DIR="$HOME/.local/bin" sh install.sh
```

脚本先识别已有程序的身份并保持构建类型，再将 latest 解析为固定 tag，再下载对应归档及 checksums.txt，强制核验 SHA256，运行新程序确认类型、平台和版本，最后替换目标。下载、校验、解压或版本检查失败时保留原文件。Unix 使用同目录临时文件和重命名，可替换正在运行的二进制；Windows 更新前需停止占用 webhook.exe 的服务或进程。

源码及发行流程已支持 full、webhook、hub、agent 四类。本次改动不会自动为已有 Release 补齐制品，安装前应确认所选版本包含目标类型。其他类型的选择与保持此前已用模拟制品测试。已有安装不允许通过脚本直接变更类型；跨类型请使用下文带迁移配置检查的 `update apply --type ... --force-type-change`。脚本拒绝身份未知的已有文件及符号链接目标，并与内置更新器共用 `<目标>.update.lock`。Windows PowerShell 5.1 和 PowerShell 7 的离线安装测试已通过，覆盖身份、类型保持、旧版兼容、目标锁及文件占用失败后的恢复；测试中的用户 PATH 写入已隔离为内存状态，不修改注册表。该安装验收不代表四种真实制品的升级验收，也不代表生产服务已完成实机验收。

安装脚本只替换指定目录下的程序，不修改服务配置，也不自动重启服务。更新已有安装时，`WEBHOOK_INSTALL_DIR` / `-InstallDir` 应指向原安装目录；安装后手动重启服务。需要更新状态和回滚记录时，使用下文内置 `webhook update` 命令。

运行环境需要能访问 GitHub API、GitHub Releases 及其下载域名。Unix 需要 curl 或 wget、tar，以及 sha256sum / shasum / sha256 中的一种；缺少校验工具时会报错。Windows ZIP 和安装脚本也随新 Release 发布。安装脚本的 SHA256 校验与下述更新清单签名验证是两个不同机制。

## 查询二进制身份

```sh
webhook -build-info
webhook -version
```

`-build-info`（也接受 `--build-info`）输出单个 JSON 对象，然后退出，不加载 Hook、不监听端口、不创建 PID 或运行控制资源。JSON 字段为：`schemaVersion`（当前 1）、`product`（webhook）、`version`、`binaryType`（full、webhook、hub 或 agent，取决于构建）、`os`、`arch` 和 `repository`。查询在服务参数校验前执行，但显式提供的总配置仍须可读取和解析；更新器应单独调用该参数。它不能与 `-version` 或 `-list-cipher-suites` 同时使用。

两个程序入口均支持该查询，版本来自现有 main.version 构建注入。原有 `-version` 的 `webhook version X.Y.Z` 文本格式保持不变。默认构建身份为 full；使用 `-tags webhook` 或 `make build TYPE=webhook` 生成实际裁剪的 webhook 构建，身份为 webhook。类型由编译选择，不提供修改类型的运行参数。hub 使用 `-tags hub` 或 `make build TYPE=hub`；agent 使用 `-tags agent` 或 `make build TYPE=agent`。身份用于后续制品选择与核对，不代替签名与哈希验证；更新器已接入该查询、类型化清单和显式类型变更协议；安装脚本也已接入类型选择与保持；四种源码构建与发行矩阵已完成，四类真实制品的升级/切换/回滚整体验收仍单独记录。

## 历史版本迁移

当前版本线从 `v1.0.0` 开始；源码构建默认显示 `1.0.0-dev`，正式发布以 tag 为准。历史安装若显示 `2.8.3` 等版本，内置更新器不会自动将较小的 `1.0.0` 判断为更新。首次使用安装脚本指定已发布的 1.x 版本完成迁移，并指向原安装目录；命令名、配置和服务路径可继续沿用。操作步骤见[迁移说明](Project-Origin.md#从历史-2x-构建迁移)。

## systemd 常驻

本工具已提供原生 `webhook service install/start/stop/restart/status/enable/disable/uninstall` 命令，用户已在干净 Linux arm64 VM 通过基础管理、HTTP 就绪、在途等待、超时取消、命令进程组清理及卸载保留配置的一键验收，详见[正式发布验收](Release-Readiness.md)。start/restart 返回 active 后，业务脚本仍应等待 HTTP 就绪；详见 [CLI 服务管理](CLI-Management.md#linux-systemd-服务管理)。以下手工 unit 示例仍可使用，CLI 不接管手工或已修改的单元。

先准备服务用户、可读配置、可执行脚本和可写工作目录。示例路径按自己的机器调整：

```ini
[Unit]
Description=Webhook service
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=webhook
Group=webhook
WorkingDirectory=/var/lib/webhook
ExecStart=/usr/local/bin/webhook -c /etc/webhook/webhook.yaml -shutdown-timeout 30s
KillMode=mixed
TimeoutStopSec=35s
Restart=on-failure
RestartSec=5
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now webhook
sudo systemctl status webhook
journalctl -u webhook -f
```

上面单元通过 journald 收集标准错误；需要运行日志时在总配置设置 `verbose: true`。未配置命令身份时，Hook 命令继承 `User` 和 `Group`。需要全局默认用户或单个 Hook 覆盖时，使用 [`command-user`/`command-group`](Hook-Definition.md#执行用户unix)；服务以普通用户运行时不能切换到其他身份。不要为了监听低端口让部署脚本长期以 root 执行，可通过反向代理或 [socket 激活](Systemd-Activation.md) 监听。

受管单元在安装时固定宽限期和 systemd 停止预算；调整 YAML 中的宽限期后，需要按 [服务迁移说明](CLI-Management.md#linux-systemd-服务管理) 重新安装单元。手工单元应同时调整 ExecStart 中的 `-shutdown-timeout` 和 `TimeoutStopSec`。

PID 文件用于外部进程管理，systemd 通常无需它。Unix SIGTERM/Ctrl+C、Windows 控制台 Ctrl+C 会触发有界退出：先拒绝新的 Hook 执行（503），关闭 HTTP 监听并等待已接受的同步/异步命令及 HTTP 请求。`shutdown-timeout` 默认 30s，0 不等待，负数无效；总配置修改后需重启。宽限期超时会取消命令（Unix 终止命令进程组，Windows 终止命令 Job 内的进程及其后代）、关闭 HTTP 连接，最多另留 2 秒清理临时文件和执行名额，然后结束进程。系统服务的停止时限应覆盖宽限期及清理时间。

进程内 Agent（包括仅经 Hub 执行、不监听本地端口的模式）同样等待在途任务，并在等待结束后断开组网连接。PID 文件和 CLI 运行控制资源沿用退出清理流程；普通 Unix 监听 socket 随监听器关闭清理。纯组网 Agent 与临时 agent 命令仍按其原有上下文取消流程退出。此行为不提供任务持久化、自动重试或整棵派生进程树终止保证；强制杀进程、系统崩溃或宽限期耗尽时，异步任务仍可能未完成。

Windows 每条业务命令使用私有 Job。程序先通过创建时 Job 列表创建一个挂起的自身副本，再将它指定为业务命令的父进程，使业务命令在创建时继承 Job；不再先启动业务命令再绑定 Job。该辅助进程不恢复执行、不加载配置，每条在途命令会额外占用一个挂起进程，随 Job 关闭清理。Job 或辅助进程创建失败时拒绝执行，不降级为无约束启动。命令超时、请求取消及退出宽限期耗尽会终止 Job 内后代；直接子进程结束并完成输出等待后，也会清理仍留在 Job 内的后台进程。命令使用独立控制台进程组，避免服务 Ctrl+C 提前打断宽限期内的任务。通过外部服务或其他进程代为创建的进程不属于此 Job 边界。

Windows Hook 文件替换遇到短暂读占用时最多重试 500ms，仅重试不会移动原文件的占用错误；每次尝试前重新核对 Hook 来源集合的文件身份与内容，发现外部编辑或替换即拒绝保存，保留外部修改。持续占用仍返回错误并保留原文件，不先删除再覆盖。该检查不提供文件系统级比较并交换保证；外部编辑器不参与目录锁时，最终检查与替换之间仍有短暂竞争窗口。此重试仅针对配置文件替换，不重试业务命令。

## 原生 HTTPS 与 socket

```sh
webhook -hooks /etc/webhook/hooks.yaml -secure \
  -cert /etc/webhook/fullchain.pem -key /etc/webhook/privkey.pem \
  -tls-min-version 1.2 -verbose
webhook -list-cipher-suites -tls-min-version 1.2
# Unix socket（父目录需存在且可写）
webhook -hooks /etc/webhook/hooks.yaml -socket /run/webhook/webhook.sock -verbose
```

Windows 可使用 `-socket '\\.\pipe\webhook'`。socket 优先于 IP/port；Unix `setuid` 和 `setgid` 必须配对，且不能与 socket 一起使用。证书续期后需重启进程，Hook 热重载不会重载证书。TLS 1.3 cipher 不由 `cipher-suites` 控制。

## 反向代理与访问控制

总配置示例：

```yaml
ip: 127.0.0.1
port: 9000
real-ip-header: X-Real-IP
trusted-proxies: 127.0.0.1,::1
# 白名单和黑名单只配置一种；按实际访问者网段调整。
access-whitelist: 192.0.2.0/24,127.0.0.1,::1
max-body-size: 10485760
command-timeout: 30s
max-concurrency: 2
```

Nginx 的 HTTPS server 内：

```nginx
location / {
    proxy_pass http://127.0.0.1:9000;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_set_header X-Forwarded-Proto $scheme;
    client_max_body_size 10m;
    proxy_read_timeout 65s;
}
```

只信任自己控制的代理地址，不把所有私网网段一概作为可信代理。`X-Forwarded-For` 模式从右向左找第一个不可信地址；请求体经过 Hub 转发时由 Hub 设置受保护的来源信息。完整 WebSocket/Nginx 配置见 [组网指南](Network.md)。Nginx 与应用上限应相互配合；请求体限制针对 Hook 解析，Admin 登录等入口应另在代理限制。

Admin 默认为关闭，启用时建议单独限制来源和登录频率；反向代理终止 TLS 时注意会话 cookie 的 Secure 属性，见 [Admin](Admin.md)。命令启动日志隐藏参数及环境变量值，脚本输出仍可能包含机密，debug 还可能暴露请求体；密钥和个人信息应在外围日志系统做好访问控制和保留期设置。

## 检查、更新、应用与回滚

```sh
webhook update check
webhook update check --json
webhook update check --version vX.Y.Z
webhook update apply --state-dir /var/lib/webhook/update --yes
webhook update rollback --state-dir /var/lib/webhook/update
```

`vX.Y.Z` 代表实际存在的发布 tag。CLI 默认更新来源 `xtulnx/webhook`，`--repository owner/repo` 可指定其他兼容仓库；它不读取服务总配置中的 `update-repository`。`--target` 可指定替换目标，默认当前可执行文件。状态目录默认**当前工作目录**，不是可执行文件目录；apply 和 rollback 应指定同一个目录。Admin 只显示进程内最近检查结果，当前不会读取此磁盘状态；服务参数 `update-state-dir` 尚未接入实际逻辑。

更新机制下载对应 GOOS/GOARCH 的归档，校验 SHA256、检查更新清单 Ed25519 签名（有内置公钥时），执行新二进制确认版本，再替换目标，并保存 `<目标>.previous` 与状态文件。目标目录和状态目录都需相应读写权限。未内置受信公钥时 check 可查询，但 apply 默认拒绝；`--allow-unsigned` 是显式跳过清单签名信任的降级选项，不建议日常启用。有公钥而签名无效时应查清原因。

更新探测优先执行 `-build-info`，要求 schemaVersion=1、产品为 webhook、类型属于 full/webhook/hub/agent，并校验版本、仓库格式及当前系统/架构。只有探测以退出码 2 明确报告 `flag provided but not defined: -build-info` 且 stdout 为空时，才回退到 `-version`；旧版必须报告有效的 `webhook version ...`，按 full 兼容。旧版无法提供结构化平台信息，因此以可在本机执行为兼容前提，不宣称完成了平台身份核验。损坏 JSON、不支持的身份版本、未知产品或类型、平台不符及其他执行错误不会回退。每个程序的探测预算为 5 秒，stdout/stderr 各最多保留 64 KiB，进程退出或取消后的管道等待最多额外 1 秒。

在线检查和应用默认读取被替换程序的真实版本与类型，`check --target` 也适用。默认保持类型，缺少对应系统/架构/类型的产物即失败，不回退为 full。新客户端优先读取 `update-manifest-v2.json`（schemaVersion=2，每项明确 `binaryType`）；仅该文件返回 HTTP 404 时读取旧 `update-manifest.json`（schemaVersion=1，仅 full）。格式错误、签名错误及其他 HTTP 错误不会降级。两个清单分别使用同名 `.sig` 签名；发行流程保留原 full 归档名和旧清单，兼容历史更新器。候选程序的版本须与清单精确匹配（允许 v 前缀差异），类型也须匹配所选制品。备份状态的原版本和类型来自被替换程序。发行流程保留 full 原名与 v1 清单，v2 清单包含四类 tar.gz；Windows ZIP 的校验和单独发布。

应用/回滚不会自动重启已运行服务，之后执行对应服务管理命令，例如 `sudo systemctl restart webhook`。Windows 文件替换采用平台专用流程，仍需确认服务重启成功。在线应用、本地应用和回滚共用目标目录下的 `<目标>.update.lock` 与状态目录下的 `.webhook-update.lock`，并发操作直接报错。不同目标应使用不同状态目录。进程异常退出可能残留锁；确认没有更新进程后可删除报错中给出的锁文件。安装脚本也使用同一个目标锁，不写入内置更新器的状态目录。

Admin 只提供认证后的状态和检查，不提供安装接口。`update-enabled: false` 禁用 Admin 检查，并不禁用独立 CLI 子命令。

### 本地构建版本

```sh
make build VERSION=0.2.0
make build-dev VERSION=0.2.0
make build-dev VERSION=0.2.0 BUILD_ID=t20261123153001
./build/webhook -version
```

`build-dev` 默认用 UTC 编译时间（精确到秒）生成类似 `0.2.0-dev.t20261123153000` 的版本。同一基础版本下，时间越晚的测试构建排序越高，同秒连续构建时可显式指定更大的、同格式的 `BUILD_ID`。正式版 `0.2.0` 排在该系列测试版之后。如果已经安装了正式版 `0.2.0`，想让检查提示更新，可以使用下一版本的测试构建，例如 `make build-dev VERSION=0.2.1`。SemVer 的 `+时间` 构建元数据不参与排序。直接用 Go 构建也可以注入版本，例如 `go build -ldflags '-X main.version=0.2.0' ./cmd/webhook`。

### 纯 webhook 源码构建

```sh
make build TYPE=webhook VERSION=1.0.0-dev
./build/types/webhook/webhook -build-info
# 也可直接构建；根入口同样支持 -tags webhook。
go build -tags webhook -o build/types/webhook/webhook ./cmd/webhook
make test TYPE=webhook
make vet TYPE=webhook
```

默认 `make build` 和不带标签的 Go 构建继续生成 full，默认输出路径保持 `build/webhook`。纯 webhook 输出到 `build/types/webhook/webhook`（Windows 自动补 `.exe`），实际排除组网运行包、WebSocket 传输、TCP/UDP 转发和临时文件分享实现；保留本地 Hook、Admin、CLI、状态、系统服务管理及更新。它仍携带独立配置解析包，用于检查迁移的目标配置，不装配组网运行实例。

纯 webhook 不注册 `-network-config`；总配置和本地 Hook 管理命令拒绝 `network` / `network-config` 字段，`agent` 命令和组网模板明确报错。帮助、模板目录及嵌入的参考配置随构建裁剪，Admin 不注册节点管理接口，组网传输和分享路径返回 404。`config init` 仅支持 global，模板保留 global、hook、hooks、context、admin、tls。现有 full 的配置、路由和组网能力保持兼容。

`make release` 默认仍只打包 full；可指定 TYPE，或用 `make release-all` 打包四类。发行矩阵已实现，macOS 原生制品升级/切换/回滚验收见下文。macOS 的运行验证与 Linux/Windows 交叉编译分别记录，不将交叉编译称为目标平台实机验收。

### hub 源码构建

```sh
make build TYPE=hub VERSION=1.0.0-dev
./build/types/hub/webhook -build-info
make test TYPE=hub
make vet TYPE=hub
./build/types/hub/webhook config init --dir ./hub-config
```

hub 构建只装配 Hub，必须提供纯 hub 的内联 `network` 或独立 `-network-config` 配置。它实际排除本地 Hook 加载、监视、命令执行、Hook CLI、本机 Hook 刷新及 Hook Admin 存储与写入实现；不携带临时 agent/分享命令或原本的 Hook 管理前端。保留 Hub 的节点认证、路由、授权转发和分享入口，以及公共状态、更新、TLS、访问控制和服务管理。独立 Hook/组网解析仍用于跨类型迁移的目标配置静态校验，不装配本地业务执行。

本构建不注册本地 Hook、执行参数及 `runtime-dir`，总配置出现这些字段即拒绝，包括空列表或 false；`hooks`、`agent` 命令及 agent/both/hook/context 模板均拒绝。模板目录提供 global、hub、network-hub、admin、tls；`config init` 默认且仅支持 hub，不生成 Hook 文件。启动前须填写节点凭据与公开路由。Hub Admin 使用独立页面，只提供登录、状态、节点清单和更新检查，不提供本地 Hook 读取或写入 API。Admin 默认关闭，启用仍须配置独立密钥。

hub 的受管 systemd 启动参数不追加本地 Hook 控制用的 `-runtime-dir`；服务管理策略在临时目录及模拟后端验证，未完成真实 Linux/systemd 验收。发行流程已支持四类；macOS 原生制品升级、切换与回滚已通过专项验收，其他平台实机另行记录。

### agent 源码构建

```sh
make build TYPE=agent VERSION=1.0.0-dev
./build/types/agent/webhook -build-info
make test TYPE=agent
make vet TYPE=agent
./build/types/agent/webhook config init --dir ./agent-config
```

专用 agent 必须使用纯 agent 组网配置，主动连接 Hub 执行本地预配置 Hook。省略 `with_webhook` 时默认为 true，省略 `webhook_only_via_hub` 时跟随 `with_webhook`；full 的历史默认值保持不变。专用 agent 的业务 Hook 仅通过 Hub 进入，不接受 `webhook_only_via_hub: false` 与本地业务监听组合；这种组合部署继续使用 full。启动前填写 Hub 地址、节点凭据，并配置本地 Hook。

本构建实际排除 Hub 服务端、节点管理路由、级联 Hub 装配，以及 HTTP Admin 认证、API 和前端。业务监听与 Admin 参数、配置均明确拒绝，包括 false；仅提供 global、agent、network-agent、hook、hooks、context 模板，初始化默认且仅支持 agent。Hook CLI、命令限制、有界退出、文件监视及私有 `runtime-dir` 控制端点继续可用，管理操作不增加公网 HTTP 入口。CA、WSS 和显式 `allow_insecure_ws` 仍在组网配置中设置；不通过本机 HTTPS 监听参数控制上游连接。

普通 TCP/UDP 转发及临时分享仍须显式配置或调用 `agent` CLI，沿用既有授权和容量限制。纯转发用途可设置 `with_webhook: false`；此时不得配置 Hook 来源、执行、热加载或私有 Hook 控制字段，不能以空值或 false 静默忽略。四种真实构建已可从源码生成；发行矩阵已实现，macOS 原生制品升级、切换与回滚已通过专项验收。

### 四类型发行归档

本地打包需要 Go 和 Python 3，不调用系统安装或发布操作：

```sh
# 默认 full，保留原有归档名和解包目录。
make release VERSION=1.0.0 OS=linux ARCHS=amd64
# 单个裁剪构建或四类一起打包。
make release TYPE=hub VERSION=1.0.0 OS=linux ARCHS=amd64
make release-all VERSION=1.0.0 OS=darwin ARCHS=arm64
make release-windows RELEASE_TYPES="full webhook hub agent" VERSION=1.0.0 ARCHS=amd64
```

输出默认在 `build/`，可用 `RELEASE_DIR` 指定其他构建目录。归档中的程序名保持 `webhook`（Windows 为 `webhook.exe`），根目录与归档同名：

| 类型 | Linux amd64 归档示例 |
| --- | --- |
| full | `webhook-linux-amd64.tar.gz` |
| webhook | `webhook-webhook-linux-amd64.tar.gz` |
| hub | `webhook-hub-linux-amd64.tar.gz` |
| agent | `webhook-agent-linux-amd64.tar.gz` |

CI 与 Make 共用 `scripts/release.py`。CI 保留原有 15 个系统/架构组合：darwin amd64/arm64，freebsd 与 openbsd 386/amd64/arm64，linux 386/amd64/arm/arm64，windows 386/amd64/arm64；每个组合生成四类，共 60 个 tar.gz，Windows 另有 12 个同名 ZIP。构建固定 CGO_ENABLED=0，arm 默认 GOARM=6。原生制品在打包前执行 `-build-info` 校验；交叉制品仅检查 Go 构建信息，不宣称目标平台运行通过。

发布前必须完整收齐矩阵，缺失、空归档或异常名称均拒绝生成清单。`update-manifest.json` 继续使用 schemaVersion=1，仅含 15 个 full tar.gz；`update-manifest-v2.json` 使用 schemaVersion=2，含 60 个带 binaryType 的 tar.gz。两份清单分别签名，`checksums.txt` 覆盖归档、Windows ZIP、安装脚本和两份清单及签名。安装器与更新器的既有类型选择、成员路径和签名协议保持不变。

已有 Release 不会被本地打包命令修改；只有 tag 发行流程才上传制品。2026-12-02 已复核 [v1.0.0-rc.1](https://github.com/xtulnx/webhook/releases/tag/v1.0.0-rc.1)：80 个资产包含完整四类型矩阵，清单提交为 `e3f8992`。四类 darwin-arm64 归档下载后 SHA256 与实际程序身份均通过，v1/v2 清单分别含 15/60 项。[发行 CI](https://github.com/xtulnx/webhook/actions/runs/46798689053) 已成功。

该 rc.1 的两份 `.sig` 仅含换行，四类已发布程序的 `update check --version v1.0.0-rc.1 --json` 均返回 `verified: false`。归档哈希一致不代表签名受信；默认在线 apply 仍会拒绝未配置签名公钥的构建。正式受信更新须配置签名并发布新 tag，见[发布和签名](Development.md#发布和签名)。rc.1 为预发布，不参与默认 latest；显式指定版本用于检查或安装。

### 显式切换构建类型

以下协议已接入更新器，四种源码构建已可生成；目标 Release 须包含所选类型，macOS 原生制品已完成下述切换与回滚验收。

```sh
webhook update check --target /usr/local/bin/webhook --type hub
webhook update apply --target /usr/local/bin/webhook --type hub --force-type-change \
  --migration-config /etc/webhook/hub.yaml --working-directory /var/lib/webhook \
  --service-args ./hub-argv.json \
  --state-dir /var/lib/webhook/update
```

本地 `--file` 和新程序的 `--self --target` 使用相同类型参数。同版本可显式切换类型，强制参数不会跳过签名、哈希、身份或迁移配置检查。必须提供重启后实际使用的总配置和工作目录：检查配置字段类型、组网角色/凭据和 Hook 来源，hub 拒绝本地 Hook 来源，webhook 拒绝组网配置，agent 拒绝 Hub/both 配置。此检查不执行命令，也不保证业务健康。

跨类型切换还必须通过 `--service-args` 提供重启后实际服务启动参数的 JSON 字符串数组文件（不含可执行文件），例如 `hub-argv.json` 内容为 `["-c", "/etc/webhook/hub.yaml", "-shutdown-timeout", "30s"]`。该文件最多 64 KiB，必须且只能指定一次总配置路径，并与 `--migration-config` 指向同一文件；相对配置路径按提供的工作目录解析。当前仅接受配置路径和非负的 `shutdown-timeout` 覆盖项，其他参数须先移入总配置再切换，避免未经核对的 Hook、组网、Admin 等命令行覆盖项改变配置含义。此检查基于操作者提供的实际 argv，不自动发现外部服务管理器配置，也不证明所提交参数与外部服务状态一致。

类型变更不会改写配置、工作目录或服务启动参数。更新状态记录前后类型；回滚核验备份的版本、类型和平台后恢复。历史无类型状态按 full 兼容，错误身份不会被恢复。回滚程序不会还原用户另行修改的配置或服务参数，重启前须恢复与原类型匹配的部署配置。

### 原生真实制品验收

```sh
go test -tags releaseintegration ./internal/app -run '^TestRealReleaseUpdates$' -count=1
```

此专项需要 Go 和 Python 3，调用正式打包脚本，从同一源码生成 10.1.0 / 10.1.1 两组本机四类型归档；这些版本号仅用于临时测试，并非已发布版本，也不代表执行过历史发布二进制。所有替换目标、状态、配置和服务 argv 均在临时目录；测试不安装或启动系统服务、不启动 Hook 业务监听，不访问真实 GitHub 或生产配置。

专项使用临时 Ed25519 密钥签名清单，通过仅允许指定路径的离线传输验证 CLI 在线更新；真实归档中的程序负责目标及候选身份查询。覆盖四类常规类型保持更新及回滚、四类新程序 `--self --target` 更新及 CLI 回滚、全部 12 个有向跨类型同版本切换与回滚，并验证缺少强制参数、缺少服务 argv、无效迁移配置时拒绝替换。切换不会改写配置或服务 argv。

另外验证缺失 agent 制品不回退 full，坏签名不回退旧清单，坏归档哈希、真实二进制类型或版本不符均拒绝并保留目标；v2 清单 404 时，真实 full 归档可经 v1 清单升级，agent 不接受该 full 替代。macOS arm64 本机专项已通过；2026-12-02 已观察到上述发行 CI 的四个测试任务成功，流程在 Linux/macOS/Windows stable 原生运行该专项。这补齐目标平台原生测试证据，仍不代表真实 Linux/systemd 或 Windows 系统服务安装、启停与部署验收。签名专项使用临时测试密钥，与 rc.1 的未签名发布状态分别记录。

### 从本地二进制更新

```sh
/usr/local/bin/webhook update check --file ./build/webhook
/usr/local/bin/webhook update apply --file ./build/webhook --state-dir /var/lib/webhook/update
./build/webhook update apply --self --target /usr/local/bin/webhook --state-dir /var/lib/webhook/update
/usr/local/bin/webhook update rollback --state-dir /var/lib/webhook/update
```

本地检查和安装全程使用本机文件。只传入自己构建或已验证来源的二进制，因为命令会执行它的身份查询参数。检查按 SemVer 报告是否有更高版本，显式安装也允许同版本重装或降级，默认要求确认。本地检查和安装均比较目标与候选的实际构建类型，默认保持目标类型；`check --type` 可以预览其他类型。应用时跨类型必须同时指定 `--type` 与 `--force-type-change`，`--yes` 只跳过交互。`--file` 接收解包后的二进制路径。`--self` 从新二进制启动，必须指定已安装程序的路径。两种安装方式共用备份和回滚流程，完成后重启服务。在 Windows 上，若安装目标正在被服务占用，先停止服务，再从新二进制运行 `--self`。

## 排错表

| 表现 | 检查方式 |
| --- | --- |
| 启动找不到 hooks | 分清总配置对象与 Hook 数组；检查工作目录和绝对路径；临时启用 verbose |
| `/status` 是 degraded | 在认证后的 `/admin/api/status` 检查 Hook 数量和加载错误数，或查看服务日志。加载失败时会保留旧配置。已启用 Hub 的进程不因无本地 Hook 而降级，但 Hook 加载错误仍会降级；此状态不代表 Agent 在线或业务健康。 |
| HTTP 200 但没执行 | 规则不匹配默认 200，显式改成 403；查看规则日志 |
| HTTP 500 | 同步命令退出、超时、签名/规则错误；用本机受控请求复现，谨慎启用输出回传 |
| HTTP 503 | 当前 Hook 并发已满，或 Hub 没有可用路由节点；查看对应层日志 |
| HTTP 413 | 应用 max-body-size 或前置代理 body 限制；max-multipart-mem 不是上传上限 |
| 命令找不到/权限拒绝 | execute-command 只填路径；检查可执行位、shebang、PATH、工作目录、服务用户 |
| 上传文件消失 | 文件只在命令生命周期存在；避免交给脱离父命令的后台进程 |
| Admin 无法登录 | Base32 密钥、六位码、两端时间、JWT secret、路径和代理 cookie 设置 |
| Admin 保存失败 | 模板只读、文件未加载、权限不足、重复 Hook ID、schema 错误 |
| IP 限制错误 | trusted-proxies 只列真实代理；检查反代覆盖头与 XFF 链 |
| 修改配置没生效 | 仅 Hook 定义支持重载；总配置、网络路由、证书、密钥需重启 |
| 组网路由失败 | 按 TLS → 节点令牌 → 服务/hook 清单 → Hub 路由 → 最终规则顺序排查 |
| 更新被拒绝 | 确认版本归档存在、目标/状态目录权限、签名公钥与清单匹配 |
