# 完整命令参数

以 `webhook -h` 查看当前平台实际支持项。下面的服务参数也可写成 YAML 总配置同名键；`-c` 是预处理的配置入口，不出现在标准 flag 帮助中。

## 配置、监听与运行

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-c` / `-config` / `--config` | 空 | YAML 总配置路径 |
| `-hooks` | 无输入时尝试 hooks.json | Hook 文件，可重复；JSON/YAML |
| `-hooks-dir` | 空 | Hook 目录，可重复；只扫描直接子文件并始终监听 |
| `-runtime-dir` | 空 | 可选私有运行目录，用于 CLI 发现实例及主动刷新回执 |
| `-hotreload` | false | 监听显式 hooks 文件变化 |
| `-strict-hook-validation` | false | Hook 文件复用 CLI 严格解析，拒绝未知字段/重复键；任一来源加载失败拒绝启动；默认保留兼容模式 |
| `-template` | false | 按 Go 模板渲染 Hook 文件 |
| `-ip` | 0.0.0.0 | 监听 IP |
| `-port` | 9000 | 监听端口 |
| `-socket` | 空 | Unix socket 或 Windows named pipe；优先于 IP/port |
| `-urlprefix` | hooks | Hook URL 前缀 |
| `-status-path` | status | 状态接口路径，仅 GET/HEAD，公开 JSON 只含 `status` |
| `-nopanic` | false | 无法加载 hooks 时允许非 verbose 服务继续运行 |
| `-pidfile` | 空 | 写 PID 文件 |
| `-setuid` / `-setgid` | 0 | Unix 打开监听端口后降权，需同时设置，不可配 socket；Windows 不支持 |
| `-build-info` | false | 输出 schemaVersion=1 的构建身份 JSON 后退出；当前类型为 full；与 version/list-cipher-suites 互斥 |
| `-version` | false | 输出版本后退出 |

## HTTP、安全与执行

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-http-methods` | 空（全部） | 逗号分隔默认方法，如 POST,PUT；Hook 非空配置可覆盖 |
| `-header` | 空 | 响应头，格式 `Name=Value`，可重复 |
| `-shutdown-timeout` | 30s | 退出时等待 HTTP 请求和在途 Hook 的宽限期；0 不等待，负数无效；超时取消后最多另留 2 秒清理 |
| `-command-inherit-environment` | true | 命令是否继承服务环境；单 Hook 同名字段可覆盖。false 时只传入运行用户信息和显式映射变量，详见[环境与机密](Hook-Definition.md#命令环境与机密) |
| `-command-timeout` | 空（不限） | 默认命令超时，Go duration；0 禁用 |
| `-command-user` | 空（继承服务身份） | Unix：默认命令用户名或 UID，Hook 同名字段可覆盖；只改变命令子进程，切换到不同身份需 root |
| `-command-group` | 空 | Unix：默认命令组名或 GID，Hook 同名字段可覆盖；未设时使用目标用户主组或服务组 |
| `-max-concurrency` | 0 | 每个 Hook 默认并发上限，0 不限 |
| `-max-total-concurrency` | 0 | 服务所有 Hook 的总执行并发上限；0 不限；满额返回 503，不排队 |
| `-command-output-limit` | 1048576 | 每次命令最多保留的 stdout/stderr 合并字节数（1 MiB）；0 不限，不能负数；超出后继续执行并丢弃多余输出，附加截断提示 |
| `-max-body-size` | 10485760 | Hook 请求体上限字节（10 MiB）；0 不限；不能负数 |
| `-read-body-timeout` | 30s | 普通 HTTP 请求体读取期限；0 不限；不能负数；不限制命令执行时间 |
| `-max-multipart-mem` | 1048576 | multipart 内存阈值（1 MiB），超过可落盘 |
| `-real-ip-header` | 空 | 真实 IP 头，例如 X-Real-IP / X-Forwarded-For |
| `-trusted-proxies` | 空 | 信任的代理 IP/CIDR，逗号分隔；只信任这些对端发来的真实 IP 头 |
| `-access-whitelist` | 空 | 普通 HTTP 接口来源白名单，IP/CIDR 逗号分隔 |
| `-access-blacklist` | 空 | 普通 HTTP 接口来源黑名单，与白名单互斥 |
| `-secure` | false | 开启原生 HTTPS |
| `-cert` | cert.pem | HTTPS PEM 证书路径 |
| `-key` | key.pem | HTTPS PEM 私钥路径 |
| `-tls-min-version` | 1.2 | 最低 TLS，允许 1.0/1.1/1.2/1.3；生产建议至少 1.2 |
| `-cipher-suites` | 空（Go 默认） | 逗号分隔 TLS cipher 名称；不用于配置 TLS 1.3 套件 |
| `-list-cipher-suites` | false | 列出支持的 TLS 套件后退出，可配 tls-min-version |

黑白名单保护普通 Hook、Hub 的 Hook 路由、状态和 Admin。组网控制及数据端点使用 Agent 认证，下载入口使用分享凭证，详见[组网指南](Network.md)。`max-body-size` 限制 Hook 请求体。`read-body-timeout` 默认 30s，限制普通 HTTP 请求体的读取期限；0 取消限制，负数无效，不限制命令执行时间。文件分享使用独立上传期限。

## 日志与追踪

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-verbose` | false | 打印运行日志 |
| `-debug` | false | 开发调试输出，同时启用 verbose；正文预览各最多 4 KiB，凭据头脱敏，Admin 正文省略；其它业务正文仍可能含敏感数据 |
| `-logfile` | 空 | 追加日志到文件，同时启用 verbose |
| `-x-request-id` | false | 采用传入 X-Request-Id 作为请求 ID |
| `-x-request-id-limit` | 0（不限） | 截断传入请求 ID 的长度 |

## Admin、更新与组网

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-admin` | false | 开启管理界面/API |
| `-admin-path` | admin | 管理路径前缀 |
| `-admin-totp-secret` | 空 | Base32 TOTP 密钥，启用 Admin 时必填 |
| `-admin-jwt-secret` | 空 | 会话 HMAC 密钥，启用 Admin 时必填 |
| `-admin-login-limit` | 10 | 每个来源 IP 每分钟最多登录尝试数；0 不限，负数无效；满额返回 429 |
| `-admin-cookie-secure` | false | 显式强制 Admin Cookie 使用 Secure，适用于反向代理终止 HTTPS；原生 HTTPS 始终使用 Secure |
| `-admin-session-ttl` | 12h | 会话有效期，须大于 0 |
| `-update-enabled` | true | 允许 Admin 更新检查 |
| `-update-repository` | xtulnx/webhook | Admin 更新来源仓库 |
| `-update-state-dir` | 空 | 预留配置项，当前 Admin 不读取该目录，也不影响 CLI 子命令 |
| `-network-config` | 空 | 独立组网 YAML 路径，覆盖总配置的 network 节 |

`network:` 是总配置中的专用嵌套对象，不是可以直接放进 CLI 的字符串参数。字段详见 [Network.md](Network.md)。

## 子命令

子命令使用自己的参数；hooks 的 --config 显式选择磁盘配置，不继承正在运行实例的全部 CLI 参数；update/临时 agent 不读取服务总配置或服务级 `-update-*`。`webhook agent --help`、`webhook update --help` 提供对应帮助。

本地管理与模板：

- `config template list [--json]`：查看分类模板及正确使用入口。
- `config template <名称> [--format yaml|json] [--output 路径]`：生成模板，默认注释 YAML，不覆盖已有文件。
- `config init --dir 目录 [--profile global|hub|agent|both] [--format yaml|json] [--dry-run]`：创建带空 Hook 文件的场景目录。
- `config admin --config 路径 [--listen 127.0.0.1:0] [--working-directory 目录]`：full/webhook 构建临时启动本机配置后台，提供总配置结构化/原文编辑及已有 Hook 编辑；不启动业务服务或执行 Hook，Ctrl+C 退出。
- `hooks list/show/validate/add/update/delete/reload/test/explain`：配置管理与本地测试。
- `service install/uninstall/start/stop/restart/status/enable/disable`：Linux systemd 原生管理，真实环境验收待完成；其他平台尚未实现。

详细参数和生效边界见 [CLI 本地管理](CLI-Management.md)，各子命令 `--help` 是当前版本的准确入口。Hook 的 Go `-template` 渲染与这里的静态“生成参考模板”是不同功能。

| 子命令 | 参数 |
| --- | --- |
| `update check` | `--repository`、`--version`、`--json` |
| `update apply` | `--repository`、`--version`、`--target`、`--state-dir`、`--yes`、`--allow-unsigned` |
| `update check --file 路径` | `--target`、`--json` |
| `update apply --file 路径` | `--target`、`--state-dir`、`--yes` |
| `update apply --self` | `--target`（必填）、`--state-dir`、`--yes` |
| `update rollback` | `--target`、`--state-dir` |
| `agent` | `--server`、`--transport-prefix`、`--id`、`--token`/`--token-env`/`--token-file`、`--ca-file`、`--duration`、`--max-connections`、`--connect`、可重复的 `--share`/`--publish`/`--forward`、`--share-link`、`--share-link-id`、`--share-index`、`--share-upload`、`--share-upload-overwrite`、`--share-upload-max-size`、`--share-upload-timeout`、`--share-upload-basic-auth-file`、`--share-basic-user` 和 `--share-basic-password` 或 `--share-basic-auth-file` |

`--share-link-id` 配合 `--share-link` 使用。省略参数时自动生成链接 ID。显式传入 `--share-link-id ""` 会省略这一段，并独占该节点的公网分享路径。`--share-index` 在各共享目录内提供索引和文件预览。地址格式和使用示例见[HTTPS 文件分享](Network.md#通过-hub-的-https-链接下载)和[同一节点 ID 并行分享](Network.md#同一节点-id-并行分享)。

`--share-upload` 对本次命令的所有 `--share` 开放 HTTP PUT，默认只在共享目录第一层创建新文件；覆盖共享文件须显式增加 `--share-upload-overwrite`。`--share-upload-timeout` 默认 5m，须大于 0 且配合 `--share-upload`；Hub 和反向代理仍可设置更短期限。`--share-upload-max-size` 默认 536870912 字节（512 MiB），0 不限，负数无效；`--share-upload-basic-auth-file` 可独立配置上传凭证，省略时沿用分享认证。覆盖、大小和上传凭证选项须配合 `--share-upload`。用法见[上传到共享文件或目录](Network.md#上传到共享文件或目录)。

临时 Agent 默认 duration=1h、max-connections=8，令牌三选一；正式 YAML Agent 默认 max_connections=64。更新子命令默认仓库为 xtulnx/webhook，apply/rollback 状态目录默认当前工作目录，target 默认当前可执行文件。使用说明和权限约束分别见[运维](Operations.md)、[组网](Network.md)。
