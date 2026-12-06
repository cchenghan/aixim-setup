package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	webview "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

const (
	windowsWindowTitle = "AIXIM 配置工具"
	webViewDownload    = "https://developer.microsoft.com/en-us/microsoft-edge/webview2/#download"
	codexPackageFamily = "OpenAI.Codex_2p2nqsd0c76g0"
	messageBoxYes      = 6 // Win32 IDYES.
)

var (
	errMissingWebView = errors.New("缺少 Microsoft Edge WebView2 运行时。")
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	getPackages       = kernel32.NewProc("GetPackagesByPackageFamily")
	openPackage       = kernel32.NewProc("OpenPackageInfoByFullName")
	getAppIDs         = kernel32.NewProc("GetPackageApplicationIds")
	closePackage      = kernel32.NewProc("ClosePackageInfo")
	coCreateInstance  = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
)

func showWindow(localURL string) error {
	// main has already locked the UI goroutine to its OS thread.
	if err := initWindowsApartment(); err != nil {
		return err
	}
	defer windows.CoUninitialize()
	// The dependency also accepts a sidecar DLL, so use its embedded loader
	// when there is no system copy instead of searching the download folder.
	if err := windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32); err != nil {
		return errors.New("无法初始化 WebView2 运行时加载。")
	}
	version, err := webviewloader.GetInstalledVersion()
	if err != nil {
		return errors.New("无法检测 WebView2 运行时，请在 Windows 应用设置中检查 Microsoft Edge WebView2。")
	}
	if version == "" {
		return errMissingWebView
	}

	profile, err := os.MkdirTemp("", "aixim-webview2-")
	if err != nil {
		return errors.New("无法创建本机配置窗口的临时目录。")
	}
	defer os.RemoveAll(profile)
	// The loader honors an environment override ahead of DataPath.
	// Pin it just for creation to avoid ever using a shared browser profile.
	old, hadOld := os.LookupEnv("WEBVIEW2_USER_DATA_FOLDER")
	if err := os.Setenv("WEBVIEW2_USER_DATA_FOLDER", profile); err != nil {
		return errors.New("无法隔离本机配置窗口。")
	}
	w := webview.NewWithOptions(webview.WebViewOptions{
		DataPath: profile,
		WindowOptions: webview.WindowOptions{
			Title: windowsWindowTitle, Width: 640, Height: 688,
		},
	})
	if hadOld {
		_ = os.Setenv("WEBVIEW2_USER_DATA_FOLDER", old)
	} else {
		_ = os.Unsetenv("WEBVIEW2_USER_DATA_FOLDER")
	}
	if w == nil {
		return errors.New("无法启动 WebView2 配置窗口。")
	}
	w.Navigate(localURL)
	w.Run()
	return nil
}

func displayError(message string) {
	title, _ := windows.UTF16PtrFromString(windowsWindowTitle)
	if message == errMissingWebView.Error() {
		text, _ := windows.UTF16PtrFromString(message + "\n\n要打开微软官方下载页吗？安装 Evergreen Runtime 后重新打开本工具。")
		answer, _ := windows.MessageBox(0, text, title, windows.MB_YESNO|windows.MB_DEFBUTTON2|windows.MB_ICONINFORMATION)
		if answer != messageBoxYes {
			return
		}
		if openDefault(webViewDownload) == nil {
			return
		}
		message = "无法打开默认浏览器。请访问微软官方下载页：\n" + webViewDownload
	}
	text, _ := windows.UTF16PtrFromString(message)
	_, _ = windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR)
}

func openDefault(target string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initWindowsApartment(); err != nil {
		return err
	}
	defer windows.CoUninitialize()
	url, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, url, nil, nil, windows.SW_SHOWNORMAL)
}

func detectTarget(client string) launchTarget {
	t := launchTarget{cli: detectCLI(client)}
	if client == "codex" {
		t.app = installedCodexAppID()
		t.appRunning = t.app != "" && codexWindowsProcessRunning()
	}
	return t
}

func codexWindowsProcessRunning() bool {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return true // Without process visibility, avoid reusing an unverified desktop instance.
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if strings.EqualFold(name, "Codex.exe") || strings.EqualFold(name, "ChatGPT.exe") {
			return true
		}
	}
	return false
}

func installedCodexAppID() string {
	family, _ := windows.UTF16PtrFromString(codexPackageFamily)
	var count, size uint32
	result, _, _ := getPackages.Call(uintptr(unsafe.Pointer(family)), uintptr(unsafe.Pointer(&count)), 0, uintptr(unsafe.Pointer(&size)), 0)
	if result != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) || count == 0 || size == 0 {
		return ""
	}
	names := make([]*uint16, count)
	buffer := make([]uint16, size)
	result, _, _ = getPackages.Call(uintptr(unsafe.Pointer(family)), uintptr(unsafe.Pointer(&count)),
		uintptr(unsafe.Pointer(&names[0])), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&buffer[0])))
	if result != 0 {
		return ""
	}
	for _, name := range names[:count] {
		if id := packageAppID(name); id != "" {
			runtime.KeepAlive(buffer)
			return id
		}
	}
	runtime.KeepAlive(buffer)
	return ""
}

func packageAppID(fullName *uint16) string {
	var packageRef uintptr
	result, _, _ := openPackage.Call(uintptr(unsafe.Pointer(fullName)), 0, uintptr(unsafe.Pointer(&packageRef)))
	if result != 0 {
		return ""
	}
	defer closePackage.Call(packageRef)

	var size, count uint32
	result, _, _ = getAppIDs.Call(packageRef, uintptr(unsafe.Pointer(&size)), 0, uintptr(unsafe.Pointer(&count)))
	if result != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) || size == 0 {
		return ""
	}
	// Windows writes an aligned array of UTF-16 pointers followed by their strings.
	pointerSize := uint32(unsafe.Sizeof(uintptr(0)))
	buffer := make([]uintptr, (size+pointerSize-1)/pointerSize)
	result, _, _ = getAppIDs.Call(packageRef, uintptr(unsafe.Pointer(&size)),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&count)))
	if result != 0 || count == 0 || count > uint32(len(buffer)) {
		return ""
	}
	ids := unsafe.Slice((**uint16)(unsafe.Pointer(&buffer[0])), int(count))
	start := uintptr(unsafe.Pointer(&buffer[0]))
	end := start + uintptr(size)
	for _, ptr := range ids {
		address := uintptr(unsafe.Pointer(ptr))
		if address < start+uintptr(count)*uintptr(pointerSize) || address >= end || address%2 != 0 {
			continue
		}
		id := windows.UTF16ToString(unsafe.Slice(ptr, int((end-address)/2)))
		if strings.HasPrefix(id, codexPackageFamily+"!") {
			return id
		}
	}
	return ""
}

func initWindowsApartment() error {
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(windows.S_FALSE) {
		return errors.New("无法初始化 Windows 应用组件。")
	}
	return nil
}

func openTarget(t launchTarget) error {
	if t.app != "" && !codexWindowsProcessRunning() {
		err := activateWindowsApp(t.app)
		if err == nil || t.cli == "" {
			return err
		}
	}
	if t.cli == "" {
		return errors.New("Codex 桌面客户端已在运行。请退出后，再从确认过的本机环境启动。")
	}
	return openWindowsCLI(t)
}

func activateWindowsApp(id string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initWindowsApartment(); err != nil {
		return err
	}
	defer windows.CoUninitialize()

	// IApplicationActivationManager launches the registered app in the user's
	// current session without passing a URL, shell command, or credentials.
	classID := windows.GUID{Data1: 0x45ba127d, Data2: 0x10a8, Data3: 0x46ea, Data4: [8]byte{0x8a, 0xb7, 0x56, 0xea, 0x90, 0x78, 0x94, 0x3c}}
	interfaceID := windows.GUID{Data1: 0x2e941141, Data2: 0x7f97, Data3: 0x4756, Data4: [8]byte{0xba, 0x1d, 0x9d, 0xec, 0xde, 0x89, 0x4a, 0x3d}}
	var manager *struct{ vtable *[4]uintptr }
	result, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&classID)), 0, windows.CLSCTX_LOCAL_SERVER,
		uintptr(unsafe.Pointer(&interfaceID)), uintptr(unsafe.Pointer(&manager)))
	if result != 0 || manager == nil {
		return errors.New("无法打开已安装的 Codex 桌面应用。")
	}
	defer syscall.SyscallN(manager.vtable[2], uintptr(unsafe.Pointer(manager))) // IUnknown::Release
	aumid, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return err
	}
	var pid uint32
	result, _, _ = syscall.SyscallN(manager.vtable[3], uintptr(unsafe.Pointer(manager)),
		uintptr(unsafe.Pointer(aumid)), 0, 0, uintptr(unsafe.Pointer(&pid)))
	if result != 0 {
		return errors.New("Windows 未能启动已安装的 Codex 桌面应用。")
	}
	return nil
}

func openWindowsCLI(target launchTarget) error {
	path := target.cli
	if !filepath.IsAbs(path) {
		return errNoClient
	}
	program := path
	command := windows.ComposeCommandLine([]string{path})
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".com":
	case ".cmd", ".bat":
		// cmd.exe expands percent expressions even inside quotes.
		if strings.ContainsAny(path, "%\"\r\n") {
			return errors.New("命令脚本路径包含 Windows 命令解释器的特殊字符，请在终端打开客户端。")
		}
		systemDir, err := windows.GetSystemDirectory()
		if err != nil {
			return err
		}
		program = filepath.Join(systemDir, "cmd.exe")
		command = windows.EscapeArg(program) + " /D /V:OFF /S /C \"\"" + path + "\"\""
	default:
		return errNoClient
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cmd := exec.Command(program)
	cmd.Dir = home
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: command, CreationFlags: windows.CREATE_NEW_CONSOLE}
	for _, item := range os.Environ() {
		name, _, _ := strings.Cut(item, "=")
		if !strings.EqualFold(name, target.variable) {
			cmd.Env = append(cmd.Env, item)
		}
	}
	if !target.unset {
		cmd.Env = append(cmd.Env, target.variable+"="+target.dir)
	}
	if err := cmd.Start(); err != nil {
		return errors.New("Windows 未能使用选中的配置目录打开客户端。")
	}
	return cmd.Process.Release()
}
