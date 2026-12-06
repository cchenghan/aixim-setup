package main

import (
	"errors"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	folderShell      = windows.NewLazySystemDLL("shell32.dll")
	browseFolder     = folderShell.NewProc("SHBrowseForFolderW")
	folderName       = folderShell.NewProc("SHGetNameFromIDList")
	freeItemID       = windows.NewLazySystemDLL("ole32.dll").NewProc("CoTaskMemFree")
	foregroundWindow = windows.NewLazySystemDLL("user32.dll").NewProc("GetForegroundWindow")
)

// Layout of the Win32 BROWSEINFOW structure.
type folderBrowseInfo struct {
	owner       windows.Handle
	root        uintptr
	displayName *uint16
	title       *uint16
	flags       uint32
	callback    uintptr
	param       uintptr
	image       int32
}

func pickConfigDirectory(client string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initWindowsApartment(); err != nil {
		return "", err
	}
	defer windows.CoUninitialize()

	title := "选择 Claude Code 的配置文件夹（settings.json 所在位置）"
	if client == "codex" {
		title = "选择 Codex 的配置文件夹（config.toml 所在位置）"
	}
	wideTitle, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return "", err
	}
	var displayName [windows.MAX_PATH]uint16
	info := folderBrowseInfo{displayName: &displayName[0], title: wideTitle,
		flags: 0x0001 | 0x0050 | 0x0200} // Filesystem folders, new UI, no New Folder button.
	window, _, _ := foregroundWindow.Call()
	var pid uint32
	if window != 0 {
		_, _ = windows.GetWindowThreadProcessId(windows.HWND(window), &pid)
		if pid == uint32(os.Getpid()) {
			info.owner = windows.Handle(window)
		}
	}
	item, _, _ := browseFolder.Call(uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(info)
	if item == 0 {
		return "", nil // User cancelled.
	}
	defer freeItemID.Call(item)
	var path *uint16
	const fileSystemPath = 0x80058000 // SIGDN_FILESYSPATH
	status, _, _ := folderName.Call(item, fileSystemPath, uintptr(unsafe.Pointer(&path)))
	if status != 0 || path == nil {
		return "", errors.New("无法读取所选文件夹，请输入配置目录的完整路径。")
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(path))
	return windows.UTF16PtrToString(path), nil
}
