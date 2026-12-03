//go:build !hub && !agent

package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/xtulnx/webhook/internal/hook"
	"github.com/xtulnx/webhook/internal/networkconfig"
	yaml "gopkg.in/yaml.v2"
)

const maxConfigurationBytes = 1 << 20

type configurationDocument struct {
	Path            string                              `json:"path"`
	Content         string                              `json:"content"`
	Revision        string                              `json:"revision"`
	ValidationError string                              `json:"validationError,omitempty"`
	Backup          string                              `json:"backup,omitempty"`
	Schema          map[string]*configurationFormSchema `json:"schema,omitempty"`
	Values          map[string]interface{}              `json:"values,omitempty"`
}

func configurationRevision(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func readConfigurationSnapshot(path string) (hookDiskSnapshot, error) {
	s := hookDiskSnapshot{path: path}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return s, errors.New("总配置必须是可读取的普通文件，不能是符号链接")
	}
	if info.Size() > maxConfigurationBytes {
		return s, errors.New("总配置不能超过 1 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return s, errors.New("总配置不可读")
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return s, errors.New("总配置读取期间发生替换，请重试")
	}
	s.data, err = io.ReadAll(io.LimitReader(f, maxConfigurationBytes+1))
	if err != nil || len(s.data) > maxConfigurationBytes {
		return s, errors.New("总配置不可读或超过 1 MiB")
	}
	s.info = actual
	return s, nil
}

// Editing validates shape and detached flag values, without resolving credentials,
// looking up command accounts, loading certificates, or constructing a service.
func validateEditableConfiguration(path string, raw []byte) (map[string]interface{}, error) {
	if len(raw) > maxConfigurationBytes {
		return nil, errors.New("总配置不能超过 1 MiB")
	}
	if strings.EqualFold(filepath.Ext(path), ".json") && !json.Valid(raw) {
		return nil, errors.New("JSON 总配置格式无效")
	}
	var cfg map[string]interface{}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.SetStrict(true)
	if err := decoder.Decode(&cfg); err != nil || cfg == nil {
		return nil, errors.New("总配置必须是 YAML/JSON 对象，不能包含重复字段")
	}
	if decoder.Decode(new(interface{})) != io.EOF {
		return nil, errors.New("总配置只能包含一个 YAML/JSON 对象")
	}
	fs := newServiceConfigSchema()
	for key, value := range cfg {
		if key == "network" {
			if _, exists := cfg["network-config"]; exists {
				return nil, errors.New("不能同时设置 network 和 network-config")
			}
			if _, ok := value.(map[interface{}]interface{}); !ok {
				return nil, errors.New("network 必须是组网配置对象")
			}
			raw, err := yaml.Marshal(value)
			var network networkconfig.Config
			if err != nil || yaml.UnmarshalStrict(raw, &network) != nil {
				return nil, errors.New("network 包含未知字段或无效类型")
			}
			if network.Mode != "hub" && network.Mode != "agent" && network.Mode != "both" {
				return nil, errors.New("network.mode 必须是 hub、agent 或 both")
			}
			continue
		}
		f := fs.Lookup(key)
		if f == nil {
			return nil, fmt.Errorf("未知总配置字段 %q", key)
		}
		values, list := value.([]interface{})
		if !list {
			values = []interface{}{value}
		} else if key != "hooks" && key != "hooks-dir" && key != "header" {
			return nil, fmt.Errorf("总配置字段 %q 不接受列表", key)
		}
		for _, v := range values {
			switch v.(type) {
			case string, bool, int, int64, uint64, float64:
			default:
				return nil, fmt.Errorf("总配置字段 %q 的类型无效", key)
			}
			if key == "hooks" || key == "hooks-dir" || key == "header" {
				if _, ok := v.(string); !ok {
					return nil, fmt.Errorf("总配置字段 %q 需要字符串", key)
				}
			}
			if _, boolean := f.Value.(flag.Getter).Get().(bool); boolean {
				if _, ok := v.(bool); !ok {
					return nil, fmt.Errorf("总配置字段 %q 需要布尔值", key)
				}
			}
			if _, text := f.Value.(flag.Getter).Get().(string); text && key != "command-user" && key != "command-group" {
				if _, ok := v.(string); !ok {
					return nil, fmt.Errorf("总配置字段 %q 需要字符串", key)
				}
			}
			if err := fs.Set(key, fmt.Sprint(v)); err != nil {
				return nil, fmt.Errorf("总配置字段 %q 的值无效", key)
			}
		}
	}
	if _, _, err := configuredCommandIdentity(cfg); err != nil {
		return nil, errors.New("command-user 或 command-group 格式无效")
	}
	return cfg, nil
}

func (s *configAdmin) configuration(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Method == http.MethodGet {
		snapshot, err := readConfigurationSnapshot(s.path)
		if err != nil {
			writeAdminError(w, http.StatusConflict, err.Error())
			return
		}
		document := describeConfiguration(s.path, snapshot.data)
		writeAdminJSON(w, http.StatusOK, document)
		return
	}
	var request struct {
		Content  string `json:"content"`
		Revision string `json:"revision"`
	}
	if err := decodeConfigurationRequest(w, r, 6*maxConfigurationBytes+4096, &request); err != nil {
		return
	}
	data := []byte(request.Content)
	if _, err := validateEditableConfiguration(s.path, data); err != nil {
		writeAdminError(w, http.StatusBadRequest, err.Error())
		return
	}
	unlock, err := lockHookDirectories([]string{s.path})
	if err != nil {
		writeAdminError(w, http.StatusConflict, "配置目录被占用或不可写，请重试")
		return
	}
	defer unlock()
	snapshot, err := readConfigurationSnapshot(s.path)
	if err != nil {
		writeAdminError(w, http.StatusConflict, err.Error())
		return
	}
	if request.Revision == "" || request.Revision != configurationRevision(snapshot.data) {
		writeAdminError(w, http.StatusConflict, "总配置已变化，请先刷新并合并修改")
		return
	}
	backup, err := commitFileSnapshot([]hookDiskSnapshot{snapshot}, s.path, data)
	if err != nil {
		writeAdminError(w, http.StatusConflict, "保存失败，原配置未替换；请检查文件权限或并发修改")
		return
	}
	document := describeConfiguration(s.path, data)
	document.Backup = backup
	writeAdminJSON(w, http.StatusOK, document)
}

func (s *configAdmin) readHooks() ([]localHookFile, bool, error) {
	snapshot, err := readConfigurationSnapshot(s.path)
	if err != nil {
		return nil, false, err
	}
	cfg, err := validateEditableConfiguration(s.path, snapshot.data)
	if err != nil {
		return nil, false, err
	}
	readOnly, _ := cfg["template"].(bool)
	// No Hook sources means an empty editor, rather than the service's implicit
	// hooks.json fallback. Explicit sources use the same path rules as the CLI.
	if !hasMigrationHooks(cfg) {
		return []localHookFile{}, readOnly, nil
	}
	files, err := readLocalHookSources(localHookOptions{Config: s.path, Directory: s.directory}, false)
	return files, readOnly, err
}

func (s *configAdmin) hookState(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	files, readOnly, err := s.readHooks()
	state := struct {
		adminHooksState
		HookError string `json:"hookError,omitempty"`
	}{adminHooksState: adminHooksState{Files: []adminHooksFile{}, ReadOnly: readOnly}}
	if readOnly {
		state.ReadOnlyReason = "Hook 模板只读；可在总配置编辑器中修改总配置。"
	}
	if err != nil {
		state.ReadOnly = true
		state.HookError = "Hook 来源不可用，请检查总配置、来源文件和路径基准后刷新。"
	} else {
		for _, file := range files {
			state.Files = append(state.Files, adminHooksFile{Path: file.Path, Format: hooksFileFormat(file.Path), Writable: !readOnly, Hooks: file.Hooks})
		}
	}
	writeAdminJSON(w, http.StatusOK, state)
}

func (s *configAdmin) hooks(w http.ResponseWriter, r *http.Request) {
	var request adminHookMutationRequest
	if err := decodeConfigurationRequest(w, r, 6*maxConfigurationBytes+4096, &request); err != nil {
		return
	}
	updated := normalizeAdminHook(request.Hook)
	if (r.Method != http.MethodPost && request.CurrentID == "") || (r.Method == http.MethodPost && request.CurrentID != "") {
		writeAdminError(w, http.StatusBadRequest, "新增不接受 currentId；修改和删除需要 currentId")
		return
	}
	if r.Method != http.MethodDelete {
		if updated.ID == "" || updated.ValidateExecutionSettings() != nil {
			writeAdminError(w, http.StatusBadRequest, "Hook ID 或执行配置无效")
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	files, readOnly, err := s.readHooks()
	if err != nil || readOnly {
		writeAdminError(w, http.StatusConflict, "Hook 来源不可写，请检查总配置和模板设置")
		return
	}
	paths := []string{s.path}
	known := false
	for _, file := range files {
		paths = append(paths, file.Path)
		known = known || file.Path == request.File
	}
	if !known {
		writeAdminError(w, http.StatusNotFound, "Hook 文件不属于当前配置")
		return
	}
	unlock, err := lockHookDirectories(paths)
	if err != nil {
		writeAdminError(w, http.StatusConflict, "配置目录被占用或不可写，请重试")
		return
	}
	defer unlock()
	// Re-read the configuration and its complete source set under the same locks
	// used by the normal Admin and CLI writers.
	configuration, err := readConfigurationSnapshot(s.path)
	if err != nil {
		writeAdminError(w, http.StatusConflict, "总配置不可读，请刷新")
		return
	}
	latest, readOnly, err := s.readHooks()
	if err != nil || readOnly || !sameLocalHookPaths(files, latest) {
		writeAdminError(w, http.StatusConflict, "Hook 来源已变化，请刷新")
		return
	}
	snapshots := []hookDiskSnapshot{configuration}
	candidate := map[string]hook.Hooks{}
	for _, file := range latest {
		snapshot, err := readHookSnapshot(file.Path)
		if err != nil {
			writeAdminError(w, http.StatusConflict, "Hook 文件不可写或包含无效字段")
			return
		}
		snapshots = append(snapshots, snapshot)
		candidate[file.Path] = snapshot.hooks
	}
	next := cloneHooks(candidate[request.File])
	index := hookIndexByID(next, request.CurrentID)
	if r.Method == http.MethodPost {
		next = append(next, updated)
	} else if index < 0 {
		writeAdminError(w, http.StatusNotFound, "未找到 Hook")
		return
	} else if r.Method == http.MethodPut {
		next[index] = updated
	} else {
		next = append(next[:index], next[index+1:]...)
	}
	candidate[request.File] = next
	if validateUniqueHookIDs(candidate) != nil {
		writeAdminError(w, http.StatusBadRequest, "Hook ID 重复或为空")
		return
	}
	backup, err := commitHookSnapshot(snapshots, request.File, next)
	if err != nil {
		writeAdminError(w, http.StatusConflict, "保存失败，请检查权限、目录锁或并发修改")
		return
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		status = http.StatusCreated
	}
	writeAdminJSON(w, status, map[string]interface{}{"ok": true, "backup": backup})
}
