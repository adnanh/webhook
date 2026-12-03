(function () {
  "use strict";

  var labels = {
    ip: "监听 IP", port: "监听端口", socket: "Socket / 命名管道", urlprefix: "Hook 路径前缀", "status-path": "状态路径",
    hooks: "Hook 文件", "hooks-dir": "Hook 目录", "runtime-dir": "私有运行目录", hotreload: "文件热加载", template: "Hook 模板",
    nopanic: "允许空 Hook 启动", "strict-hook-validation": "严格校验 Hook", "shutdown-timeout": "退出宽限时间",
    "command-user": "命令运行用户", "command-group": "命令运行组", "command-timeout": "命令超时", "command-inherit-environment": "继承服务环境",
    "max-concurrency": "单 Hook 并发上限", "max-total-concurrency": "总并发上限", "command-output-limit": "输出上限（字节）",
    "http-methods": "允许的 HTTP 方法", header: "响应头", "max-body-size": "请求体上限（字节）", "max-multipart-mem": "上传内存上限（字节）",
    "read-body-timeout": "读取请求体超时", "real-ip-header": "真实 IP 请求头", "trusted-proxies": "可信代理", "access-whitelist": "IP 白名单", "access-blacklist": "IP 黑名单",
    admin: "常驻 Admin", "admin-path": "Admin 路径", "admin-totp-secret": "TOTP 密钥", "admin-jwt-secret": "JWT 密钥", "admin-session-ttl": "会话有效期",
    "admin-login-limit": "每分钟登录上限", "admin-cookie-secure": "仅 HTTPS Cookie", secure: "HTTPS", cert: "证书文件", key: "私钥文件",
    "tls-min-version": "最低 TLS 版本", "cipher-suites": "密码套件", verbose: "详细日志", debug: "调试日志", logfile: "日志文件", pidfile: "PID 文件",
    "x-request-id": "请求 ID", "x-request-id-limit": "请求 ID 长度上限", setuid: "服务降权 UID", setgid: "服务降权 GID",
    "update-enabled": "Admin 更新检查", "update-repository": "更新仓库", "update-state-dir": "更新状态目录（预留）",
    network: "内联组网配置", "network-config": "外部组网配置文件", mode: "组网模式", hub: "Hub 设置", agent: "Agent 设置",
    server: "Hub 地址", id: "节点 ID", token: "节点令牌", token_env: "令牌环境变量名", token_file: "令牌文件", ca_file: "CA 文件",
    with_webhook: "加载本地 Hook", webhook_only_via_hub: "仅从 Hub 接收 Hook", allow_insecure_ws: "允许明文 WS", allow_public_listen: "允许对外监听转发",
    max_connections: "连接数上限", max_sessions: "会话数上限", request_timeout: "请求超时", transport_prefix: "传输路径前缀",
    share_prefix: "共享路径前缀", share_public_url: "共享公开地址", agent_groups: "Agent 分组", nodes: "节点", hook_routes: "Hook 路由",
    services: "服务", forwards: "转发", name: "名称", protocol: "协议", target: "目标地址", relay_to: "级联目标", listen: "监听地址", to: "目标节点/服务",
    path: "公开路径", prefix: "路径前缀", hook: "Hook ID", agents: "Agent", groups: "分组", allow_ips: "允许的 IP", deny_ips: "拒绝的 IP",
    allow: "允许访问的服务", allow_share_links: "允许共享链接", hook_prefix: "Hook 路径前缀"
  };
  var groups = [
    ["监听与路径", ["ip", "port", "socket", "urlprefix", "status-path"]],
    ["Hook 来源与运行", ["hooks", "hooks-dir", "runtime-dir", "hotreload", "template", "strict-hook-validation", "nopanic", "shutdown-timeout"]],
    ["命令执行", ["command-user", "command-group", "command-timeout", "command-inherit-environment", "max-concurrency", "max-total-concurrency", "command-output-limit"]],
    ["请求与访问控制", ["http-methods", "header", "max-body-size", "max-multipart-mem", "read-body-timeout", "real-ip-header", "trusted-proxies", "access-whitelist", "access-blacklist"]],
    ["Admin 与 TLS", ["admin", "admin-path", "admin-totp-secret", "admin-jwt-secret", "admin-session-ttl", "admin-login-limit", "admin-cookie-secure", "secure", "cert", "key", "tls-min-version", "cipher-suites"]],
    ["组网", ["network", "network-config"]],
    ["日志与维护", ["verbose", "debug", "logfile", "pidfile", "x-request-id", "x-request-id-limit", "setuid", "setgid", "update-enabled", "update-repository", "update-state-dir"]]
  ];
  var nextID = 0;

  function element(tag, className, text) {
    var node = document.createElement(tag);
    if (className) { node.className = className; }
    if (text !== undefined) { node.textContent = text; }
    return node;
  }

  function select(options, value) {
    var input = element("select");
    options.forEach(function (option) {
      var item = element("option", "", option[1]);
      item.value = option[0];
      input.appendChild(item);
    });
    input.value = value;
    return input;
  }

  function emptyValue(schema) {
    if (schema.kind === "list") { return []; }
    if (schema.kind === "object" || schema.kind === "map") { return Object.create(null); }
    return schema.kind === "boolean" ? "false" : "";
  }

  function field(key, schema, value, present, optional, path, top) {
    var node = element("div", "config-field");
    var title = (labels[key] || key) + "（" + path + "）";
    var header = element("div", "config-field-heading");
    var label = element("label", "", title);
    var body = element("fieldset", "config-field-body");
    var mode;
    node.appendChild(header);
    header.appendChild(label);
    if (optional || value === null) {
      var choices = optional ? [["unset", "未设置（使用默认）"], ["value", "配置值"]] : [["value", "配置值"]];
      if (!top) { choices.push(["null", "显式 null"]); }
      mode = select(choices, !present ? "unset" : value === null ? "null" : "value");
      mode.setAttribute("aria-label", "配置方式：" + title);
      header.appendChild(mode);
      function applyMode() { body.hidden = mode.value !== "value"; body.disabled = body.hidden; }
      mode.addEventListener("change", applyMode);
      applyMode();
    }
    node.appendChild(body);
    var read;
    var initial = value === undefined || value === null ? emptyValue(schema) : value;
    if (schema.kind === "object") {
      var children = [];
      var names = Object.keys(schema.fields);
      ["server", "name", "id", "mode"].forEach(function (name) {
        var index = names.indexOf(name);
        if (index >= 0) { names.splice(index, 1); names.unshift(name); }
      });
      names.forEach(function (name) {
        var child = field(name, schema.fields[name], initial[name], Object.prototype.hasOwnProperty.call(initial, name), true, path + "." + name, false);
        children.push([name, child]);
        body.appendChild(child.node);
      });
      read = function () {
        var out = Object.create(null);
        children.forEach(function (pair) { var item = pair[1].read(); if (item !== undefined) { out[pair[0]] = item; } });
        return out;
      };
    } else if (schema.kind === "list" || schema.kind === "map") {
      var rows = [];
      var list = element("div", "config-rows");
      body.appendChild(list);
      function appendRow(name, itemValue) {
        var row = element("div", "config-row");
        var nameInput;
        if (schema.kind === "map") {
          nameInput = element("input");
          nameInput.value = name;
          nameInput.placeholder = "名称";
          nameInput.setAttribute("aria-label", path + " 项目名称");
          row.appendChild(nameInput);
        }
        var child = field(key, schema.item, itemValue, true, false, path + "[" + (schema.kind === "map" ? name : rows.length) + "]", false);
        row.appendChild(child.node);
        var remove = element("button", "ghost", "移除");
        remove.type = "button";
        remove.setAttribute("aria-label", "移除 " + path + " 项目");
        var entry = {row: row, child: child, name: nameInput};
        remove.addEventListener("click", function () { rows.splice(rows.indexOf(entry), 1); row.remove(); });
        row.appendChild(remove);
        rows.push(entry);
        list.appendChild(row);
      }
      if (schema.kind === "list") {
        initial.forEach(function (item) { appendRow("", item); });
      } else {
        Object.keys(initial).forEach(function (name) { appendRow(name, initial[name]); });
      }
      var add = element("button", "ghost", "添加项目");
      add.type = "button";
      add.setAttribute("aria-label", "添加 " + path + " 项目");
      add.addEventListener("click", function () { appendRow("", emptyValue(schema.item)); });
      body.appendChild(add);
      read = function () {
        if (schema.kind === "list") { return rows.map(function (entry) { return entry.child.read(); }); }
        var out = Object.create(null);
        rows.forEach(function (entry) {
          var name = entry.name.value;
          if (!name || Object.prototype.hasOwnProperty.call(out, name)) { throw new Error(title + "：名称不能为空或重复"); }
          out[name] = entry.child.read();
        });
        return out;
      };
    } else {
      var input;
      if (schema.kind === "boolean") {
        input = select([["false", "关闭 / false"], ["true", "开启 / true"]], String(initial));
      } else if (path === "network.mode") {
        input = select([["", "选择组网模式"], ["hub", "Hub"], ["agent", "Agent"], ["both", "Hub + Agent"]], initial);
      } else {
        input = element("input");
        input.type = schema.kind === "integer" ? "number" : /(?:secret|password|(?:^|\.)token)$/.test(path) ? "password" : "text";
        input.value = initial;
        input.autocomplete = "off";
        input.spellcheck = false;
        if (schema.kind === "integer") { input.step = "1"; }
      }
      input.id = "configuration-field-" + (++nextID);
      input.setAttribute("aria-label", title);
      label.htmlFor = input.id;
      body.appendChild(input);
      read = function () { return input.value; };
    }
    return {node: node, read: function () {
      if (mode && mode.value === "unset") { return undefined; }
      if (mode && mode.value === "null") { return null; }
      return read();
    }};
  }

  function canonical(value) {
    if (value === undefined) { return "undefined"; }
    if (value === null || typeof value !== "object") { return JSON.stringify(value); }
    if (Array.isArray(value)) { return "[" + value.map(canonical).join(",") + "]"; }
    return "{" + Object.keys(value).sort().map(function (key) { return JSON.stringify(key) + ":" + canonical(value[key]); }).join(",") + "}";
  }

  function render(container, schema, values) {
    container.replaceChildren();
    var fields = Object.create(null);
    var covered = Object.create(null);
    function group(title, names, open) {
      var section = element("details", "config-form-group");
      section.open = open;
      section.appendChild(element("summary", "", title));
      var content = element("div", "config-form-group-body");
      names.forEach(function (key) {
        if (!schema[key]) { return; }
        covered[key] = true;
        fields[key] = field(key, schema[key], values[key], Object.prototype.hasOwnProperty.call(values, key), true, key, true);
        content.appendChild(fields[key].node);
      });
      section.appendChild(content);
      container.appendChild(section);
    }
    groups.forEach(function (entry, index) { group(entry[0], entry[1], index < 2); });
    var other = Object.keys(schema).filter(function (key) { return !covered[key]; });
    if (other.length) { group("其他启动选项", other, false); }
    return {changes: function () {
      var changes = Object.create(null);
      var unset = [];
      Object.keys(fields).forEach(function (key) {
        var value = fields[key].read();
        if (value === undefined) {
          if (Object.prototype.hasOwnProperty.call(values, key)) { unset.push(key); }
        } else if (canonical(value) !== canonical(values[key])) { changes[key] = value; }
      });
      return {changes: changes, unset: unset};
    }};
  }

  window.WebhookConfigurationForm = {render: render};
})();
