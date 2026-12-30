//go:build windows

package main

import "syscall"

var (
	kernel32DLL            = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleOutputCP = kernel32DLL.NewProc("SetConsoleOutputCP")
	procSetConsoleCP       = kernel32DLL.NewProc("SetConsoleCP")
)

// setupConsole switches the attached Windows console to UTF-8 (code page
// 65001) so Korean status messages render correctly in cmd.exe and PowerShell.
func setupConsole() {
	_, _, _ = procSetConsoleOutputCP.Call(uintptr(65001))
	_, _, _ = procSetConsoleCP.Call(uintptr(65001))
}
