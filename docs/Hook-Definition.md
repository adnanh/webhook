# Hook 字段参考

Hook 配置的顶层必须是数组；JSON 和 YAML 描述相同结构。通常每项至少配置 `id` 和 `execute-command`，ID 应在全部已加载文件中唯一。基础示例见 [examples/basic/hooks.yaml](../examples/basic/hooks.yaml)。

## 标识和执行

| 字段 | 类型 / 默认 | 说明 |
| --- | --- | --- |
| `id` | string | URL 中的 Hook ID，如 `/hooks/deploy` |
| `execute-command` | string | 可执行文件路径或 PATH 中的命令名，不包含参数 |
| `command-working-directory` | string / 当前进程目录 | 子进程工作目录，也影响相对命令路径和参数临时文件位置 |
| `command-user` | string / 继承全局 | Unix 命令运行用户名或 UID；数字 UID 也须对应已有系统账号 |
| `command-group` | string / 继承全局 | Unix 命令运行组名或 GID；双方均未设时使用目标用户主组，未指定用户时继承服务组 |
| `command-inherit-environment` | bool / 继承全局（默认 true） | false 时不继承服务环境，只传入运行用户信息及显式映射的变量 |
| `command-timeout` | string / 继承全局 | Go duration，如 `30s`、`2m`；`"0"` 禁用继承的超时；不能为负 |
| `max-concurrency` | integer / 继承全局 | **每个 Hook ID** 的同时执行上限；`0` 禁用；不能为负 |
| `pass-arguments-to-command` | array | 按数组顺序传入命令参数，每项见[取值参考](Referencing-Request-Values.md) |
| `pass-environment-to-command` | array | 传入环境变量，可通过 `envname` 指定名字 |
| `pass-file-to-command` | array | 把取出的值写入临时文件，路径经环境变量传入；支持 `base64decode` |
| `parse-parameters-as-json` | array | 把 JSON 字符串参数解码后再次用于规则或取值；通常是 payload/header/url 中的字段 |
| `keep-file-environment` | bool / false | 把 multipart 上传暴露为 `HOOK_FILE_<大写字段名>` 与 `HOOK_FILENAME_<大写字段名>` |

服务通过 `exec.Command` 执行命令，不自动启动 shell，不解释管道、重定向或变量替换。使用脚本时需要正确 shebang 和执行权限，或者显式指定解释器及脚本参数。缺失参数的提取错误可能只记录日志并继续执行；脚本仍须自行检查必需参数。

## 执行用户（Unix）

总配置和单个 Hook 都支持 `command-user`、`command-group`，也可通过服务参数 `-command-user`、`-command-group` 设置全局默认值。两个字段分别继承：Hook 的非空值覆盖全局同名字段，省略或空字符串继承；都未配置时保持现有服务身份。数字 ID 在 Hook 中应写成字符串。

总配置 `webhook.yaml`：

```yaml
hooks: [./hooks.yaml]
command-user: webhook
# command-group: webhook  # 可选；设置后也会被单 Hook 继承。
```

Hook 文件 `hooks.yaml`：

```yaml
- id: default-task
  execute-command: /srv/scripts/default.sh  # 使用全局 webhook 用户及其主组。
- id: deploy
  execute-command: /srv/scripts/deploy.sh
  command-user: deploy
  command-group: www-data
```

只切换命令子进程的身份，不修改服务进程身份。切换到不同 UID/GID 要求服务以 root 运行；普通用户只能显式选择当前有效 UID/GID，并保留当前附加组。root 为指定用户执行命令时，会使用该用户的系统附加组，清除服务原有附加组。只指定组时仍使用服务用户及其附加组。未知账号、无权限切换或输入文件归属设置失败时拒绝执行，不回退到服务身份。

指定用户后，命令的 `HOME`、`USER`、`LOGNAME` 默认改为目标账号信息，其他环境和 PATH 默认仍继承服务；设置 `command-inherit-environment: false` 可关闭继承；`pass-environment-to-command` 可以显式覆盖这些值。不会启动登录 shell，也不会自动切换到用户主目录。可执行文件、工作目录及所有父目录必须允许目标用户访问。参数临时文件和 multipart 上传副本保留私有权限，并交给目标身份读取；不会改变业务目录或原始上传文件的归属。

`setuid`/`setgid` 与 systemd `User=` 改变的是整个服务身份；降权后不能再切换到其他用户。Windows 不支持 `command-user`/`command-group`，非空设置会报错。纯 Hub 构建及未启用本地 Hook 的 Agent 不接受这两个总配置字段。

`hooks validate` 校验字段格式与平台支持，不查询系统账号或验证业务文件权限；实际执行前解析账号并检查切换权限。`hooks test/explain --config webhook.yaml` 会读取全局默认值并显示最终 `commandUser`、`commandGroup`；使用 `--execute` 时应用相同身份规则，使用 `--file` 时不读取服务默认值。

## 命令环境与机密

默认保留现有行为，命令继承服务的全部环境。总配置或单 Hook 可设置 `command-inherit-environment: false`；Hook 显式 true/false 覆盖全局，省略或 null 继承全局。此选项只影响命令子进程，模板仍可读取服务环境，也不会修改服务环境或影响其他并发 Hook。

关闭继承后，仍传入指定运行用户的 `HOME`、`USER`、`LOGNAME`（配置了 `command-user` 时），以及 `pass-environment-to-command`、`pass-file-to-command`、`keep-file-environment` 生成的变量。Windows 的 Go 进程启动实现还可能补入必需的 `SYSTEMROOT`。不会自动保留 PATH、代理、HOME 或云凭证；脚本需要的变量须显式提供。命令本身仍按服务的 PATH 查找，脚本内部调用的工具使用子进程的环境（解释器也可能自行设置默认值），建议给出绝对命令路径和受控 PATH。

总配置示例（可选）：

```yaml
hooks: [/etc/webhook/hooks.yaml]
command-inherit-environment: false
```

Hook 示例：

```yaml
- id: deploy
  execute-command: /srv/scripts/deploy.sh
  pass-environment-to-command:
    - source: string
      name: /usr/local/bin:/usr/bin:/bin
      envname: PATH
  # 按业务继续配置 trigger-rule；外部存放密钥见 Templates.md。
```

命令启动日志只记录参数数量和显式环境变量名，不记录其值。脚本 stdout/stderr 仍按现有行为记录并可回传；脚本和依赖应避免打印机密或启用 shell 调试输出。环境过滤不限制文件读取，也不阻止同 UID 或 root 脚本通过其他途径访问服务机密，应配合运行用户及文件权限。

`hooks test/explain --config webhook.yaml` 使用该总配置的继承设置；`--file` 使用默认 true，均允许 Hook 覆盖。密钥可以继续内联，也可按[外部存放机密](Templates.md#可选外部存放机密)使用环境文件、密钥文件或 systemd 凭据，不强制迁移。

## HTTP 输入、规则与响应

| 字段 | 类型 / 默认 | 说明 |
| --- | --- | --- |
| `http-methods` | string array / 继承全局 | 如 `[POST]`；Hook 非空设置优先于全局；双方均未设时允许所有方法 |
| `incoming-payload-content-type` | string / 请求 Content-Type | 强制按该类型解析；适用于上游 Content-Type 错误时 |
| `trigger-rule` | object / 无 | [组合触发规则](Hook-Rules.md)；缺省即无规则限制 |
| `trigger-signature-soft-failures` | bool / false | 将签名错误作为普通不匹配，允许 OR 中继续尝试其他签名规则 |
| `trigger-rule-mismatch-http-response-code` | integer / 200 | 规则不匹配的状态码；建议外部接口显式设为 403 |
| `response-message` | string / 空 | 异步执行被接受后立即返回的文本 |
| `response-headers` | array | `[{name: Content-Type, value: application/json}]`；覆盖同名全局响应头 |
| `success-http-response-code` | integer / 200 | 接受异步任务或同步执行成功时返回；常用异步 202；不认识的状态码回退 200 |
| `include-command-output-in-response` | bool / false | 同步等待命令，响应包含 stdout 与 stderr 的合并结果 |
| `include-command-output-in-response-on-error` | bool / false | 同步执行出错时也返回已捕获输出；需要同时开启上一项 |

## 同步、异步和错误

默认**异步**：先获取并发名额，启动后台任务，立即响应 `response-message`。HTTP 成功只代表已接受任务；后续命令失败只能从日志判断。它不是持久化任务队列，进程退出后不保证继续执行，也不自动重试。正常终止信号会在 `shutdown-timeout` 宽限期内等待已接受任务；超时后取消，详见[退出流程](Operations.md#systemd-常驻)。

同步模式等待命令结束，成功默认 200，失败或超时通常 500。同步请求取消时会取消其命令上下文；异步命令使用独立上下文，可通过 `command-timeout` 限时。Unix 命令在独立进程组中启动，超时或上下文取消会向整个命令进程组发送 SIGKILL；Windows 命令先加入私有 Job 再执行，超时或取消会终止 Job 内的命令及其后代，执行结束后清理仍留在 Job 内的后台进程。Unix 主动调用 setsid/setpgid 脱离进程组的子进程，以及通过外部服务代为创建的进程，不在此边界内，不保证终止任意整棵进程树。命令退出或取消后，若派生进程仍持有 stdout/stderr 管道，最多等待 1 秒后关闭管道；管道未正常结束会报告执行失败，避免无限等待输出。

参数、环境变量或文件映射失败（包括文件 Base64 无效、临时文件准备失败）时，不启动业务命令，并清理已准备的临时文件。同步请求返回 500；异步请求可能已返回接受响应，准备失败仍记录在日志中。这改变了旧版部分映射错误只记日志后继续执行的行为；需要空值时应明确提供空值，不能依赖缺失字段自动补空。

命令 stdout/stderr 合并输出默认最多保留 1 MiB，由服务级 `command-output-limit` 调整，0 恢复旧版不限行为。超出后继续读取并丢弃多余输出，不中断命令，日志和同步响应末尾附加 `[webhook: command output truncated]`；命令退出码仍决定成功或失败，提示文字不计入字节上限。本地 `hooks test --execute` 同样默认最多保留 1 MiB；使用 `--config` 时读取并校验其中的 `command-output-limit`，不改变服务配置。此限制不约束业务脚本自行写入的文件或请求调试日志。

并发限制在同步/异步两种模式都生效，达到上限立即返回 **503**，不排队。`max-concurrency` 限制按 Hook ID 计算；可另外设置服务级 `max-total-concurrency` 限制所有 Hook 的总执行并发，默认 0 不限制。两种限制同时生效，单 Hook 设置 0 不会绕过服务总量限制。同步与异步执行均占用总名额直到执行结束，准备失败也释放名额。运行中改变上限会创建新的限制器，不能视为跨配置变化的严格全局调度。

| 情况 | 通常状态 / 行为 |
| --- | --- |
| Hook 不存在 | 404 |
| HTTP 方法不允许 | 405 |
| 服务级 IP 拒绝 | 403 |
| 请求体超过上限 | 413 |
| 普通规则不匹配 | 默认 200，可配置 403；响应 `Hook rules were not satisfied.` |
| 签名校验或规则求值发生错误 | 默认 500；软失败模式可转为普通不匹配 |
| 同步命令失败/超时 | 500 |
| 并发已满 | 503 |
| 异步接受成功 | 默认 200，可配置 202 |

执行限制演示见 [examples/execution/hooks.yaml](../examples/execution/hooks.yaml)。
