//go:build darwin

package clientconfig

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtraDirectoriesDarwinUsesInjectedLaunchctlSource(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".zshenv"), []byte("export CODEX_HOME=\"$HOME/.codex\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	launchdPath := filepath.Join(home, "LaunchdCodex")
	calledWith := ""
	declarations := extraDirectoriesDarwinWithLookup("CODEX_HOME", home, func(variable string) (string, error) {
		calledWith = variable
		return launchdPath, nil
	})
	if calledWith != "CODEX_HOME" || len(declarations) != 2 {
		t.Fatalf("unexpected launchctl lookup/result: called=%q declarations=%+v", calledWith, declarations)
	}
	if declarations[0].Source != "launchd" || declarations[0].Path != launchdPath || declarations[0].Evidence != "launchctl getenv CODEX_HOME" {
		t.Fatalf("unexpected launchd declaration: %+v", declarations[0])
	}
	if declarations[1].Source != "shell" || declarations[1].Path != filepath.Join(home, ".codex") {
		t.Fatalf("unexpected shell declaration: %+v", declarations[1])
	}
	for _, declaration := range declarations {
		if strings.Contains(declaration.Evidence, launchdPath) {
			t.Fatalf("Evidence must identify the source without copying its value: %+v", declaration)
		}
	}
}

func TestLaunchdLookupFailureIsUnknownButUnsetIsAbsent(t *testing.T) {
	if declaration, ok := launchdDirectoryDeclaration("CODEX_HOME", func(string) (string, error) {
		return "", errors.New("launchctl timed out")
	}); !ok || declaration.Path != "" || declaration.Source != "launchd" {
		t.Fatalf("unreadable launchd source should be explicit unknown evidence: %+v ok=%v", declaration, ok)
	}
	if _, ok := launchdDirectoryDeclaration("CODEX_HOME", func(string) (string, error) {
		return "", errLaunchdVariableNotSet
	}); ok {
		t.Fatal("an explicitly unset launchd variable should not produce a declaration")
	}
}
