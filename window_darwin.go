package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>
void aiximShowWindow(const char *url);
void aiximShowError(const char *message);
int aiximCodexIsRunning(void);
*/
import "C"
import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unsafe"
)

func showWindow(url string) error {
	ptr := C.CString(url)
	defer C.free(unsafe.Pointer(ptr))
	C.aiximShowWindow(ptr)
	return nil
}
func displayError(message string) {
	ptr := C.CString(message)
	defer C.free(unsafe.Pointer(ptr))
	C.aiximShowError(ptr)
}

func detectTarget(client string) launchTarget {
	if client == "codex" {
		home, _ := os.UserHomeDir()
		for _, dir := range []string{"/Applications", filepath.Join(home, "Applications")} {
			for _, name := range []string{"Codex.app", "ChatGPT.app"} {
				p := filepath.Join(dir, name)
				info := filepath.Join(p, "Contents", "Info.plist")
				if _, err := os.Stat(info); err == nil {
					// The current Codex desktop app can have the bundle name ChatGPT.
					id, err := exec.Command("/usr/libexec/PlistBuddy", "-c", "Print CFBundleIdentifier", info).Output()
					if err == nil && strings.EqualFold(strings.TrimSpace(string(id)), "com.openai.codex") {
						return launchTarget{app: p, cli: detectCLI(client), appRunning: C.aiximCodexIsRunning() != 0}
					}
				}
			}
		}
	}
	return launchTarget{cli: detectCLI(client)}
}

func openDefault(target string) error {
	if err := exec.Command("/usr/bin/open", target).Run(); err != nil {
		return errors.New("系统无法打开官方安装页面。")
	}
	return nil
}
func openTarget(t launchTarget) error {
	if t.app != "" && C.aiximCodexIsRunning() == 0 {
		value := t.variable + "="
		if !t.unset {
			value += t.dir
		}
		return exec.Command("/usr/bin/open", "--env", value, t.app).Run()
	}
	if t.cli == "" {
		return errors.New("Codex 桌面客户端已在运行。请退出后，再从确认过的本机环境启动。")
	}
	// Pass the executable path as an AppleScript argument. Terminal quotes it,
	// so paths containing spaces or apostrophes are passed unchanged.
	const start = `on run args
	set launchCommand to "/usr/bin/env"
	if item 4 of args is "unset" then
		set launchCommand to launchCommand & " -u " & quoted form of (item 2 of args)
	else
		set launchCommand to launchCommand & " " & quoted form of ((item 2 of args) & "=" & (item 3 of args))
	end if
	set launchCommand to launchCommand & " " & quoted form of (item 1 of args)
	tell application "Terminal"
		activate
		do script launchCommand
	end tell
end run`
	mode := "set"
	if t.unset {
		mode = "unset"
	}
	return exec.Command("/usr/bin/osascript", "-e", start, t.cli, t.variable, t.dir, mode).Run()
}
