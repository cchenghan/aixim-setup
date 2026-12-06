package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"

	"aixim.local/setup/internal/clientconfig"
)

type clientInfo struct {
	ID           string                `json:"id"`
	Name         string                `json:"name"`
	Installed    bool                  `json:"installed"`
	CanRestore   bool                  `json:"canRestore"`
	CanConfigure bool                  `json:"canConfigure"`
	CanOpen      bool                  `json:"canOpen"`
	LaunchHint   string                `json:"launchHint,omitempty"`
	Location     clientconfig.Location `json:"location"`
}

type launchTarget struct {
	app, cli      string
	variable, dir string
	unset         bool
	appRunning    bool
}

func (t launchTarget) present() bool { return t.app != "" || t.cli != "" }

func localEnvironment() string {
	if runtime.GOOS == "linux" && (os.Getenv("WSL_DISTRO_NAME") != "" || os.Getenv("WSL_INTEROP") != "") {
		return "wsl"
	}
	return "native"
}

func localClients(store configuration) []clientInfo {
	result := []clientInfo{{ID: "codex", Name: "Codex"}, {ID: "claude", Name: "Claude Code"}}
	for i := range result {
		c := &result[i]
		detected := detectTarget(c.ID)
		c.Installed = detected.present()
		c.Location, c.CanRestore = store.Locate(c.ID)
		c.CanConfigure = configurable(c.Location, c.Installed)
		_, c.CanOpen, c.LaunchHint = prepareLaunch(c.ID, c.Location, detected)
	}
	return result
}

func configurable(location clientconfig.Location, installed bool) bool {
	return location.State == "ready" && location.TargetID != "" &&
		(installed || location.Exists || location.Confirmed || location.Source != "official_default")
}

func detectCLI(id string) string {
	if p, err := exec.LookPath(id); err == nil && filepath.IsAbs(p) {
		return p
	}
	home, _ := os.UserHomeDir()
	dirs := []string{}
	if home != "" {
		for _, sub := range []string{".local/bin", ".volta/bin", ".npm-global/bin"} {
			dirs = append(dirs, filepath.Join(home, filepath.FromSlash(sub)))
		}
	}
	names := []string{id}
	if runtime.GOOS == "windows" {
		for _, sub := range []struct{ env, dir string }{{"APPDATA", "npm"}, {"LOCALAPPDATA", "Volta/bin"}, {"ProgramFiles", "nodejs"}} {
			if dir := os.Getenv(sub.env); dir != "" {
				dirs = append(dirs, filepath.Join(dir, filepath.FromSlash(sub.dir)))
			}
		}
		names = []string{id + ".exe", id + ".cmd", id + ".bat"}
	} else {
		dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	for _, dir := range dirs {
		for _, name := range names {
			p := filepath.Join(dir, name)
			if back, err := exec.LookPath(p); err == nil && filepath.IsAbs(back) {
				return back
			}
		}
	}
	return ""
}

func openInstaller(client string) error {
	switch client {
	case "codex":
		return openDefault("https://developers.openai.com/codex/app/")
	case "claude":
		return openDefault("https://code.claude.com/docs/en/quickstart")
	default:
		return errNoClient
	}
}

func prepareLaunch(client string, target clientconfig.Location, found launchTarget) (launchTarget, bool, string) {
	if target.State != "ready" || target.Path == "" {
		return launchTarget{}, false, ""
	}
	variable := "CODEX_HOME"
	if client == "claude" {
		variable = "CLAUDE_CONFIG_DIR"
	}
	logicalDir := filepath.Dir(target.Path)
	dir := logicalDir
	if target.ResolvedPath != "" {
		dir = filepath.Dir(target.ResolvedPath)
	}
	if !found.present() {
		return launchTarget{}, false, "未检测到可直接启动的客户端。请在你平时使用的终端中以 " + variable +
			" 指向所选目录 " + dir + "，再启动客户端。"
	}
	custom := target.Source != "official_default"
	ambiguousDefault := !custom && target.Confirmed && slices.ContainsFunc(target.Candidates, func(c clientconfig.Candidate) bool {
		return c.Source != "official_default" && c.Path != target.Path
	})
	if found.app != "" && !custom && !ambiguousDefault && !found.appRunning {
		// Desktop launch is only known to follow the standard profile. It may
		// focus an already running instance, for which a relaunch is necessary.
		return launchTarget{app: found.app, cli: found.cli, variable: variable, dir: dir, unset: !target.Exists}, true,
			"如果桌面客户端仍使用旧配置，请退出客户端后按此用户环境重新打开。"
	}
	if found.cli == "" {
		if custom || ambiguousDefault {
			return launchTarget{}, false, "此桌面应用可能复用已有进程，无法保证它读取所选位置。请退出旧窗口，并在设置了 " +
				variable + " 为 " + dir + " 的环境中重新启动。"
		}
		if found.appRunning {
			return launchTarget{}, false, "客户端已在运行，无法验证该实例的配置目录。请退出客户端后，再从这个用户环境启动。"
		}
		return launchTarget{}, false, ""
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		return launchTarget{}, false, "请从客户端所在的终端以所选配置目录启动。"
	}
	if !custom && !target.Exists {
		return launchTarget{cli: found.cli, variable: variable, dir: dir, unset: true}, true, ""
	}
	if !custom && !ambiguousDefault {
		return launchTarget{cli: found.cli, variable: variable, dir: dir}, true, ""
	}
	return launchTarget{cli: found.cli, variable: variable, dir: dir}, true,
		"工具会从终端启动客户端，并将 " + variable + " 指向所选目录。"
}

func launchClient(client string, location clientconfig.Location) error {
	target, allowed, hint := prepareLaunch(client, location, detectTarget(client))
	if !allowed {
		if hint != "" {
			return errors.New(hint)
		}
		return errNoClient
	}
	return openTarget(target)
}
