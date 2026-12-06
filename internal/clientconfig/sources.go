package clientconfig

import (
	"regexp"
	"strings"
)

type directoryDeclaration struct {
	Path     string
	Source   string
	Evidence string
}

var directoryVariablePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

const (
	windowsRegistryString       = 1
	windowsRegistryExpandString = 2
)

func validDirectoryVariable(variable string) bool {
	return directoryVariablePattern.MatchString(variable)
}

// normalizeWindowsAbsolutePath is intentionally independent of the host OS so
// the registry expansion rules can be unit tested on non-Windows builders.
func normalizeWindowsAbsolutePath(value string) (string, bool) {
	if value == "" || strings.TrimSpace(value) != value || len(value) < 3 || !isASCIILetter(value[0]) || value[1] != ':' ||
		(value[2] != '\\' && value[2] != '/') || strings.ContainsAny(value, "\x00\r\n") {
		return "", false
	}
	if strings.ContainsAny(value[2:], `:<>"|?*`) {
		return "", false
	}
	for _, part := range strings.FieldsFunc(value[3:], func(r rune) bool { return r == '\\' || r == '/' }) {
		if part == ".." {
			return "", false
		}
	}
	return value, true
}

func isASCIILetter(value byte) bool {
	return value >= 'A' && value <= 'Z' || value >= 'a' && value <= 'z'
}

// resolveWindowsRegistryDirectory expands only the current user's profile
// token. All other registry expansions remain explicitly unresolved.
func resolveWindowsRegistryDirectory(value string, valueType uint32, home string) (string, bool) {
	switch valueType {
	case windowsRegistryString:
		if strings.Contains(value, "%") {
			return "", false
		}
	case windowsRegistryExpandString:
		lower := strings.ToLower(value)
		if strings.Contains(lower, "%userprofile%") {
			profile, ok := normalizeWindowsAbsolutePath(home)
			if !ok {
				return "", false
			}
			value = replaceFold(value, "%userprofile%", profile)
		}
		if strings.Contains(value, "%") {
			return "", false
		}
	default:
		return "", false
	}
	return normalizeWindowsAbsolutePath(value)
}

func replaceFold(value, old, replacement string) string {
	lowerValue, lowerOld := strings.ToLower(value), strings.ToLower(old)
	var out strings.Builder
	for {
		index := strings.Index(lowerValue, lowerOld)
		if index < 0 {
			out.WriteString(value)
			return out.String()
		}
		out.WriteString(value[:index])
		out.WriteString(replacement)
		value = value[index+len(old):]
		lowerValue = lowerValue[index+len(old):]
	}
}
