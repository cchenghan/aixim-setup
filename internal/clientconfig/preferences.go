package clientconfig

import (
	"os"
	"path/filepath"
)

type previousLocation struct {
	Path     string `json:"path"`
	Resolved string `json:"resolvedPath"`
}

func (s *Store) preferencePath(client string) string {
	if s.preferenceDir == "" {
		return ""
	}
	return filepath.Join(s.preferenceDir, client+"-location.json")
}

func (s *Store) previous(spec clientSpec) *choice {
	path := s.preferencePath(spec.id)
	if path == "" {
		return nil
	}
	parent, err := os.Lstat(filepath.Dir(path))
	if err != nil || !parent.IsDir() {
		return nil
	}
	var record previousLocation
	found, err := readRecord(path, &record)
	if err != nil || !found || record.Path == "" || record.Resolved == "" {
		return nil
	}
	c := inspect(spec, directoryDeclaration{
		Path: record.Path, Source: "previous", Evidence: "本机工具的上次成功应用记录",
	})
	if !c.Selectable || !c.CanRestore || !samePath(record.Resolved, c.ResolvedPath) {
		return nil
	}
	backup, err := c.toTarget(spec).loadBackup()
	if err != nil || backup == nil {
		return nil
	}
	return &c
}

func (s *Store) rememberPrevious(t target) {
	spec, err := specFor(t.client)
	if err != nil || samePath(t.guard.logical, filepath.Join(s.home, spec.defaultDir)) {
		return
	}
	s.updatePreference(t.client, true, func(path string) {
		_ = writeRecord(path, previousLocation{Path: t.guard.logical, Resolved: t.config})
	})
}

func (s *Store) forgetPrevious(t target) {
	s.updatePreference(t.client, false, func(path string) {
		var old previousLocation
		found, err := readRecord(path, &old)
		if err == nil && found && samePath(old.Path, t.guard.logical) && samePath(old.Resolved, t.config) {
			_ = removeFile(path)
		}
	})
}

// A remembered location is a convenience only. The completed configuration
// transaction remains successful if the per-user preference cannot be stored.
func (s *Store) updatePreference(client string, create bool, update func(string)) {
	path := s.preferencePath(client)
	if path == "" {
		return
	}
	if !create {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return
		}
	}
	dir := filepath.Dir(path)
	if err := ensurePrivateDir(dir); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, client+"-location.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	if grabLock(f) == nil {
		update(path)
	}
}
