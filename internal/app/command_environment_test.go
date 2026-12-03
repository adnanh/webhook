//go:build !hub && !agent

package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xtulnx/webhook/internal/hook"
)

type commandEnvironmentResult struct {
	Inherited bool
	Mapped    bool
	Argument  bool
	File      string
	Home      string
	User      string
	Logname   string
}

func TestCommandEnvironmentHelper(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "webhook-env-helper" {
		return
	}
	result := commandEnvironmentResult{
		Inherited: os.Getenv("WEBHOOK_ENV_SERVICE_SECRET") != "",
		Mapped:    os.Getenv("WEBHOOK_ENV_MAPPED") == "private-environment",
		Argument:  os.Args[len(os.Args)-1] == "private-argument",
		Home:      os.Getenv("HOME"),
		User:      os.Getenv("USER"),
		Logname:   os.Getenv("LOGNAME"),
	}
	if path := os.Getenv("INPUT"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			os.Exit(2)
		}
		result.File = string(data)
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func environmentTestHook(t *testing.T) hook.Hook {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return hook.Hook{ID: "environment", ExecuteCommand: exe,
		PassArgumentsToCommand: []hook.Argument{
			{Source: hook.SourceString, Name: "-test.run=^TestCommandEnvironmentHelper$"},
			{Source: hook.SourceString, Name: "--"},
			{Source: hook.SourceString, Name: "webhook-env-helper"},
			{Source: hook.SourceString, Name: "private-argument"},
		},
	}
}

func TestCommandEnvironmentInheritance(t *testing.T) {
	t.Setenv("WEBHOOK_ENV_SERVICE_SECRET", "private-service-secret")
	t.Setenv("WEBHOOK_ENV_MAPPED", "wrong-value")
	saved := *commandInheritEnvironment
	t.Cleanup(func() { *commandInheritEnvironment = saved })
	yes, no := true, false
	for _, tc := range []struct {
		name    string
		global  bool
		local   *bool
		mapped  bool
		inherit bool
	}{
		{"default", true, nil, true, true},
		{"global-disabled", false, nil, true, false},
		{"hook-disabled", true, &no, true, false},
		{"hook-enabled", false, &yes, true, true},
		{"empty-environment", false, nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			*commandInheritEnvironment = tc.global
			h := environmentTestHook(t)
			h.CommandInheritEnvironment = tc.local
			h.CommandWorkingDirectory = t.TempDir()
			if tc.mapped {
				h.PassEnvironmentToCommand = []hook.Argument{{Source: hook.SourceString, Name: "private-environment", EnvName: "WEBHOOK_ENV_MAPPED"}}
				h.PassFileToCommand = []hook.Argument{{Source: hook.SourceString, Name: "input-data", EnvName: "INPUT"}}
			}
			var logs bytes.Buffer
			out, err := executeHookWithIdentityDefaults(&h, &hook.Request{}, true, func() {}, func(format string, args ...interface{}) {
				fmt.Fprintf(&logs, format, args...)
			}, 0, "", "")
			if err != nil {
				t.Fatal(err)
			}
			var result commandEnvironmentResult
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatalf("decode output: %v (%q)", err, out)
			}
			if result.Inherited != tc.inherit || result.Mapped != tc.mapped || !result.Argument || (result.File == "input-data") != tc.mapped {
				t.Fatalf("unexpected child environment: %+v", result)
			}
			for _, secret := range []string{"private-service-secret", "private-environment", "private-argument"} {
				if strings.Contains(logs.String(), secret) {
					t.Fatal("execution logs contain a secret value")
				}
			}
			if tc.mapped && !strings.Contains(logs.String(), "WEBHOOK_ENV_MAPPED") {
				t.Fatal("execution logs lost environment variable names")
			}
			entries, err := os.ReadDir(h.CommandWorkingDirectory)
			if err != nil || len(entries) != 0 {
				t.Fatalf("input files were not cleaned up: %v, %v", entries, err)
			}
			if os.Getenv("WEBHOOK_ENV_SERVICE_SECRET") != "private-service-secret" || os.Getenv("WEBHOOK_ENV_MAPPED") != "wrong-value" {
				t.Fatal("child execution mutated service environment")
			}
		})
	}
}

func TestCleanCommandEnvironmentIdentity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("command-user is Unix-only")
	}
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	h := environmentTestHook(t)
	inherit := false
	h.CommandInheritEnvironment, h.CommandUser = &inherit, account.Uid
	out, err := executeHookWithIdentityDefaults(&h, &hook.Request{}, true, func() {}, t.Logf, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	var result commandEnvironmentResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	if result.Home != account.HomeDir || result.User != account.Username || result.Logname != account.Username {
		t.Fatalf("missing command identity environment: %+v", result)
	}
}

func TestLocalCommandEnvironmentDefaults(t *testing.T) {
	t.Setenv("WEBHOOK_ENV_SERVICE_SECRET", "private-service-secret")
	saved := *commandInheritEnvironment
	t.Cleanup(func() { *commandInheritEnvironment = saved })
	*commandInheritEnvironment = false
	yes, no := true, false
	for _, tc := range []struct {
		name    string
		setting string
		local   *bool
		want    bool
	}{
		{"file-default", "", nil, true},
		{"config-default", "", nil, true},
		{"config-disabled", "false", nil, false},
		{"hook-enabled", "false", &yes, true},
		{"hook-disabled", "true", &no, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			h := environmentTestHook(t)
			h.CommandInheritEnvironment = tc.local
			data, err := json.Marshal([]hook.Hook{h})
			if err != nil {
				t.Fatal(err)
			}
			hooks := filepath.Join(dir, "hooks.json")
			if err := os.WriteFile(hooks, data, 0600); err != nil {
				t.Fatal(err)
			}
			args := []string{"--file", hooks, "--id", h.ID, "--execute"}
			if tc.name != "file-default" {
				config := filepath.Join(dir, "webhook.yaml")
				text := fmt.Sprintf("hooks: [%q]\n", hooks)
				if tc.setting != "" {
					text += "command-inherit-environment: " + tc.setting + "\n"
				}
				if err := os.WriteFile(config, []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
				args[0], args[1] = "--config", config
			}
			var out, diagnostics bytes.Buffer
			if code := runHookTestCommand("test", args, &out, &diagnostics); code != 0 {
				t.Fatalf("code=%d diagnostics=%s output=%s", code, &diagnostics, &out)
			}
			var result testResult
			if err := json.Unmarshal(out.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			var child commandEnvironmentResult
			if err := json.Unmarshal([]byte(result.Output), &child); err != nil {
				t.Fatal(err)
			}
			if result.CommandInheritEnvironment != tc.want || child.Inherited != tc.want || *commandInheritEnvironment {
				t.Fatalf("incorrect local environment: %+v, %+v", result, child)
			}
		})
	}
}

func TestCommandEnvironmentConfiguration(t *testing.T) {
	saved, savedFields := *commandInheritEnvironment, configuredServiceFields
	t.Cleanup(func() { *commandInheritEnvironment, configuredServiceFields = saved, savedFields })
	path := filepath.Join(t.TempDir(), "webhook.yaml")
	for _, value := range []bool{false, true} {
		if err := os.WriteFile(path, []byte(fmt.Sprintf("command-inherit-environment: %t\n", value)), 0600); err != nil {
			t.Fatal(err)
		}
		if err := loadConfigFile(path); err != nil {
			t.Fatal(err)
		}
		if *commandInheritEnvironment != value {
			t.Fatal("service ignored environment inheritance setting")
		}
	}
	for _, raw := range []string{
		`[{"id":"env","command-inherit-environment":false}]`,
		"- id: env\n  command-inherit-environment: false\n",
	} {
		var hooks hook.Hooks
		if err := hooks.LoadFromBytesStrict([]byte(raw)); err != nil {
			t.Fatal(err)
		}
		if hooks[0].CommandInheritEnvironment == nil || *hooks[0].CommandInheritEnvironment {
			t.Fatal("explicit false was lost during parsing")
		}
	}
	fields := map[string]interface{}{"command-inherit-environment": false}
	if validateHubConfigFields(fields) == nil || validateAgentHookFields(fields, false) == nil {
		t.Fatal("non-executing role accepted command environment configuration")
	}
	if err := validateAgentHookFields(fields, true); err != nil {
		t.Fatal(err)
	}
}
