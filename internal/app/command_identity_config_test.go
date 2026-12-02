package app

import (
	"runtime"
	"testing"
)

func TestConfiguredCommandIdentity(t *testing.T) {
	for _, field := range []string{"command-user", "command-group"} {
		for _, value := range []interface{}{nil, false, []interface{}{}, []interface{}{"deploy"}, map[string]interface{}{}, -1, 1.5, 4294967295.0} {
			if _, _, err := configuredCommandIdentity(map[string]interface{}{field: value}); err == nil {
				t.Errorf("accepted %s=%v", field, value)
			}
		}
	}
	if runtime.GOOS == "windows" {
		if _, _, err := configuredCommandIdentity(map[string]interface{}{"command-user": "deploy"}); err == nil {
			t.Fatal("Windows accepted a command user")
		}
		return
	}
	username, group, err := configuredCommandIdentity(map[string]interface{}{"command-user": 1000000000.0, "command-group": 1000})
	if err != nil || username != "1000000000" || group != "1000" {
		t.Fatalf("user=%q group=%q err=%v", username, group, err)
	}
}
