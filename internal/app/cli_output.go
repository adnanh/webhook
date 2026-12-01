package app

import (
	"encoding/json"
	"fmt"
	"io"
)

func writeManagementJSON(stdout, stderr io.Writer, value interface{}) int {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(value); err != nil {
		fmt.Fprintln(stderr, "输出失败:", err)
		return 1
	}
	return 0
}
