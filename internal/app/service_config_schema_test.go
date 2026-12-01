package app

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestServiceConfigSchemaMatchesRegisteredFlags(t *testing.T) {
	schema := newServiceConfigSchema()
	flag.CommandLine.VisitAll(func(f *flag.Flag) {
		if strings.HasPrefix(f.Name, "test.") {
			return
		}
		entry := schema.Lookup(f.Name)
		if entry == nil {
			t.Errorf("service flag %s missing from deployment schema", f.Name)
			return
		}
		if g, ok := f.Value.(flag.Getter); ok {
			if reflect.TypeOf(g.Get()) != reflect.TypeOf(entry.Value.(flag.Getter).Get()) {
				t.Errorf("service flag %s has a different schema type", f.Name)
			}
		}
	})
}

func TestMigrationWithoutRuntimeFlags(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(filepath.Join(dir, "hooks.json"), []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	saved := flag.CommandLine
	flag.CommandLine = flag.NewFlagSet("trimmed", flag.ContinueOnError)
	defer func() { flag.CommandLine = saved }()
	flag.CommandLine.String("unexpected-runtime-flag", "", "")
	for _, tc := range []struct {
		config string
		valid  bool
	}{
		{"hooks: hooks.json\nport: 9000\nmax-concurrency: 2\nshutdown-timeout: 2s\n", true},
		{"hooks: hooks.json\nport: secret-invalid\n", false},
		{"hooks: hooks.json\nunexpected-runtime-flag: secret-invalid\n", false},
	} {
		if err := os.WriteFile(path, []byte(tc.config), 0600); err != nil {
			t.Fatal(err)
		}
		err := validateUpdateMigration(path, dir, "webhook")
		if (err == nil) != tc.valid {
			t.Fatalf("valid=%v error=%v", tc.valid, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret-invalid") {
			t.Fatal("configuration value leaked")
		}
	}
}
