package clientconfig

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDefaultAndExplicitMissingRoots(t *testing.T) {
	s := fixture(t)
	t.Setenv("CODEX_HOME", "")
	fromDefault, _ := s.Locate("codex")
	if fromDefault.State != "ready" || fromDefault.Source != "official_default" || fromDefault.Exists {
		t.Fatalf("fresh official default is not ready: %+v", fromDefault)
	}
	if _, err := os.Stat(filepath.Dir(fromDefault.Path)); !os.IsNotExist(err) {
		t.Fatal("discovery created a directory")
	}
	if err := s.ApplyAt("codex", fromDefault.TargetID, fixtureKey, "fixture-model"); err != nil {
		t.Fatal(err)
	}
	have, canRestore := s.Locate("codex")
	if !canRestore || !have.Exists || have.TargetID != fromDefault.TargetID {
		t.Fatalf("fresh default did not become the same confirmed file: %+v", have)
	}
	if err := s.RestoreAt("codex", have.TargetID); err != nil {
		t.Fatal(err)
	}

	missing := filepath.Join(s.home, "explicit-codex")
	t.Setenv("CODEX_HOME", missing)
	stale, _ := s.Locate("codex")
	if stale.State != "choose" || stale.TargetID != "" || !hasUnselectable(stale, missing) {
		t.Fatalf("a missing CODEX_HOME fell back silently: %+v", stale)
	}
	if err := s.ApplyAt("codex", have.TargetID, fixtureKey, "fixture-model"); err == nil {
		t.Fatal("stale default was writable")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("discovery created the explicit directory")
	}

	manual, _, err := s.Select("codex", "", filepath.Join(missing, "config.toml"), false)
	if err != nil || manual.State != "ready" || manual.Source != "manual" {
		t.Fatalf("a manually confirmed future root failed: %+v %v", manual, err)
	}
	if err := s.ApplyAt("codex", manual.TargetID, fixtureKey, "fixture-model"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(manual.Path); err != nil {
		t.Fatal(err)
	}
}

func hasUnselectable(loc Location, dir string) bool {
	for _, c := range loc.Candidates {
		if c.Path == filepath.Join(dir, "config.toml") && !c.Selectable {
			return true
		}
	}
	return false
}

func TestAmbiguousDiscoveryAndStaleCandidate(t *testing.T) {
	s := fixture(t)
	env := os.Getenv("CLAUDE_CONFIG_DIR")
	shell := filepath.Join(s.home, "shell")
	s.observe = func(variable, _ string) []directoryDeclaration {
		if variable == "CLAUDE_CONFIG_DIR" {
			return []directoryDeclaration{{Path: shell, Source: "shell", Evidence: "zsh startup"}}
		}
		return nil
	}
	loc, _ := s.Locate("claude")
	if loc.State != "choose" || loc.TargetID != "" || len(loc.Candidates) != 3 {
		t.Fatalf("GUI/terminal ambiguity was not exposed: %+v", loc)
	}
	oldChoice := loc.Candidates[1].ID
	shell = filepath.Join(s.home, "other-shell")
	if _, _, err := s.Select("claude", oldChoice, "", false); err == nil {
		t.Fatal("stale candidate selected another path")
	}
	loc, _ = s.Locate("claude")
	spec, _, err := s.Select("claude", loc.Candidates[1].ID, "", false)
	if err != nil || spec.Path != filepath.Join(shell, "settings.json") {
		t.Fatalf("wrong chosen Claude file: %+v %v", spec, err)
	}
	if err := s.ApplyAt("claude", spec.TargetID, fixtureKey, fixtureModel); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(env, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("preexisting process directory was modified")
	}
	if err := s.RestoreAt("claude", spec.TargetID); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidCoverageNeverUsesWorkingDirectory(t *testing.T) {
	s := fixture(t)
	t.Setenv("CODEX_HOME", "relative/path")
	for _, path := range []string{".", "../outside", "relative/path", filepath.Join(s.home, "wrong-file.json")} {
		if _, _, err := s.Select("codex", "", path, false); err == nil {
			t.Errorf("accepted invalid manual path %q", path)
		}
	}
	loc, _ := s.Locate("codex")
	if loc.TargetID != "" || loc.State != "choose" {
		t.Fatalf("bad declaration silently redirected: %+v", loc)
	}
}

func TestDirectoryLinkRetargetAndFileLinkAreNotWritten(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file links may require privileges in Windows test runners")
	}
	s := fixture(t)
	a := filepath.Join(s.home, "first")
	b := filepath.Join(s.home, "second")
	pathA := filepath.Join(a, "settings.json")
	pathB := filepath.Join(b, "settings.json")
	originalA := seed(t, pathA, "{\"original\": \"a\"}\n")
	originalB := seed(t, pathB, "{\"original\": \"b\"}\n")
	link := filepath.Join(s.home, "active")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", link)
	loc, _ := s.Locate("claude")
	if loc.Path != filepath.Join(link, "settings.json") || loc.ResolvedPath != filepath.Join(s.home, "first", "settings.json") {
		resolved, _ := filepath.EvalSymlinks(pathA)
		if loc.Path != filepath.Join(link, "settings.json") || loc.ResolvedPath != resolved {
			t.Fatalf("unexpected logical or resolved path: %+v", loc)
		}
	}
	if err := s.ApplyAt("claude", loc.TargetID, fixtureKey, fixtureModel); err != nil {
		t.Fatal(err)
	}
	appliedA := read(t, pathA)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(b, link); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreAt("claude", loc.TargetID); err == nil {
		t.Fatal("old restore followed the retargeted link")
	}
	if !read(t, pathA).equal(appliedA) || !read(t, pathB).equal(originalB) {
		t.Fatal("stale restore modified one of the directories")
	}
	aLoc, _, err := s.Select("claude", "", pathA, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreAt("claude", aLoc.TargetID); err != nil || !read(t, pathA).equal(originalA) {
		t.Fatalf("explicit original target did not restore: %v", err)
	}
	fake := filepath.Join(s.home, "file-link")
	if err := os.Mkdir(fake, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(pathB, filepath.Join(fake, "settings.json")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Select("claude", "", fake, false); err == nil || !strings.Contains(err.Error(), "链接") {
		t.Fatalf("file symlink was not explicitly rejected: %v", err)
	}
}

func TestDamagedConfigurationCannotPassManualConfirmation(t *testing.T) {
	s := fixture(t)
	bad := filepath.Join(s.home, "bad-claude", "settings.json")
	original := seed(t, bad, "malformed")
	if _, _, err := s.Select("claude", "", bad, false); err == nil {
		t.Fatal("malformed user configuration passed preflight")
	}
	if !read(t, bad).equal(original) {
		t.Fatal("preflight mutated malformed bytes")
	}
}

func TestPreviousCustomBackupReappearsAfterReopening(t *testing.T) {
	s := fixture(t)
	t.Setenv("CODEX_HOME", "")
	// The first directory can have its own legitimate backup.
	defaultFile, _ := s.Locate("codex")
	if err := s.ApplyAt("codex", defaultFile.TargetID, fixtureKey, "default-model"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.preferenceDir); !os.IsNotExist(err) {
		t.Fatal("default apply unexpectedly wrote path preferences")
	}
	pathB := filepath.Join(s.home, "non-default", "config.toml")
	oldB := seed(t, pathB, "model = \"before\"\n")
	custom, _, err := s.Select("codex", "", pathB, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyAt("codex", custom.TargetID, fixtureKey, "custom-model"); err != nil {
		t.Fatal(err)
	}
	pref := read(t, s.preferencePath("codex"))
	if !pref.Exists || strings.Contains(string(pref.Data), fixtureKey) {
		t.Fatal("path preference missing or contains a credential")
	}
	reopened := mustStore(t)
	discovery, _ := reopened.Locate("codex")
	if discovery.State != "choose" || discovery.TargetID != "" {
		t.Fatalf("reopening chose a different restore point automatically: %+v", discovery)
	}
	var prior Candidate
	for _, c := range discovery.Candidates {
		if c.Source == "previous" {
			prior = c
		}
	}
	if prior.Path != pathB || !prior.CanRestore {
		t.Fatalf("the last valid custom restore point is missing: %+v", prior)
	}
	selected, canRestore, err := reopened.Select("codex", prior.ID, "", false)
	if err != nil || !canRestore {
		t.Fatalf("cannot confirm prior custom target: %v", err)
	}
	if err := reopened.RestoreAt("codex", selected.TargetID); err != nil {
		t.Fatal(err)
	}
	if !read(t, pathB).equal(oldB) || read(t, reopened.preferencePath("codex")).Exists {
		t.Fatal("custom restore did not restore the exact file and clear the preference")
	}
	again := mustStore(t)
	auto, canRestore := again.Locate("codex")
	if auto.Path != defaultFile.Path || !canRestore {
		t.Fatal("the separate default restore point was not preserved")
	}
}

func TestNewDirectoryIdentityPinsAfterFirstApply(t *testing.T) {
	s := fixture(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	first, _ := s.Locate("claude")
	if err := s.ApplyAt("claude", first.TargetID, fixtureKey, fixtureModel); err != nil {
		t.Fatal(err)
	}
	if fresh, _ := s.Locate("claude"); fresh.TargetID != first.TargetID {
		t.Fatal("the same target changed during first application")
	}
	dir := filepath.Dir(first.Path)
	if err := os.Rename(dir, dir+"-original"); err != nil {
		t.Fatal(err)
	}
	other := seed(t, first.Path, "{\"manual_edit\": true}\n")
	if err := s.ApplyAt("claude", first.TargetID, fixtureKey, fixtureModel); err == nil {
		t.Fatal("replaced directory identity reused the prior confirmation")
	}
	if !read(t, first.Path).equal(other) {
		t.Fatal("the replacement directory was altered")
	}
}

func TestLegacyUnboundBackupStillRestoresConfirmedDirectory(t *testing.T) {
	s := fixture(t)
	loc, _ := s.Locate("codex")
	original := seed(t, loc.Path, "# legacy original\nmodel = \"before\"\n")
	if err := s.ApplyAt("codex", loc.TargetID, fixtureKey, "fixture-model"); err != nil {
		t.Fatal(err)
	}
	target, err := s.target("codex")
	if err != nil {
		t.Fatal(err)
	}
	record, err := target.loadBackup()
	if err != nil || record == nil {
		t.Fatalf("fixture setup: %v", err)
	}
	record.Config = ""
	if err := writeRecord(target.backupPath(), record); err != nil {
		t.Fatal(err)
	}
	reopened := mustStore(t)
	current, canRestore := reopened.Locate("codex")
	if !canRestore {
		t.Fatal("v0.1 restore point was not recognized")
	}
	if err := reopened.RestoreAt("codex", current.TargetID); err != nil || !read(t, loc.Path).equal(original) {
		t.Fatalf("v0.1 restore failed: %v", err)
	}
}
