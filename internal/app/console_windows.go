//go:build windows

package app

import "golang.org/x/sys/windows"

// enableUTF8Console 把控制台输入输出代码页切成 UTF-8。
// Windows 默认代码页是 936(GBK)，Bubble Tea 输出的 UTF-8 中文会在
// 旧版 conhost 里变成乱码，宽字符宽度也会算错导致面板错位。
// 失败时静默忽略：Windows Terminal 本身已经是 UTF-8，不影响运行。
func enableUTF8Console() {
	const utf8CodePage = 65001
	_ = windows.SetConsoleOutputCP(utf8CodePage)
	_ = windows.SetConsoleCP(utf8CodePage)
}
