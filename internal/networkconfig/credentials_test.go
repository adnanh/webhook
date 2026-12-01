package networkconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCredentialSources(t *testing.T) {
	secret := strings.Repeat("s", 64)
	t.Setenv("NETWORK_TEST_TOKEN", secret)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "token"), []byte(secret+"\n"), 0600)
	for _, source := range [][3]string{{secret, "", ""}, {"", "NETWORK_TEST_TOKEN", ""}, {"", "", "token"}} {
		got, err := resolveToken(dir, source[0], source[1], source[2])
		if err != nil || got != secret {
			t.Fatalf("credential resolution: %v", err)
		}
	}
	for _, source := range [][3]string{{"", "", ""}, {secret, "NETWORK_TEST_TOKEN", ""}, {"", "MISSING_NETWORK_TEST_TOKEN", ""}, {"short", "", ""}} {
		_, err := resolveToken(dir, source[0], source[1], source[2])
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Fatal("invalid credentials accepted or leaked")
		}
	}
}
