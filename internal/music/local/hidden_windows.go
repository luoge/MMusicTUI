//go:build windows

package local

import (
	"io/fs"
	"strings"
	"syscall"
)

// isHiddenEntry 判断 Windows 上的隐藏项。
// Windows 的隐藏目录通常没有前导点，而是靠 FILE_ATTRIBUTE_HIDDEN 标记
// （例如 "System Volume Information"），所以要同时看名字和属性。
func isHiddenEntry(name string, entry fs.DirEntry) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	info, err := entry.Info()
	if err != nil {
		return false
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return false
	}
	return data.FileAttributes&syscall.FILE_ATTRIBUTE_HIDDEN != 0
}
