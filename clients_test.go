package main

import (
	"path/filepath"
	"runtime"
	"testing"

	"aixim.local/setup/internal/clientconfig"
)

func TestConfiguredLocationAndLaunchAreIndependent(t *testing.T) {
	loc := clientconfig.Location{State: "ready", TargetID: "target", Source: "official_default"}
	if configurable(loc, false) {
		t.Fatal("empty unconfirmed default should offer client installation")
	}
	loc.Exists = true
	if !configurable(loc, false) {
		t.Fatal("an existing user file can be configured without finding the executable")
	}
	loc.Exists, loc.Confirmed = false, true
	if !configurable(loc, false) {
		t.Fatal("an explicitly confirmed root can be configured without finding the executable")
	}
}

func TestLauncherPlansConfirmedDirectoryAndRefusesUnknownDesktopEnvironment(t *testing.T) {
	logical, physical := t.TempDir(), t.TempDir()
	loc := clientconfig.Location{State: "ready", TargetID: "T", Exists: true, Source: "manual",
		Path: filepath.Join(logical, "config.toml"), ResolvedPath: filepath.Join(physical, "config.toml")}
	desktop := launchTarget{app: "APP"}
	if planned, ok, hint := prepareLaunch("codex", loc, desktop); ok || hint == "" || planned.present() {
		t.Fatal("a custom root must not open an unrelated desktop instance")
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		desktop.cli = "CLI"
		planned, ok, _ := prepareLaunch("codex", loc, desktop)
		if !ok || planned.cli != "CLI" || planned.app != "" || planned.variable != "CODEX_HOME" || planned.dir != physical || planned.unset {
			t.Fatalf("custom CLI does not start from the pinned real directory: %+v", planned)
		}
	}
	loc.Source = "official_default"
	loc.Confirmed = true
	loc.Candidates = []clientconfig.Candidate{
		{Source: "official_default", Path: loc.Path},
		{Source: "launchd", Path: filepath.Join(physical, "different", "config.toml")},
	}
	desktop.cli = ""
	if _, ok, hint := prepareLaunch("codex", loc, desktop); ok || hint == "" {
		t.Fatal("explicitly choosing the default must not inherit a conflicting launch environment")
	}
	loc.Candidates = nil
	desktop.appRunning = true
	if _, ok, hint := prepareLaunch("codex", loc, desktop); ok || hint == "" {
		t.Fatal("already running desktop cannot be assumed to have inherited the selected environment")
	}
}
