# Hook 配置模板

启动参数 `-template` 或总配置 `template: true` 先把 **Hook 文件**作为 Go `text/template` 渲染，再解析 JSON/YAML。总配置本身不执行模板；目录自动发现只识别 `.json`、`.yaml`、`.yml`，以 `.tmpl` 结尾的模板用 `-hooks` 显式加载。

```sh
# 演示密钥只含十六进制字符，避免 YAML 引号转义问题。
export DEMO_HMAC_SECRET="$(openssl rand -hex 32)"
./build/webhook -hooks examples/signature/hooks.yaml.tmpl -template -ip 127.0.0.1 -verbose
```

```yaml
trigger-rule:
  match:
    type: payload-hmac-sha256
    secret: '{{ getenv "DEMO_HMAC_SECRET" }}'
    parameter: {source: header, name: X-Hub-Signature-256}
```

模板使用标准 Go 语法（条件、循环、变量及内置函数）并额外提供：

| 函数 | 示例 | 说明 |
| --- | --- | --- |
| `getenv` | `{{ getenv "WEBHOOK_SECRET" }}` | 读取环境变量；缺失时空串 |
| `cat` | `{{ cat "/run/secrets/webhook" }}` | 读取文件内容并去掉一个末尾 LF；不存在/读取失败时空串 |
| `credential` | `{{ credential "webhook-secret" }}` | 从 `$CREDENTIALS_DIRECTORY/webhook-secret` 读取；未设目录时读同名环境变量 |

`cat`、`credential` 只去掉一个末尾 LF，不会清理其他空白；密钥文件应按预期写入原始值。空 secret 会使 HMAC 校验失败，应在部署启动前确认环境和文件已注入。

## 转义和密钥

JSON 模板中可用 `js` 进行 JSON 字符串转义：

```json
"secret": "{{ getenv "WEBHOOK_SECRET" | js }}"
```

YAML 与 JSON 的转义方式不同，不能把 JSON 的 `js` 规则直接当作任意 YAML 字符串转义方案。随附 YAML 示例约束密钥为十六进制字符串。复杂任意文本可选择 JSON 模板并验证解析结果。

开启模板时 Admin 可以查看配置，但所有 Hook 写入禁用，避免把渲染后的内容覆盖模板源文件。模板能读取进程环境和本地文件，只加载自己信任的模板。密钥轮换后需触发重载；环境变量若在外部变更，则需重启进程才能获得新环境。

完整示例：[YAML 模板](../examples/config/hooks.yaml.tmpl.example)、[JSON 模板](../examples/config/hooks.json.tmpl.example)。

## 可选：外部存放机密

可以继续在 Hook 中内联配置 secret；外部存放仅是可选的部署方式，用于避免把真实机密放入版本库和普通配置备份。项目不会自动加载 `.env` 文件，总配置也不支持 `${VAR}` 或 Go 模板展开。

**环境文件**：例如由 systemd 在服务启动时加载，文件内容为 `WEBHOOK_HMAC_SECRET=实际密钥`，按服务管理方式限制文件所有者和权限（例如 root 所有、0600），不要提交到 Git：

```ini
[Service]
EnvironmentFile=/etc/webhook/secrets.env
```

总配置显式加载 Hook 模板，并可选择禁止命令继承服务环境：

```yaml
hooks: [/etc/webhook/hooks.yaml.tmpl]
template: true
command-inherit-environment: false
```

在 Hook 模板的签名规则中引用（此 YAML 示例要求密钥仅含十六进制字符）：

```yaml
trigger-rule:
  match:
    type: payload-hmac-sha256
    secret: '{{ getenv "WEBHOOK_HMAC_SECRET" }}'
    parameter: {source: header, name: X-Hub-Signature-256}
```

服务仍可使用该密钥验证请求，命令不会自动收到它。若确需向某个 Hook 提供业务凭证，可在该 Hook 的 `pass-environment-to-command` 中用 `source: string`、`name: '{{ getenv "DEPLOY_TOKEN" }}'`、`envname: DEPLOY_TOKEN` 显式映射；只授权必要变量。未关闭继承时，即使环境文件本身不可读，命令仍会继承其中注入服务环境的全部值。

**独立密钥文件**：启用相同的 Hook 模板设置，把规则中的 secret 改为 `secret: '{{ cat "/etc/webhook/secrets/hmac" }}'`，无需将值导出到环境。文件应只允许服务身份读取；读取函数会去掉一个末尾 LF 换行，建议保存无换行的原始密钥。任意字符的密钥需按前文正确转义，不能直接套用十六进制 YAML 示例。

**systemd 凭据**：也可在服务单元配置 `LoadCredential=hook-hmac:/etc/webhook/secrets/hmac`，Hook 模板使用 `secret: '{{ credential "hook-hmac" }}'`。值从凭据文件读取，不作为普通环境变量注入；若未设置 `CREDENTIALS_DIRECTORY`，此模板函数会回退读取同名环境变量。

环境过滤只控制自动传给命令的值。与服务同 UID 或以 root 运行的脚本仍可能读取密钥文件、凭据或进程信息，应配合不同运行身份与文件权限；服务所需的机密也会保留在进程内存及渲染后的 Hook 配置中。能管理 Hook/模板的人员属于受信任管理员。

Hub/Agent 节点令牌已有 `token_file`，可替代 `token_env`，示例见 [组网模板](../examples/config/webhook.yaml.example)。这与 Hook 模板独立；Admin 等总配置字段仍按各自已有配置方式设置，不会因启用 `template` 自动支持环境引用。

轮换环境文件后需重启服务；直接读取的密钥文件变更后需触发 Hook 重载；systemd 凭据源文件变更通常需重启服务以重新装载凭据。
