# 正式发布验收

[返回中文文档导航](README.md)

本页用于 v1.0.0 的发布收尾。先发布签名候选版，例如 `v1.0.0-rc.2`，验证通过后再发布 `v1.0.0`。示例 tag 必须尚未存在，不覆盖 rc.1 或其他公开版本。发布会向 GitHub 上传资产，正式版会切换 Latest。

## 代码侧检查

rc.2 的发行 CI 在 TestConfigAdminCLI 的退出检查受阻，build/publish 未执行。已用“建立 TCP 预连接但不发送完整 HTTP 请求后 Ctrl+C”复现同样的 5 秒超时；Go 的 Shutdown 对 StateNew 连接的等待会超过临时后台的 5 秒退出预算。修复在退出前清理尚未进入请求处理的连接，并保留活跃请求的正常收尾。回归包含预连接、半截请求头和活跃请求完成，退出预算不变。后续使用新候选 tag v1.0.0-rc.3，不移动已推送的 rc.2。

修复后 macOS 本机全仓 race 通过；退出专项在 full 下重复 20 次、webhook 下重复 10 次均通过，两种构建的 vet 通过。远端 Linux 发行任务仍需在推送新 tag 后确认，不能以本机通过代替远端状态。

- watcher 停止时等待事件 goroutine 退出，重复及并发停止只执行一次清理。
- WebSocket 固定到官方安全修复提交；工具链建议为 Go 1.26.11，保留 Go 1.21 语言兼容检查。
- CI 的独立发布检查覆盖四种构建的 race、符号可达漏洞扫描、前端表单，以及原生 Linux runner 上的 root → nobody 身份切换。
- Release 的 prepare 阶段要求签名配置完整；两份更新清单均签名成功后才允许公开。

漏洞扫描按当前调用路径判断：未被调用的依赖漏洞记录仍可能出现在输出中，不应把“0 条可达漏洞”写成“依赖中没有任何漏洞”。未来引入新的调用或构建类型时须重新扫描。最低 Go 兼容性测试不代表允许用已停止安全维护的工具链构建生产制品。

2026-12-03 macOS arm64 / Go 1.26.11 本机复核通过：full 全仓 race、另外三种类型的全仓测试、四类 vet 和 govulncheck（均为 0 条可达漏洞）、watcher 专项 20 次、真实制品升级回滚、全部演示、发布脚本 15 项测试、安装器本机适用项和前端表单测试，以及 actionlint 工作流检查。安装器 3 项 Windows 专项在本机跳过。Go 1.21.13 编译检查通过；其二进制在当前 macOS 上因 dyld 的 `missing LC_UUID` 限制不能直接运行，实际最低版本测试仍以 Linux CI 为准。此次没有执行远端 CI、真实 root 身份切换或 systemd 部署，也没有创建或推送发布 tag。

## Linux 实机结果复核（2026-12-04）

**最新结论：Linux arm64 的 systemd 二进制验收通过。** 用户运行 test-all.sh 并显式跳过身份专项，结果目录为 `results/run-20261204-181115-6EvrUX`，保留的 VM 测试目录为 `/opt/webhook-release-test.ZUkQyn`。程序身份为 full / linux / arm64 / 1.0.0-dev，使用专用 webhook-release-test 账号。

- 安装预览、安装后默认不启动/不启用、启动及 HTTP 就绪、enable/disable 和 restart 通过。
- drain 停止等待 3 秒，日志顺序与完成标记断言通过，确认宽限期内在途任务完成。
- expire 停止等待 10 秒，命令 PID/PGID 为 8046/8046；应用超时取消、未完成文件断言与命令进程组消失检查通过。
- 卸载移除单元并保留配置通过。

本轮没有 Go 和项目源码，root → nobody 身份专项为明确 SKIP，不能算通过；应由 CI 另行执行。该开发构建未提供精确源码 SHA，也不是签名候选版；跨平台 CI 和受信发布验收仍须分别完成。

以下保留前两批日志的历史复核，当前状态以上述最新结果为准。

用户在干净 Linux VM 上提供的结果确认：dry-run、安装、启动、HTTP `/status`、enable/disable、restart、stop/status 和卸载均成功。单元包含 `User=nobody`、`KillMode=mixed`、10 秒应用宽限期和 15 秒 systemd 停止预算。卸载输出 `configurationPreserved: true`。测试程序报告 `1.0.0-dev`，尚无精确提交 SHA、签名候选版身份或 root 身份切换专项结果，不能替代对应发布制品的验收。

附件同时显示启动后第一次 curl 连接被拒绝；[systemd 的 Type=simple](https://www.freedesktop.org/software/systemd/man/latest/systemd.service.html) 在应用初始化完成前就可能报告 active，所以以下命令已补 HTTP 就绪等待。此现象本身不能判定服务启动失败。

在途退出仍待补验：日志中的 drain 于 15:39:23 完成，stop 于 15:39:26 才发生；另一组 drain 也在 stop 前结束，因此尚未证明 stop 等待了正在执行的任务。日志未出现 `/hooks/expire` 请求、宽限期耗尽或取消命令，超时终止也未验收。以下命令已补充清除旧标记、确认任务尚未结束、记录停止用时及本轮日志；不要把旧标记或历史日志当作本次通过证据。

同日第二批完整日志补齐了超时取消证据：17:49:47 expire 匹配并开始执行，17:49:52 请求停止，17:50:02 应用记录 `shutdown grace expired; cancelling commands`，命令报告 `signal: killed` 后服务 `Deactivated successfully`。这确认了 10 秒应用宽限期及其后的命令取消、服务正常退出，未等到 15 秒 systemd 最终停止预算。附件未提供进程组存活检查和 must-not-finish 文件断言，子进程无残留仍缺独立证据。

第二批中的 drain 请求仍因重启后 curl 连接被拒绝而未成功进入服务，不能验证在途任务在宽限期内完成。开头的 `uid=65534(nobody)` 只说明 nobody 账号存在，不是 root → nobody 命令执行专项的 PASS；该专项仍待补验。

`Special user nobody configured` 是测试账号选择导致的 systemd 告警；下面的常驻服务示例改用专用的 `webhook-release-test` 账号。root → nobody 的短时身份切换专项继续使用 nobody，它不作为 systemd 常驻账号。

## 需要仓库管理员完成：签名配置

2026-12-04 用户已确认以下两项在 GitHub 配置完成。本次无需重新生成或轮换密钥；工作流将校验格式、公私钥匹配与签名，候选制品仍需检查 `verified: true`。下文保留首次配置及维护时的操作说明。

原因：需要管理 GitHub Actions 的 repository secret 和 variable；这些不是项目代码中的设置。

先检查是否已配置过签名密钥。如果已有受信版本，沿用同一对密钥；不要为了本次发布随意轮换，否则旧程序不会自动信任新公钥。首次配置时，在自己的可信终端执行：

```sh
openssl version
sh scripts/generate-update-key.sh
```

需要支持 Ed25519 的 OpenSSL 3 或更新版本。脚本只在临时目录生成文件，退出时删除；终端输出包含完整私钥。请将私钥保存在自己的密钥管理工具中，不要将输出发到聊天、CI 日志或提交仓库。

打开 [Actions Secrets](https://github.com/xtulnx/webhook/settings/secrets/actions)：

1. **Secrets → New repository secret**，名称 `UPDATE_SIGNING_PRIVATE_KEY`。值粘贴完整私钥 PEM，包括 `-----BEGIN PRIVATE KEY-----` 和 `-----END PRIVATE KEY-----`。
2. **Variables → New repository variable**，名称 `UPDATE_MANIFEST_PUBLIC_KEY`。值粘贴脚本输出的单行 Base64 公钥；它解码后必须是 32 字节，不是 PEM 公钥，也不是私钥。
3. 公钥值应由这份私钥导出；不要只填写其中一项。不要将私钥保存成 variable。

通过标准：新候选版 Release 全流程成功；签名不是空白占位；从新发行程序执行更新检查得到 `verified: true`。仅确认两个设置项存在还不算完成签名验收。

## 需要发布者完成：候选版与跨平台 CI

先整理发版范围。只提交本次修复和明确要发行的内容，不使用 `git add .` 纳入本机配置、部署目录或真实密钥。确认这批修复已提交并推送到仓库，等待该提交的 build 工作流成功，尤其检查新的独立发布检查任务。

在已经包含这批修复的提交上，确认候选 tag 未被使用后执行：

```sh
git rev-parse HEAD
git tag v1.0.0-rc.2
git push origin v1.0.0-rc.2
```

以上命令会触发真正的 GitHub 预发布；只在签名配置已完成后执行。若 tag 已存在，选择新的候选版本号，不移动或删除已有 tag。也可以手动运行 release 工作流，但输入必须是已推送的 tag；它不会帮你创建 tag。

在 [GitHub Actions](https://github.com/xtulnx/webhook/actions) 检查：

- Linux / macOS / Windows stable 及 Go 1.21 兼容任务均成功。
- 独立发布检查中的四类型 race、漏洞扫描、前端表单和真实身份切换均成功，身份切换测试显示 PASS，不能是 SKIP。
- Release 的 prepare、test、build、publish 全部成功，四类型制品矩阵和双清单完整；当前约定为 80 个资产。

下载对应本机 OS/架构的四类归档、`checksums.txt`、两份清单和 `.sig`，从新解压目录验证，避免误用 PATH 中的旧程序。以 macOS arm64 的 full 包为例：

```sh
shasum -a 256 webhook-darwin-arm64.tar.gz
# 与 checksums.txt 中同名条目逐字对比；其他平台选对应归档名。
tar -xzf webhook-darwin-arm64.tar.gz
./webhook-darwin-arm64/webhook -build-info
./webhook-darwin-arm64/webhook update check --version v1.0.0-rc.2 --json
```

通过标准：哈希一致，版本为 `1.0.0-rc.2`，binaryType/OS/架构正确，更新检查 `verified: true`；不使用 `--allow-unsigned`。webhook、hub、agent 三类从各自解压目录重复检查。默认版本检查忽略预发布，因此候选版必须显式指定 `--version`。

rc.1 没有内置新公钥，不能因 CI 中新增配置就自动变成受信程序。首次迁移要通过可信渠道核验新二进制，使用既有 `--self --target` 流程并保留类型与备份；不能把检查成功等同于已执行实际安装或回滚。操作详见[部署与运维](Operations.md)。

## 需要 Linux 操作者完成：真实 systemd 验收

原因：当前开发机器为 macOS，无法在本机验证 Linux 的系统服务管理器。选择一台可丢弃、运行 systemd 的 Linux VM，具备 sudo/root 权限；普通没有 systemd 的容器不满足条件。服务名固定为 `webhook.service`，不能通过参数换名，因此必须使用没有现有 webhook 服务的隔离环境。

以下命令只用于该测试 VM。先检查 `ps -p 1 -o comm=` 输出为 systemd，`systemctl cat webhook.service` 显示没有该单元；如果已有服务，停止本流程并换测试 VM，不能覆盖或卸载已有部署。确认 `127.0.0.1:19091` 未被占用。示例为 Debian/Ubuntu 风格的 useradd；其他发行版使用对应命令创建专用系统账号。

将已验证签名候选版中的 Linux full 或 webhook 二进制放在当前目录，以下以 `./webhook` 为例。准备隔离测试目录和无业务副作用的 Hook：

```sh
set -eu
test "$(ps -p 1 -o comm=)" = systemd
if systemctl cat webhook.service >/dev/null 2>&1; then
  echo '已有 webhook.service，请改用空白测试 VM'
  exit 1
fi
if getent passwd webhook-release-test >/dev/null; then
  echo 'webhook-release-test 账号已存在；请先确认其专供本次验收使用'
  exit 1
fi
sudo test ! -e /opt/webhook-release-test
sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin webhook-release-test
sudo install -d -m 0755 /opt/webhook-release-test
sudo install -m 0755 ./webhook /opt/webhook-release-test/webhook
sudo install -d -m 0700 -o webhook-release-test -g "$(id -gn webhook-release-test)" /opt/webhook-release-test/work
sudo tee /opt/webhook-release-test/webhook.yaml >/dev/null <<'YAML'
ip: 127.0.0.1
port: 19091
hooks: [/opt/webhook-release-test/hooks.yaml]
shutdown-timeout: 10s
hotreload: true
verbose: true
YAML
sudo tee /opt/webhook-release-test/hooks.yaml >/dev/null <<'YAML'
- id: drain
  execute-command: /bin/sh
  command-working-directory: /opt/webhook-release-test/work
  http-methods: [POST]
  response-message: accepted
  success-http-response-code: 202
  pass-arguments-to-command:
    - {source: string, name: '-c'}
    - {source: string, name: 'touch started; sleep 3; touch finished'}
- id: expire
  execute-command: /bin/sh
  command-working-directory: /opt/webhook-release-test/work
  http-methods: [POST]
  response-message: accepted
  success-http-response-code: 202
  pass-arguments-to-command:
    - {source: string, name: '-c'}
    - {source: string, name: 'echo $$ > expired.pid; sleep 120; touch must-not-finish'}
YAML
sudo chown root:"$(id -gn webhook-release-test)" /opt/webhook-release-test/webhook.yaml /opt/webhook-release-test/hooks.yaml
sudo chmod 0640 /opt/webhook-release-test/webhook.yaml /opt/webhook-release-test/hooks.yaml
```

`sudo test ! -e` 必须成功才继续创建目录；不要覆盖原有目录。下面使用专用目录中的程序操作固定服务：

```sh
set -eu
cd /opt/webhook-release-test
sudo ./webhook service install --config /opt/webhook-release-test/webhook.yaml --working-directory /opt/webhook-release-test/work --user webhook-release-test --dry-run
sudo ./webhook service install --config /opt/webhook-release-test/webhook.yaml --working-directory /opt/webhook-release-test/work --user webhook-release-test
sudo ./webhook service start
sudo ./webhook service status --json
for i in $(seq 1 50); do
  if curl -fsS --max-time 1 http://127.0.0.1:19091/status >/dev/null 2>&1; then break; fi
  sleep 0.1
done
curl -fsS http://127.0.0.1:19091/status
sudo ./webhook service enable
systemctl is-enabled webhook.service
sudo ./webhook service disable
sudo ./webhook service restart
```

通过标准：dry-run 不创建单元；实际安装后 unit 的 User/WorkingDirectory 正确，`KillMode=mixed`，`TimeoutStopSec=15s`，ExecStart 固定 `-shutdown-timeout 10s`；安装不会自动启动或启用。start/restart 后服务 active，`/status` 返回 `{"status":"ok"}`，enable/disable 状态正确。状态中的 health 为 not-checked 是服务管理层的边界，业务健康须看 HTTP 接口。

验证在途异步任务退出等待：

```sh
set -eu
cd /opt/webhook-release-test
sudo -v
sudo rm -f -- work/started work/finished
for i in $(seq 1 50); do
  if curl -fsS --max-time 1 http://127.0.0.1:19091/status >/dev/null 2>&1; then break; fi
  sleep 0.1
done
curl -fsS http://127.0.0.1:19091/status
test_since=$(date '+%Y-%m-%d %H:%M:%S')
curl -fsS -H 'Content-Type: application/json' -d '{}' http://127.0.0.1:19091/hooks/drain
for i in $(seq 1 50); do sudo test -e work/started && break; sleep 0.1; done
sudo test -e work/started
sudo test ! -e work/finished
stop_started=$(date +%s)
sudo ./webhook service stop --timeout 25s
printf 'stop 等待秒数：%s\n' "$(( $(date +%s) - stop_started ))"
sudo test -e work/finished
sudo ./webhook service status --json
sudo journalctl -u webhook.service --since "$test_since" --no-pager
```

将整个代码块保存为脚本一次执行，不要在触发 Hook 和 stop 之间手工停顿。每轮先清除旧标记，确认 started 已出现且 finished 尚未出现，再立即 stop。通过标准：本轮日志中 shutdown requested 在 finished handling drain 之前，3 秒任务在宽限期内完成，finished 存在，服务停止。若 finished 检查提前失败，重新执行本段，不能算作在途等待通过。

验证超出宽限期的任务取消：

```sh
set -eu
cd /opt/webhook-release-test
sudo -v
sudo rm -f -- work/expired.pid work/must-not-finish
sudo ./webhook service start
for i in $(seq 1 50); do
  if curl -fsS --max-time 1 http://127.0.0.1:19091/status >/dev/null 2>&1; then break; fi
  sleep 0.1
done
curl -fsS http://127.0.0.1:19091/status
test_since=$(date '+%Y-%m-%d %H:%M:%S')
curl -fsS -H 'Content-Type: application/json' -d '{}' http://127.0.0.1:19091/hooks/expire
for i in $(seq 1 50); do sudo test -s work/expired.pid && break; sleep 0.1; done
sudo test -s work/expired.pid
command_pid=$(sudo cat work/expired.pid)
command_pgid=$(ps -o pgid= -p "$command_pid" | tr -d ' ')
test -n "$command_pgid"
stop_started=$(date +%s)
sudo ./webhook service stop --timeout 25s
printf 'stop 等待秒数：%s\n' "$(( $(date +%s) - stop_started ))"
sudo test ! -e work/must-not-finish
for i in $(seq 1 50); do
  if ! sudo kill -0 -- "-$command_pgid" 2>/dev/null; then break; fi
  sleep 0.1
done
if sudo kill -0 -- "-$command_pgid" 2>/dev/null; then
  echo '命令进程组仍存在，超时终止验收失败'
  exit 1
fi
sudo journalctl -u webhook.service --since "$test_since" --no-pager
```

先等待 expired.pid 出现。通过标准：在 10 秒宽限期加清理预算内结束，不等待 120 秒；日志包含宽限期耗尽和命令取消信息；记录的命令 PID 及同进程组的 sleep 子进程均已退出，没有 must-not-finish。记录 stop 用时，不应被 systemd 的 15 秒最终强杀掩盖程序自身退出失败。

最后停止并卸载，仅操作本流程创建的服务：

```sh
sudo ./webhook service uninstall
sudo test ! -e /etc/systemd/system/webhook.service
sudo test -f /opt/webhook-release-test/webhook.yaml
sudo test -f /opt/webhook-release-test/hooks.yaml
```

通过标准：服务单元消失，配置和业务文件保留。先保留日志和测试目录作为验收证据，确认结果后再自行清理本流程创建的目录。

## 真实 UID/GID 切换

新增 Linux CI 任务会编译并以 root 运行专项，且将 SKIP 视为失败；本机尚未执行真实身份切换。如需在目标 VM 复核，在含本次修复源码的项目目录中执行：

```sh
go version
mkdir -p build
go test -c -o build/identity.test ./internal/app
sudo ./build/identity.test -test.run '^TestCommandIdentityPrivilegedExecution$' -test.v
```

需要当前受支持的 Go、root 和 nobody 账号。通过标准：显示 PASS，不能是 SKIP；专项验证切换后的 UID/GID、HOME/USER/LOGNAME、参数文件及上传副本可读、临时文件清理和服务身份不变。该命令只运行专项，不安装服务。

## 正式发布及记录

保留候选提交 SHA、各平台 CI 链接、四类签名检查结果、Linux 系统与 systemd 版本、启停/退出/卸载日志、身份切换 PASS 结果。任何一项失败先修复并发布新的候选 tag。

所有验收通过后，在已验收源码提交上创建新 tag `v1.0.0` 并推送，等待完整 Release 工作流。不能把 rc 归档直接改名为正式版，因为二进制内版本和更新清单都必须重新生成。正式发布后复核 80 个资产、正式版本身份、签名和 GitHub Latest；此后默认安装脚本才应获取当前项目的正式 1.x 版本。
