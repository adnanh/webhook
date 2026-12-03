//go:build hub || agent

package app

import (
	"fmt"
	"io"
)

func runConfigAdminCommand(_ []string, _ io.Writer, stderr io.Writer) int {
	fmt.Fprintln(stderr, "config admin 需要 full 或 webhook 构建；精简 Hub/Agent 构建不包含配置编辑页面")
	return 2
}
