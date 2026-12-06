//go:build darwin

package clientconfig

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const launchctlOutputLimit = 4096

type launchctlEnvLookup func(variable string) (string, error)

var errLaunchdVariableNotSet = errors.New("launchd variable is not set")

type launchctlOutput struct{ bytes.Buffer }

func (b *launchctlOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > launchctlOutputLimit {
		return 0, errors.New("launchctl output too large")
	}
	return b.Buffer.Write(p)
}

func extraDirectories(variable, home string) []directoryDeclaration {
	return extraDirectoriesDarwinWithLookup(variable, home, launchctlGetenv)
}

func extraDirectoriesDarwinWithLookup(variable, home string, lookup launchctlEnvLookup) []directoryDeclaration {
	if !validDirectoryVariable(variable) {
		return nil
	}
	declarations := make([]directoryDeclaration, 0, 4)
	if declaration, ok := launchdDirectoryDeclaration(variable, lookup); ok {
		declarations = append(declarations, declaration)
	}
	return append(declarations, shellDirectoryDeclarations(variable, home)...)
}

func launchdDirectoryDeclaration(variable string, lookup launchctlEnvLookup) (directoryDeclaration, bool) {
	if !validDirectoryVariable(variable) || lookup == nil {
		return directoryDeclaration{}, false
	}
	value, err := lookup(variable)
	if errors.Is(err, errLaunchdVariableNotSet) || err == nil && value == "" {
		return directoryDeclaration{}, false
	}
	declaration := directoryDeclaration{Source: "launchd", Evidence: "launchctl getenv " + variable}
	if err != nil {
		return declaration, true
	}
	if filepath.IsAbs(value) && !containsUnixParentSegment(value) && !strings.ContainsAny(value, "\x00\r\n") {
		declaration.Path = value
	}
	return declaration, true
}

func launchctlGetenv(variable string) (string, error) {
	if !validDirectoryVariable(variable) {
		return "", errors.New("invalid environment variable name")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "/bin/launchctl", "getenv", variable)
	var output launchctlOutput
	command.Stdout = &output
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", errLaunchdVariableNotSet
		}
		return "", err
	}
	value := strings.TrimSuffix(output.String(), "\n")
	value = strings.TrimSuffix(value, "\r")
	return value, nil
}
