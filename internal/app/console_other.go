//go:build !windows

package app

// enableUTF8Console 在 Unix 上是空实现：终端本来就是 UTF-8，
// 保留同名函数是为了让 Run 里不必写平台分支。
func enableUTF8Console() {}
