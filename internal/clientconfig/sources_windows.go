//go:build windows

package clientconfig

import (
	"errors"
	"os"

	"golang.org/x/sys/windows/registry"
)

func extraDirectories(variable, home string) []directoryDeclaration {
	if !validDirectoryVariable(variable) {
		return nil
	}
	if declaration, ok := windowsUserDirectoryDeclaration(variable, home); ok {
		return []directoryDeclaration{declaration}
	}
	return nil
}

func windowsUserDirectoryDeclaration(variable, home string) (directoryDeclaration, bool) {
	if !validDirectoryVariable(variable) {
		return directoryDeclaration{}, false
	}
	declaration := directoryDeclaration{
		Source:   "windows_user",
		Evidence: `HKCU\Environment\` + variable,
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return directoryDeclaration{}, false
		}
		return declaration, true
	}
	defer key.Close()
	value, valueType, err := key.GetStringValue(variable)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return directoryDeclaration{}, false
		}
		return declaration, true
	}
	if info, statErr := os.Stat(home); statErr != nil || !info.IsDir() {
		home = ""
	}
	if path, ok := resolveWindowsRegistryDirectory(value, valueType, home); ok {
		declaration.Path = path
	}
	return declaration, true
}
