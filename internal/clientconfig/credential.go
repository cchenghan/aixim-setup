package clientconfig

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// The client invokes these documented helpers with a path only. Their stdout
// is the client's private credential input and the installer never invokes it.
func credentialCommands(path string) (string, []any, string, error) {
	if runtime.GOOS != "windows" {
		const script = `[ "${ANTHROPIC_BASE_URL-}" = https://api.aixim.cc ] || exit 1; exec /bin/cat -- "$1"`
		return "/bin/cat", []any{"--", path},
			"/bin/sh -c " + shellQuote(script) + " aixim-credential " + shellQuote(path), nil
	}

	systemRoot := os.Getenv("SystemRoot")
	if !filepath.IsAbs(systemRoot) {
		return "", nil, "", errors.New("找不到 Windows 系统凭据读取程序")
	}
	powershell := filepath.Join(systemRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if strings.ContainsAny(powershell, "\"%\r\n") {
		return "", nil, "", errors.New("Windows 系统程序路径不可用于 Claude Code")
	}
	read := "$ErrorActionPreference='Stop'; [Console]::Write([IO.File]::ReadAllText('" + strings.ReplaceAll(path, "'", "''") + "'))"
	codexArgs := []any{"-NoProfile", "-NonInteractive", "-EncodedCommand", powershellArgument(read)}
	claudeCommand := "\"" + powershell + "\" -NoProfile -NonInteractive -EncodedCommand " +
		powershellArgument("if ($env:ANTHROPIC_BASE_URL -cne 'https://api.aixim.cc') { exit 1 }; "+read)
	return powershell, codexArgs, claudeCommand, nil
}

func powershellArgument(source string) string {
	units := utf16.Encode([]rune(source))
	raw := make([]byte, len(units)*2)
	for i, unit := range units {
		binary.LittleEndian.PutUint16(raw[2*i:], unit)
	}
	return base64.StdEncoding.EncodeToString(raw)
}
