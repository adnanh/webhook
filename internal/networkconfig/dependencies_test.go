package networkconfig_test

import (
	"os/exec"
	"strings"
	"testing"
)

// Config inspection must remain usable in binaries without network runtimes.
func TestConfigurationDependencies(t *testing.T) {
	cmd := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("list configuration dependencies: %v\n%s", err, output)
	}
	for _, dependency := range strings.Fields(string(output)) {
		switch dependency {
		case "github.com/xtulnx/webhook/internal/networkconfig", "gopkg.in/yaml.v2":
		default:
			t.Errorf("configuration imports unexpected dependency %q", dependency)
		}
	}
}
