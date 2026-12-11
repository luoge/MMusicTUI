//go:build !windows

package local

import (
	"io/fs"
	"strings"
)

// isHiddenEntry 判断 Unix 上的隐藏项：以 . 开头的名字。
func isHiddenEntry(name string, _ fs.DirEntry) bool {
	return strings.HasPrefix(name, ".")
}
