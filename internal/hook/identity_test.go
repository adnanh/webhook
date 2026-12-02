package hook

import (
	"runtime"
	"testing"
)

func TestCommandIdentityConfiguration(t *testing.T) {
	if err := ValidateCommandIdentity("", ""); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"deploy", "0", "1000", "000123"} {
		for _, groupOnly := range []bool{false, true} {
			username, group := value, ""
			if groupOnly {
				username, group = "", value
			}
			err := ValidateCommandIdentity(username, group)
			if (err != nil) != (runtime.GOOS == "windows") {
				t.Errorf("user=%q group=%q: %v", username, group, err)
			}
		}
	}
	for _, value := range []string{"-1", "+1", "4294967295", "4294967296", "a:b", "a/b", "a\\b", " deploy", "deploy ", "a\nb", "a\x00b"} {
		if err := ValidateCommandIdentity(value, ""); err == nil {
			t.Errorf("accepted invalid user %q", value)
		}
		if err := ValidateCommandIdentity("", value); err == nil {
			t.Errorf("accepted invalid group %q", value)
		}
	}
}

func TestEffectiveCommandIdentity(t *testing.T) {
	for _, tc := range []struct {
		hook        Hook
		user, group string
	}{
		{Hook{}, "default-user", "default-group"},
		{Hook{CommandUser: "deploy"}, "deploy", "default-group"},
		{Hook{CommandGroup: "release"}, "default-user", "release"},
		{Hook{CommandUser: "0", CommandGroup: "0"}, "0", "0"},
	} {
		username, group := tc.hook.EffectiveCommandIdentity("default-user", "default-group")
		if username != tc.user || group != tc.group {
			t.Errorf("got %q/%q, want %q/%q", username, group, tc.user, tc.group)
		}
	}
}

func TestLoadCommandIdentity(t *testing.T) {
	var hooks Hooks
	err := hooks.LoadFromBytesStrict([]byte(`[{"id":"deploy","command-user":"1000","command-group":"1001"}]`))
	if runtime.GOOS == "windows" {
		if err == nil {
			t.Fatal("Windows accepted command identity")
		}
		return
	}
	if err != nil || len(hooks) != 1 || hooks[0].CommandUser != "1000" || hooks[0].CommandGroup != "1001" {
		t.Fatalf("hooks=%+v err=%v", hooks, err)
	}
	if err := hooks.LoadFromBytesStrict([]byte("- id: deploy\n  command-user: deploy\n  command-group: release\n")); err != nil {
		t.Fatal(err)
	}
	if err := hooks.LoadFromBytesStrict([]byte("- id: deploy\n  command-user: '-1'\n")); err == nil {
		t.Fatal("invalid execution identity accepted")
	}
}
