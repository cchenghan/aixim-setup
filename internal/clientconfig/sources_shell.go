//go:build !windows

package clientconfig

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

var fishSetPattern = regexp.MustCompile(`^set[\t ]+-([A-Za-z]+)[\t ]+([A-Za-z_][A-Za-z0-9_]*)(?:[\t ]+(.*))?$`)

var shellStartupFiles = []string{
	".zshenv",
	".zprofile",
	".zshrc",
	".zlogin",
	".bash_profile",
	".bash_login",
	".profile",
	".bashrc",
	filepath.Join(".config", "fish", "config.fish"),
}

func shellDirectoryDeclarations(variable, home string) []directoryDeclaration {
	if !validDirectoryVariable(variable) || !filepath.IsAbs(home) {
		return nil
	}

	declarations := make([]directoryDeclaration, 0, 2)
	for _, relative := range shellStartupFiles {
		path := homeFilePath(home, relative)
		_, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			declarations = append(declarations, unresolvedShellDeclaration(path))
			continue
		}
		file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			declarations = append(declarations, unresolvedShellDeclaration(path))
			continue
		}
		openedInfo, err := file.Stat()
		if err != nil || !openedInfo.Mode().IsRegular() {
			_ = file.Close()
			declarations = append(declarations, unresolvedShellDeclaration(path))
			continue
		}

		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		lineNumber := 0
		fishFile := filepath.Base(path) == "config.fish" && strings.Contains(filepath.ToSlash(path), "/fish/")
		for scanner.Scan() {
			lineNumber++
			var raw string
			var matched bool
			if fishFile {
				raw, matched = fishAssignmentValue(scanner.Text(), variable)
			} else {
				raw, matched = posixAssignmentValue(scanner.Text(), variable)
			}
			if !matched {
				continue
			}
			resolved, ok := resolveShellDirectoryValue(raw, home)
			declaration := directoryDeclaration{
				Source:   "shell",
				Evidence: path + ":" + strconv.Itoa(lineNumber),
			}
			if ok {
				declaration.Path = resolved
			}
			declarations = append(declarations, declaration)
		}
		if scanner.Err() != nil {
			declarations = append(declarations, unresolvedShellDeclaration(path))
		}
		_ = file.Close()
	}
	return declarations
}

func posixAssignmentValue(line, variable string) (string, bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", false
	}
	for _, prefix := range []string{"export ", "export\t", "typeset -gx ", "typeset -gx\t", "declare -gx ", "declare -gx\t"} {
		if strings.HasPrefix(line, prefix) {
			line = strings.TrimSpace(strings.TrimPrefix(line, prefix))
			break
		}
	}
	name, value, found := strings.Cut(line, "=")
	if !found || strings.TrimSpace(name) != variable {
		return "", false
	}
	return value, true
}

func fishAssignmentValue(line, variable string) (string, bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", false
	}
	match := fishSetPattern.FindStringSubmatch(line)
	if len(match) == 0 || match[2] != variable {
		return "", false
	}
	flags := match[1]
	if !strings.Contains(flags, "x") || (!strings.Contains(flags, "g") && !strings.Contains(flags, "U")) {
		return "", false
	}
	return match[3], true
}

func resolveShellDirectoryValue(raw, home string) (string, bool) {
	value, quote, ok := parseShellWord(raw)
	if !ok || value == "" {
		return "", false
	}
	if quote != '\'' {
		if quote != 0 && strings.HasPrefix(value, "~") {
			return "", false
		}
		if homeToken, found := shellHomePrefix(value); found {
			if !filepath.IsAbs(home) {
				return "", false
			}
			value = home + homeToken
		}
	}
	if strings.ContainsAny(value, "$~`\\;|&<>") || !filepath.IsAbs(value) || containsUnixParentSegment(value) || strings.ContainsAny(value, "\x00\r\n") {
		return "", false
	}
	return value, true
}

// parseShellWord returns the single literal shell word in an assignment.
// Backslash escapes and command syntax are intentionally outside the supported subset.
func parseShellWord(raw string) (value string, quote byte, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", 0, false
	}
	if raw[0] == '\'' || raw[0] == '"' {
		quote = raw[0]
		if strings.ContainsRune(raw, '\\') {
			return "", quote, false
		}
		closing := strings.IndexByte(raw[1:], quote)
		if closing < 0 {
			return "", quote, false
		}
		closing++
		remainder := strings.TrimSpace(raw[closing+1:])
		if remainder != "" && !strings.HasPrefix(remainder, "#") {
			return "", quote, false
		}
		return raw[1:closing], quote, true
	}
	if index := strings.Index(raw, " #"); index >= 0 {
		raw = strings.TrimSpace(raw[:index])
	}
	if raw == "" || strings.ContainsAny(raw, " \t\r\n\\`|;&<>") {
		return "", 0, false
	}
	return raw, 0, true
}

func shellHomePrefix(value string) (string, bool) {
	for _, prefix := range []string{"${HOME}", "$HOME"} {
		if value == prefix {
			return "", true
		}
		if strings.HasPrefix(value, prefix+"/") {
			return strings.TrimPrefix(value, prefix), true
		}
	}
	if value == "~" {
		return "", true
	}
	if strings.HasPrefix(value, "~/") {
		return strings.TrimPrefix(value, "~"), true
	}
	if strings.HasPrefix(value, "~") {
		return "", false
	}
	return "", false
}

func containsUnixParentSegment(value string) bool {
	for _, part := range strings.Split(value, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

func homeFilePath(home, relative string) string {
	if strings.HasSuffix(home, string(os.PathSeparator)) {
		return home + relative
	}
	return home + string(os.PathSeparator) + relative
}

func unresolvedShellDeclaration(path string) directoryDeclaration {
	return directoryDeclaration{Source: "shell", Evidence: path + ":unresolved"}
}

func shellEvidence(path string, line int) string {
	return fmt.Sprintf("%s:%d", path, line)
}
