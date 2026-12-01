package app

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/xtulnx/webhook/internal/hook"
)

func runHooksCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(stdout, "用法：webhook hooks <list|show|validate|add|update|delete|reload|test|explain> [参数]\n查询与校验本地磁盘配置，不启动服务。")
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	action := args[0]
	if action == "reload" {
		return runHooksReloadCommand(args[1:], stdout, stderr)
	}
	if action == "add" || action == "update" || action == "delete" {
		return runHookWriteCommand(action, args[1:], stdout, stderr)
	}
	if action == "test" || action == "explain" {
		return runHookTestCommand(action, args[1:], stdout, stderr)
	}
	if action != "list" && action != "show" && action != "validate" {
		fmt.Fprintf(stderr, "未知的 hooks 子命令 %q\n", action)
		return 2
	}
	flags := flag.NewFlagSet("webhook hooks "+action, flag.ContinueOnError)
	flags.SetOutput(stderr)
	setCommandHelp(flags, "读取本地 Hook 配置；相对路径默认基于当前目录。")
	var o localHookOptions
	flags.StringVar(&o.Config, "config", "", "总配置文件，与 file 互斥")
	flags.StringVar(&o.File, "file", "", "单个 Hook 文件，与 config 互斥")
	flags.StringVar(&o.Directory, "working-directory", "", "配置中相对路径的基准目录")
	flags.BoolVar(&o.Template, "template", false, "按 Go 模板读取 Hook 文件")
	flags.BoolVar(&o.JSON, "json", false, "以 JSON 输出结果")
	flags.BoolVar(&o.Secrets, "show-secrets", false, "显示完整 Hook 定义，可能包含密钥")
	flags.StringVar(&o.ID, "id", "", "要查询的 Hook ID")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || (o.Config != "" && o.File != "") || (action == "show" && strings.TrimSpace(o.ID) == "") {
		fmt.Fprintln(stderr, "请指定有效参数；show 必须指定 --id，config 与 file 互斥")
		return 2
	}
	files, err := readLocalHooks(o)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if action == "validate" {
		count := 0
		for _, f := range files {
			count += len(f.Hooks)
		}
		if o.JSON {
			return writeManagementJSON(stdout, stderr, map[string]interface{}{"valid": true, "fileCount": len(files), "hookCount": count})
		}
		fmt.Fprintf(stdout, "校验通过：%d 个文件，%d 个 Hook（未执行命令）\n", len(files), count)
		return 0
	}
	if action == "show" {
		for _, f := range files {
			for _, h := range f.Hooks {
				if h.ID == o.ID {
					return writeManagementJSON(stdout, stderr, redactManagementHook(h, o.Secrets))
				}
			}
		}
		fmt.Fprintf(stderr, "未找到 Hook %q\n", o.ID)
		return 1
	}
	type entry struct {
		ID   string `json:"id"`
		File string `json:"file"`
	}
	entries := make([]entry, 0)
	for _, f := range files {
		for _, h := range f.Hooks {
			entries = append(entries, entry{h.ID, f.Path})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	if o.JSON {
		return writeManagementJSON(stdout, stderr, entries)
	}
	for _, e := range entries {
		fmt.Fprintf(stdout, "%s\t%s\n", e.ID, e.File)
	}
	return 0
}

func writeManagementJSON(stdout, stderr io.Writer, value interface{}) int {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(value); err != nil {
		fmt.Fprintln(stderr, "输出失败:", err)
		return 1
	}
	return 0
}

func redactManagementHook(h hook.Hook, reveal bool) interface{} {
	data, _ := json.Marshal(h)
	var value interface{}
	_ = json.Unmarshal(data, &value)
	if reveal {
		return value
	}
	var visit func(interface{})
	visit = func(v interface{}) {
		switch x := v.(type) {
		case map[string]interface{}:
			for k, item := range x {
				lower := strings.ToLower(k)
				if strings.Contains(lower, "secret") || strings.Contains(lower, "token") || strings.Contains(lower, "password") {
					x[k] = "[REDACTED]"
				} else {
					visit(item)
				}
			}
		case []interface{}:
			for _, item := range x {
				visit(item)
			}
		}
	}
	visit(value)
	return map[string]interface{}{"hook": value, "notice": "已隐藏已知密钥字段；其他字段仍可能含敏感数据。"}
}

func readLocalHooks(o localHookOptions) ([]localHookFile, error) {
	return readLocalHookSources(o, true)
}
