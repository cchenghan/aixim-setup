//go:build !windows

package clientconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestShellDirectoryDeclarationsIsolatedHomeAndHideValues(t *testing.T) {
	home := t.TempDir()
	dotfiles := filepath.Join(home, "dotfiles")
	if err := os.MkdirAll(filepath.Join(home, ".config", "fish"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dotfiles, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".zshenv"), "export CODEX_HOME=\"$HOME/.codex profile\"\nexport CODEX_HOME=$(printf PRIVATE_VALUE)\nexport OTHER_SECRET=PRIVATE_VALUE\n")
	write(filepath.Join(dotfiles, "zshrc"), "export CODEX_HOME=/tmp/from-dotfiles\n")
	if err := os.Symlink(filepath.Join(dotfiles, "zshrc"), filepath.Join(home, ".zshrc")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(home, ".bash_profile"), "CLAUDE_CONFIG_DIR=/tmp/one/../two\n")
	write(filepath.Join(home, ".config", "fish", "config.fish"), "set -gx CLAUDE_CONFIG_DIR \"$XDG_CONFIG_HOME/claude\"\nset -gx OTHER_SECRET PRIVATE_VALUE\n")

	codex := shellDirectoryDeclarations("CODEX_HOME", home)
	if len(codex) != 3 {
		t.Fatalf("got %d declarations for CODEX_HOME, want static zsh, dynamic zsh, symlinked zshrc", len(codex))
	}
	if codex[0].Path != filepath.Join(home, ".codex profile") || codex[0].Source != "shell" {
		t.Fatalf("unexpected static zsh declaration: %+v", codex[0])
	}
	if codex[1].Path != "" || !strings.HasSuffix(codex[1].Evidence, ".zshenv:2") {
		t.Fatalf("dynamic assignment must remain unknown and identify only its source line: %+v", codex[1])
	}
	if codex[2].Path != "/tmp/from-dotfiles" || !strings.HasSuffix(codex[2].Evidence, ".zshrc:1") {
		t.Fatalf("regular-file symlink declaration was not read from the named startup path: %+v", codex[2])
	}

	claude := shellDirectoryDeclarations("CLAUDE_CONFIG_DIR", home)
	if len(claude) != 2 || claude[0].Path != "" || claude[1].Path != "" {
		t.Fatalf("dot-dot and non-HOME fish interpolation must be unknown: %+v", claude)
	}
	encoded, err := json.Marshal(append(codex, claude...))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "PRIVATE_VALUE") || strings.Contains(string(encoded), "XDG_CONFIG_HOME") {
		t.Fatalf("declaration evidence leaked assignment content: %s", encoded)
	}
}

func TestShellDirectoryDeclarationsDoNotOpenNamedPipe(t *testing.T) {
	home := t.TempDir()
	pipe := filepath.Join(home, ".bashrc")
	if err := syscall.Mkfifo(pipe, 0600); err != nil {
		t.Skipf("named pipe fixture unavailable: %v", err)
	}
	declarations := shellDirectoryDeclarations("CODEX_HOME", home)
	if len(declarations) != 1 || declarations[0].Path != "" || declarations[0].Source != "shell" {
		t.Fatalf("non-regular startup source should remain unresolved: %+v", declarations)
	}
	if !strings.HasSuffix(declarations[0].Evidence, ".bashrc:unresolved") {
		t.Fatalf("unexpected unresolved evidence: %q", declarations[0].Evidence)
	}
}

func TestResolveShellDirectoryValueSafeSubset(t *testing.T) {
	home := "/tmp/aixim-test-home"
	tests := []struct {
		name  string
		raw   string
		want  string
		valid bool
	}{
		{name: "quoted HOME interpolation", raw: `"$HOME/.codex"`, want: home + "/.codex", valid: true},
		{name: "unquoted tilde", raw: "~/claude", want: home + "/claude", valid: true},
		{name: "double quoted tilde is literal", raw: `"~/claude"`},
		{name: "command substitution", raw: "$(printf path)"},
		{name: "other variable", raw: "$XDG_CONFIG_HOME/codex"},
		{name: "parent segment", raw: "/tmp/a/../b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, valid := resolveShellDirectoryValue(tt.raw, home)
			if valid != tt.valid || got != tt.want {
				t.Fatalf("resolveShellDirectoryValue(%q) = (%q, %v), want (%q, %v)", tt.raw, got, valid, tt.want, tt.valid)
			}
		})
	}
}

