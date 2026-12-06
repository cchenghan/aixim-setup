package clientconfig

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
)

type document struct {
	Exists bool   `json:"exists"`
	Data   []byte `json:"data,omitempty"`
}

func (d document) equal(other document) bool {
	return d.Exists == other.Exists && bytes.Equal(d.Data, other.Data)
}

type backup struct {
	Original document `json:"original"`
	Applied  document `json:"applied"`
	Token    string   `json:"token"`
	Config   string   `json:"config,omitempty"`
}

type pendingChange struct {
	Before   document `json:"before"`
	After    document `json:"after"`
	Next     *backup  `json:"next"`
	OldToken string   `json:"old_token,omitempty"`
	NewToken string   `json:"new_token,omitempty"`
	Config   string   `json:"config,omitempty"`
}

var tokenName = regexp.MustCompile("^token-[0-9a-f]{32}$")

func (t target) backupPath() string  { return filepath.Join(t.state, t.client+".backup.json") }
func (t target) journalPath() string { return filepath.Join(t.state, t.client+".pending.json") }

func (s *Store) HasBackup(client string) bool {
	_, available := s.Locate(client)
	return available
}

func (t target) hasBackup() bool {
	for _, path := range []string{t.backupPath(), t.journalPath()} {
		info, err := os.Lstat(path)
		if err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

func (s *Store) Apply(client, key, model string) error {
	return s.apply(client, "", key, model)
}

func (s *Store) ApplyAt(client, targetID, key, model string) error {
	if targetID == "" {
		return errors.New("请先确认客户端配置位置。")
	}
	return s.apply(client, targetID, key, model)
}

func (s *Store) apply(client, targetID, key, model string) error {
	t, err := s.resolve(client, targetID)
	if err != nil {
		return err
	}
	if len(key) > 2048 || !validKey.MatchString(key) {
		return errors.New("AIXIM 密钥格式无效")
	}
	if !validModel.MatchString(model) {
		return errors.New("模型 ID 格式无效")
	}
	if err := t.checkLaunchEnv(model); err != nil {
		return err
	}
	err = t.locked(func(t target) error {
		current, err := readDocument(t.config)
		if err != nil {
			return err
		}
		values, err := t.decode(current)
		if err != nil {
			return err
		}
		if err := t.validateParent(values); err != nil {
			return err
		}
		saved, err := t.loadBackup()
		if err != nil {
			return err
		}

		original := current
		var oldToken string
		if saved == nil {
			if client == "codex" && (field{"model_providers", providerID}).lookup(values).present {
				return errors.New("Codex 已有同名 AIXIM 配置，无法安全合并")
			}
		} else {
			if err := t.checkFields(values, saved.Applied, saved.Original, false); err != nil {
				return err
			}
			original = saved.Original
			oldToken = saved.Token
		}

		nextToken, err := t.selectToken(oldToken, key)
		if err != nil {
			return err
		}
		if err := t.configure(values, model, filepath.Join(t.state, nextToken)); err != nil {
			return err
		}
		next, err := t.encode(values)
		if err != nil {
			return err
		}
		if current.equal(next) && nextToken == oldToken {
			return nil
		}
		change := pendingChange{Before: current, After: next, Next: &backup{Original: original, Applied: next, Token: nextToken, Config: t.config}, OldToken: oldToken, NewToken: nextToken}
		return t.commit(change, key)
	})
	if err == nil {
		s.rememberPrevious(t)
	}
	return err
}

func (s *Store) Restore(client string) error {
	return s.restore(client, "")
}

func (s *Store) RestoreAt(client, targetID string) error {
	if targetID == "" {
		return errors.New("请先确认客户端配置位置。")
	}
	return s.restore(client, targetID)
}

func (s *Store) restore(client, targetID string) error {
	t, err := s.resolve(client, targetID)
	if err != nil {
		return err
	}
	if !t.hasBackup() {
		return errors.New("没有可恢复的客户端配置")
	}
	err = t.locked(func(t target) error {
		saved, err := t.loadBackup()
		if err != nil {
			return err
		}
		if saved == nil {
			return nil // Recovering a restored configuration can finish an interrupted cleanup.
		}
		current, err := readDocument(t.config)
		if err != nil {
			return err
		}
		next, err := t.restoreDocument(current, *saved)
		if err != nil {
			return err
		}
		return t.commit(pendingChange{Before: current, After: next, OldToken: saved.Token}, "")
	})
	if err == nil {
		s.forgetPrevious(t)
	}
	return err
}

func (t target) checkFields(current config, appliedDoc, originalDoc document, restoring bool) error {
	applied, err := t.decode(appliedDoc)
	if err != nil {
		return err
	}
	original, err := t.decode(originalDoc)
	if err != nil {
		return err
	}
	for _, f := range t.fields() {
		now := f.lookup(current)
		if reflect.DeepEqual(now, f.lookup(applied)) || restoring && reflect.DeepEqual(now, f.lookup(original)) {
			continue
		}
		return fmt.Errorf("配置字段 %s 已被其他程序修改，请先核对该字段；未覆盖现有配置", f.label())
	}
	return nil
}

func (t target) restoreDocument(current document, saved backup) (document, error) {
	if current.equal(saved.Original) {
		return saved.Original, nil
	}
	if !current.Exists {
		return document{}, errors.New("客户端配置已被移走，请先核对文件位置")
	}
	c, err := t.decode(current)
	if err != nil {
		return document{}, err
	}
	if err := t.validateParent(c); err != nil {
		return document{}, err
	}
	if err := t.checkFields(c, saved.Applied, saved.Original, true); err != nil {
		return document{}, err
	}
	original, err := t.decode(saved.Original)
	if err != nil {
		return document{}, err
	}
	for _, f := range t.fields() {
		if err := f.put(c, f.lookup(original)); err != nil {
			return document{}, err
		}
	}
	parent := "model_providers"
	if t.client == "claude" {
		parent = "env"
	}
	if obj, _ := c[parent].(map[string]any); len(obj) == 0 {
		if _, existed := original[parent]; !existed {
			delete(c, parent)
		}
	}
	if reflect.DeepEqual(c, original) {
		return saved.Original, nil
	}
	return t.encode(c)
}

func (t target) selectToken(previous, key string) (string, error) {
	if previous != "" {
		current, err := readDocument(filepath.Join(t.state, previous))
		if err != nil {
			return "", err
		}
		if current.Exists && string(current.Data) == key {
			return previous, nil
		}
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", errors.New("无法创建本机凭据")
	}
	return "token-" + hex.EncodeToString(id[:]), nil
}

func (t target) loadBackup() (*backup, error) {
	var saved backup
	found, err := readRecord(t.backupPath(), &saved)
	if !found || err != nil {
		return nil, err
	}
	if !tokenName.MatchString(saved.Token) || !saved.Applied.Exists || saved.Config != "" && !samePath(saved.Config, t.config) {
		return nil, errors.New("配置恢复记录无效，已保留文件")
	}
	return &saved, nil
}

func (t target) verifyPath() error {
	fresh, err := inspectDirectory(t.guard.logical)
	if err != nil || !t.guard.sameAs(fresh) {
		return errors.New(pathChanged)
	}
	for _, name := range []string{t.config, t.state} {
		info, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || name == t.config && !info.Mode().IsRegular() || name == t.state && !info.IsDir() {
			return errors.New(pathChanged)
		}
	}
	return nil
}

func (t target) locked(run func(target) error) error {
	if err := t.verifyPath(); err != nil {
		return err
	}
	if err := ensurePrivateDir(t.state); err != nil {
		return err
	}
	lockPath := filepath.Join(t.state, t.client+".lock")
	if info, err := os.Lstat(lockPath); err == nil && !info.Mode().IsRegular() || err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("客户端配置写入锁不是普通文件")
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return errors.New("无法打开客户端配置写入锁")
	}
	defer f.Close()
	if err := grabLock(f); err != nil {
		return errors.New("另一项客户端配置操作正在进行，请稍后重试")
	}
	if err := t.verifyPath(); err != nil {
		return err
	}
	fresh, err := inspectDirectory(t.guard.logical)
	if err != nil || !t.guard.sameAs(fresh) {
		return errors.New(pathChanged)
	}
	t.guard = fresh
	if err := t.recoverChange(); err != nil {
		return err
	}
	return run(t)
}

func (t target) commit(change pendingChange, key string) error {
	if err := t.verifyPath(); err != nil {
		return err
	}
	change.Config = t.config
	if err := writeRecord(t.journalPath(), change); err != nil {
		return err
	}
	if change.NewToken != "" && change.NewToken != change.OldToken {
		path := filepath.Join(t.state, change.NewToken)
		if err := writeDocument(path, document{true, []byte(key)}); err != nil {
			return err
		}
	}
	now, err := readDocument(t.config)
	if err != nil {
		return err
	}
	if !now.equal(change.Before) {
		if change.NewToken != change.OldToken {
			if err := t.dropToken(change.NewToken); err != nil {
				return err
			}
		}
		if err := removeFile(t.journalPath()); err != nil {
			return err
		}
		return errors.New("客户端配置刚被修改，已保留新的内容；请重新核对后重试")
	}
	if err := t.verifyPath(); err != nil {
		return err
	}
	if err := writeDocument(t.config, change.After); err != nil {
		return err
	}
	return t.recoverChange()
}

// The journal is durable before the client file changes. With the old client
// file present, discard the staged token. With the new file present, finish
// committing its restore record; readers always see a complete configuration.
func (t target) recoverChange() error {
	var change pendingChange
	found, err := readRecord(t.journalPath(), &change)
	if !found || err != nil {
		return err
	}
	if change.Config != "" && !samePath(change.Config, t.config) ||
		change.Next != nil && change.Next.Config != "" && !samePath(change.Next.Config, t.config) {
		return errors.New("配置恢复记录属于其他路径，已保留原文件")
	}
	for _, name := range []string{change.OldToken, change.NewToken} {
		if name != "" && !tokenName.MatchString(name) {
			return errors.New("客户端配置写入记录无效，已保留文件")
		}
	}
	if change.Next != nil && (change.NewToken == "" || change.Next.Token != change.NewToken || !change.Next.Applied.equal(change.After)) {
		return errors.New("客户端配置写入记录不一致，已保留文件")
	}
	now, err := readDocument(t.config)
	if err != nil {
		return err
	}
	switch {
	case now.equal(change.After):
		if change.Next == nil {
			err = removeFile(t.backupPath())
		} else {
			token, readErr := readDocument(filepath.Join(t.state, change.NewToken))
			if readErr != nil || !token.Exists {
				return errors.New("生效配置的本机凭据文件缺失，已保留恢复记录")
			}
			err = writeRecord(t.backupPath(), change.Next)
		}
		if err != nil {
			return err
		}
		if change.OldToken != change.NewToken {
			if err := t.dropToken(change.OldToken); err != nil {
				return err
			}
		}
	case now.equal(change.Before):
		if change.NewToken != change.OldToken {
			if err := t.dropToken(change.NewToken); err != nil {
				return err
			}
		}
	default:
		return errors.New("上次配置中断后文件也被修改，已保留当前文件和恢复记录")
	}
	return removeFile(t.journalPath())
}

func (t target) dropToken(name string) error {
	if name == "" {
		return nil
	}
	return removeFile(filepath.Join(t.state, name))
}

func readRecord(path string, dst any) (bool, error) {
	doc, err := readDocument(path)
	if err != nil || !doc.Exists {
		return false, err
	}
	if json.Unmarshal(doc.Data, dst) != nil {
		return false, errors.New("无法读取客户端配置恢复记录，已保留文件")
	}
	return true, nil
}

func writeRecord(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return errors.New("无法生成客户端配置恢复记录")
	}
	return writeDocument(path, document{true, data})
}

func readDocument(path string) (document, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return document{}, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return document{}, errors.New("客户端配置或恢复文件不可读取，或不是普通文件")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return document{}, errors.New("无法读取客户端配置或恢复文件")
	}
	return document{true, data}, nil
}

func writeDocument(path string, doc document) error {
	if !doc.Exists {
		return removeFile(path)
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".aixim-write-*")
	if err != nil {
		return errors.New("无法暂存客户端配置")
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(doc.Data)
	syncErr := temp.Sync()
	closeErr := temp.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		return errors.New("无法完整写入客户端配置")
	}
	if err := replaceFile(temp.Name(), path); err != nil {
		return errors.New("无法原子替换客户端配置")
	}
	if err := syncDir(filepath.Dir(path)); err != nil {
		return errors.New("无法同步客户端配置目录")
	}
	return nil
}

func removeFile(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || syncDir(filepath.Dir(path)) != nil {
		return errors.New("无法清理客户端配置恢复文件")
	}
	return nil
}
