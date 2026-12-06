package clientconfig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"
)

type Location struct {
	State        string      `json:"state"`
	Confirmed    bool        `json:"confirmed"`
	Path         string      `json:"path,omitempty"`
	ResolvedPath string      `json:"resolvedPath,omitempty"`
	Source       string      `json:"source,omitempty"`
	Evidence     string      `json:"evidence,omitempty"`
	Exists       bool        `json:"exists"`
	Reason       string      `json:"reason,omitempty"`
	TargetID     string      `json:"targetId,omitempty"`
	Candidates   []Candidate `json:"candidates"`
	Warnings     []string    `json:"warnings,omitempty"`
}

type Candidate struct {
	ID           string `json:"id"`
	Path         string `json:"path"`
	ResolvedPath string `json:"resolvedPath,omitempty"`
	Source       string `json:"source"`
	Evidence     string `json:"evidence,omitempty"`
	Exists       bool   `json:"exists"`
	Selectable   bool   `json:"selectable"`
	Reason       string `json:"reason,omitempty"`
	CanRestore   bool   `json:"canRestore"`
}

type clientSpec struct {
	id, variable, defaultDir, file string
}

func specFor(client string) (clientSpec, error) {
	switch client {
	case "codex":
		return clientSpec{"codex", "CODEX_HOME", ".codex", "config.toml"}, nil
	case "claude":
		return clientSpec{"claude", "CLAUDE_CONFIG_DIR", ".claude", "settings.json"}, nil
	default:
		return clientSpec{}, errors.New("不支持的客户端")
	}
}

type Store struct {
	mu            sync.Mutex
	home          string
	preferenceDir string
	observe       func(variable, home string) []directoryDeclaration
	locators      map[string]*locator
	nextID        uint64
}

func New() (*Store, error) {
	home, _ := os.UserHomeDir()
	configHome, _ := os.UserConfigDir()
	var preferenceDir string
	if filepath.IsAbs(configHome) {
		preferenceDir = filepath.Join(configHome, "AIXIM Setup")
	}
	return &Store{
		home: home, preferenceDir: preferenceDir, observe: extraDirectories,
		locators: make(map[string]*locator),
	}, nil
}

type locator struct {
	choices     []choice
	active      *choice
	confirmed   bool
	needsChoice bool
	targetID    string
}

type choice struct {
	Candidate
	guard directoryGuard
}

type pathEntry struct {
	info os.FileInfo
	link string
}

type directoryGuard struct {
	logical, physical string
	ancestorPhysical  string
	oldEntries        []pathEntry
	canonicalRoot     os.FileInfo
}

const pathChanged = "配置目录或链接已变化。请重新确认准备修改的配置文件。"

func (s *Store) next(which string) string {
	s.nextID++
	return fmt.Sprintf("%s-%d", which, s.nextID)
}

func (l *locator) location(c *choice, state, reason string) (Location, bool) {
	result := Location{State: state, Reason: reason, Candidates: make([]Candidate, 0, len(l.choices))}
	for _, option := range l.choices {
		result.Candidates = append(result.Candidates, option.Candidate)
	}
	if c == nil {
		return result, false
	}
	result.Path, result.ResolvedPath = c.Path, c.ResolvedPath
	result.Source, result.Evidence, result.Exists = c.Source, c.Evidence, c.Exists
	if state != "ready" {
		return result, false
	}
	result.TargetID = l.targetID
	result.Confirmed = l.confirmed
	return result, c.CanRestore
}

func (s *Store) Locate(client string) (Location, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	spec, err := specFor(client)
	if err != nil {
		return Location{State: "blocked", Reason: err.Error(), Candidates: []Candidate{}}, false
	}
	l, c, state, reason := s.refresh(spec)
	location, restore := l.location(c, state, reason)
	location.Warnings = knownWorkingDirectoryOverrides(spec, location)
	return location, restore
}

func (s *Store) Select(client, candidateID, manualPath string, reset bool) (Location, bool, error) {
	operations := 0
	for _, set := range []bool{candidateID != "", manualPath != "", reset} {
		if set {
			operations++
		}
	}
	if operations != 1 {
		return Location{}, false, errors.New("请选择一个候选、填写一个自选路径，或重新定位。")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	spec, err := specFor(client)
	if err != nil {
		return Location{}, false, err
	}
	l, _, _, _ := s.refresh(spec)
	if reset {
		l.active, l.confirmed, l.needsChoice, l.targetID = nil, false, false, ""
	} else {
		var selected choice
		if manualPath != "" {
			selected = inspect(spec, directoryDeclaration{Path: manualPath, Source: "manual", Evidence: "手动确认的客户端配置位置"})
		} else {
			i := slices.IndexFunc(l.choices, func(value choice) bool { return value.ID == candidateID })
			if i < 0 {
				return Location{}, false, errors.New(pathChanged)
			}
			selected = l.choices[i]
		}
		if !selected.Selectable {
			return Location{}, false, errors.New(selected.Reason)
		}
		l.active, l.confirmed, l.needsChoice, l.targetID = &selected, true, false, s.next("target")
	}
	l, c, state, reason := s.refresh(spec)
	location, restore := l.location(c, state, reason)
	location.Warnings = knownWorkingDirectoryOverrides(spec, location)
	return location, restore, nil
}

// refresh is called with s.mu held. Once a path was shown, changed evidence
// revokes automatic selection until the user confirms the actual target again.
func (s *Store) refresh(spec clientSpec) (*locator, *choice, string, string) {
	l := s.locators[spec.id]
	if l == nil {
		l = &locator{}
		s.locators[spec.id] = l
	}
	previous := l.choices
	l.choices = s.discover(spec)
	if l.confirmed && l.active != nil && l.active.Source == "manual" {
		custom := inspect(spec, directoryDeclaration{Path: l.active.Path, Source: "manual", Evidence: l.active.Evidence})
		if custom.Selectable {
			l.choices = slices.DeleteFunc(l.choices, func(c choice) bool {
				return c.Source == "previous" && samePath(c.ResolvedPath, custom.ResolvedPath)
			})
		}
		l.choices = append(l.choices, custom)
	}
	for i := range l.choices {
		c := &l.choices[i]
		for _, old := range previous {
			if c.sameTarget(old) && c.Selectable == old.Selectable && c.Reason == old.Reason {
				c.ID = old.ID
				break
			}
		}
		if c.ID == "" {
			c.ID = s.next("candidate")
		}
	}
	automatic, state, reason := automaticChoice(l.choices)
	if l.active == nil && !l.needsChoice && state == "ready" {
		copy := *automatic
		l.active, l.targetID = &copy, s.next("target")
	}
	if l.active != nil {
		// Explicit selection answers source ambiguity, but a removed source may
		// no longer identify that location. A manual path has no source to lose.
		valid := slices.IndexFunc(l.choices, func(c choice) bool { return c.sameTarget(*l.active) })
		if valid >= 0 && (l.confirmed || (state == "ready" && automatic.sameTarget(*l.active))) {
			current := &l.choices[valid]
			if !current.Selectable {
				return l, current, "blocked", current.Reason
			}
			l.active.guard = current.guard
			return l, current, "ready", ""
		}
		l.active, l.confirmed, l.needsChoice, l.targetID = nil, false, true, ""
	}
	if l.needsChoice {
		return l, nil, choiceState(l.choices), pathChanged
	}
	return l, automatic, state, reason
}

func (s *Store) discover(spec clientSpec) []choice {
	sources := make([]directoryDeclaration, 0, 4)
	if value := os.Getenv(spec.variable); value != "" {
		sources = append(sources, directoryDeclaration{Path: value, Source: "process_env", Evidence: spec.variable})
	}
	sources = append(sources, s.observe(spec.variable, s.home)...)
	if s.home != "" && filepath.IsAbs(s.home) {
		sources = append(sources, directoryDeclaration{Path: filepath.Join(s.home, spec.defaultDir), Source: "official_default", Evidence: "客户端用户配置默认位置"})
	}
	choices := make([]choice, 0, len(sources))
	for _, source := range sources {
		c := inspect(spec, source)
		duplicate := slices.ContainsFunc(choices, func(other choice) bool {
			return other.Source == c.Source && other.Evidence == c.Evidence && other.Path == c.Path
		})
		if !duplicate {
			choices = append(choices, c)
		}
	}
	if last := s.previous(spec); last != nil && !slices.ContainsFunc(choices, func(c choice) bool {
		return c.Selectable && samePath(c.ResolvedPath, last.ResolvedPath)
	}) {
		choices = append(choices, *last)
	}
	return choices
}

func automaticChoice(choices []choice) (*choice, string, string) {
	var primary, fallback, previous *choice
	unresolved, conflict := false, false
	for i := range choices {
		c := &choices[i]
		if c.Source == "previous" {
			previous = c
			continue
		}
		if c.Source == "official_default" {
			fallback = c
			continue
		}
		if !c.Selectable {
			unresolved = true
		}
		if primary == nil {
			primary = c
			continue
		}
		if c.ResolvedPath == "" || primary.ResolvedPath == "" || !samePath(c.ResolvedPath, primary.ResolvedPath) {
			conflict = true
		}
	}
	if previous != nil {
		return nil, "choose", "上次配置的位置仍有备份，但与当前启动环境的候选不同。请确认要使用或恢复的配置文件。"
	}
	if primary == nil {
		if fallback == nil {
			return nil, "blocked", "无法确定当前用户目录。请选择客户端实际使用的绝对路径。"
		}
		if fallback.Selectable {
			return fallback, "ready", ""
		}
		return fallback, "blocked", fallback.Reason
	}
	if conflict {
		return nil, choiceState(choices), "不同启动环境指向不同配置位置。请选择当前客户端实际读取的位置。"
	}
	if unresolved {
		reason := primary.Reason
		if reason == "" {
			reason = "有启动配置覆盖无法核实。请确认实际使用的位置。"
		}
		return primary, choiceState(choices), reason
	}
	// A terminal-only declaration does not show that a GUI launch inherits it.
	if primary.Source == "shell" {
		return nil, "choose", "终端启动文件声明了自定义目录。请确认你实际从哪个环境启动客户端。"
	}
	return primary, "ready", ""
}

func choiceState(choices []choice) string {
	if slices.ContainsFunc(choices, func(c choice) bool { return c.Selectable }) {
		return "choose"
	}
	return "blocked"
}

func (c choice) sameTarget(old choice) bool {
	return c.Source == old.Source && c.Evidence == old.Evidence && c.Path == old.Path &&
		(c.Path == "" || old.guard.sameAs(c.guard))
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func inspect(spec clientSpec, source directoryDeclaration) choice {
	c := choice{Candidate: Candidate{Source: source.Source, Evidence: source.Evidence}}
	dir, why := configDirectory(spec, source)
	if why != "" {
		c.Reason = why
		return c
	}
	c.Path = filepath.Join(dir, spec.file)
	guard, err := inspectDirectory(dir)
	if err != nil {
		c.Reason = err.Error()
		return c
	}
	c.guard = guard
	actual := filepath.Join(guard.physical, spec.file)
	c.ResolvedPath = actual
	if info, err := os.Lstat(actual); err == nil {
		c.Exists = true
		if !info.Mode().IsRegular() {
			c.Reason = "配置文件是链接或并非普通文件。请使用客户端支持的真实目录和普通配置文件，再重新定位。"
			return c
		}
		if info.Mode().Perm()&0222 == 0 {
			c.Reason = "配置文件为只读。请确认客户端使用的位置，并检查其文件写入权限。"
			return c
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		c.Reason = "无法访问配置文件。请检查当前用户对此目录和文件的权限。"
		return c
	}
	if spec.id == "codex" && guard.canonicalRoot == nil && source.Source != "official_default" && source.Source != "manual" {
		c.Reason = "CODEX_HOME 指向尚未创建的目录。请先创建该目录，或手动确认该绝对路径以首次创建。"
		return c
	}
	if err := checkWriteAccess(guard.ancestorPhysical); err != nil {
		c.Reason = "当前用户无法在配置目录写入。请检查其权限，或选择客户端实际读取的可写位置。"
		return c
	}
	t := c.toTarget(spec)
	if info, err := os.Lstat(t.state); err == nil && !info.IsDir() {
		c.Reason = "配置恢复目录并非普通目录。请保留已有备份，并将链接或同名文件移走后重新定位。"
		return c
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		c.Reason = "配置恢复目录不可访问。请先核对目录权限。"
		return c
	}
	if c.Exists {
		doc, err := readDocument(actual)
		if err == nil {
			var values config
			values, err = t.decode(doc)
			if err == nil {
				err = t.validateParent(values)
			}
		}
		if err != nil {
			c.Reason = err.Error() + "。请在客户端修正现有文件后重试。"
			return c
		}
	}
	c.Selectable = true
	c.CanRestore = t.hasBackup()
	return c
}

func configDirectory(spec clientSpec, source directoryDeclaration) (string, string) {
	value := source.Path
	if value == "" {
		return "", "检测到配置目录声明，但无法静态确定其值。请填写实际绝对路径。"
	}
	if !filepath.IsAbs(value) || strings.ContainsFunc(value, unicode.IsControl) {
		return "", "该声明没有提供本环境有效的绝对路径。请从启动客户端的环境确认完整目录。"
	}
	if runtime.GOOS == "windows" {
		clean := strings.ToLower(strings.ReplaceAll(value, "/", "\\"))
		if strings.HasPrefix(clean, "\\\\wsl$\\") || strings.HasPrefix(clean, "\\\\wsl.localhost\\") {
			return "", "这是 WSL 的配置位置。请在对应的 WSL 环境中配置客户端。"
		}
		if strings.HasPrefix(clean, "\\\\?\\") || strings.HasPrefix(clean, "\\\\.\\") ||
			strings.Contains(strings.TrimPrefix(clean, strings.ToLower(filepath.VolumeName(value))), ":") {
			return "", "该 Windows 路径不是常规配置目录或文件。"
		}
	}
	// Reject parent traversal rather than collapsing it across a possible link.
	for _, part := range strings.FieldsFunc(value, func(r rune) bool {
		return r == '/' || runtime.GOOS == "windows" && r == '\\'
	}) {
		if part == ".." {
			return "", "请填写不含上级目录跳转的绝对路径。"
		}
	}
	path := filepath.Clean(value)
	if source.Source == "manual" {
		if samePath(filepath.Base(path), spec.file) {
			if info, err := os.Lstat(path); err != nil || !info.IsDir() {
				return filepath.Dir(path), ""
			}
		}
		info, err := os.Stat(path)
		wrongFile := err == nil && !info.IsDir()
		if wrongFile || errors.Is(err, os.ErrNotExist) && slices.Contains([]string{".toml", ".json"}, strings.ToLower(filepath.Ext(path))) {
			return "", "请选择配置目录，或此客户端实际读取的 " + spec.file + "。"
		}
	}
	if filepath.Dir(path) == path {
		return "", "请选择用户配置目录，不能将此卷根目录用作配置位置。"
	}
	return path, ""
}

func inspectDirectory(path string) (directoryGuard, error) {
	g := directoryGuard{logical: path}
	stack := []string{path}
	for p := filepath.Dir(path); p != stack[len(stack)-1]; p = filepath.Dir(p) {
		stack = append(stack, p)
	}
	slices.Reverse(stack)
	var deepest string
	for _, name := range stack {
		info, err := os.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return directoryGuard{}, errors.New("无法检查配置目录。请核对其权限或链接是否有效。")
		}
		entry := pathEntry{info: info}
		if info.Mode()&os.ModeSymlink != 0 {
			entry.link, err = os.Readlink(name)
			if err != nil {
				return directoryGuard{}, errors.New("无法核对目录链接，请改选可读取的实际目录。")
			}
		} else if !info.IsDir() {
			return directoryGuard{}, errors.New("配置路径的一部分不是目录，请核对实际位置。")
		}
		g.oldEntries = append(g.oldEntries, entry)
		deepest = name
	}
	if deepest == "" {
		return directoryGuard{}, errors.New("找不到可用的本机路径根目录。")
	}
	base, err := filepath.EvalSymlinks(deepest)
	if err != nil {
		return directoryGuard{}, errors.New("配置目录链接失效或不可访问。请修正链接或手动选择实际目录。")
	}
	resolved, err := os.Stat(base)
	if err != nil || !resolved.IsDir() {
		return directoryGuard{}, errors.New("配置目录链接没有指向有效目录。")
	}
	rest, err := filepath.Rel(deepest, path)
	if err != nil {
		return directoryGuard{}, errors.New("无法确定真实的客户端配置路径。")
	}
	g.physical = filepath.Join(base, rest)
	g.ancestorPhysical = base
	if samePath(deepest, path) {
		g.canonicalRoot = resolved
	}
	return g, nil
}

func (g directoryGuard) sameAs(current directoryGuard) bool {
	if g.logical == "" || !samePath(g.logical, current.logical) || !samePath(g.physical, current.physical) ||
		len(g.oldEntries) > len(current.oldEntries) {
		return false
	}
	for i, old := range g.oldEntries {
		next := current.oldEntries[i]
		if !os.SameFile(old.info, next.info) || old.link != next.link {
			return false
		}
	}
	for _, next := range current.oldEntries[len(g.oldEntries):] {
		if next.link != "" {
			return false
		}
	}
	return g.canonicalRoot == nil || current.canonicalRoot != nil && os.SameFile(g.canonicalRoot, current.canonicalRoot)
}

func (c choice) toTarget(spec clientSpec) target {
	return target{client: spec.id, config: c.ResolvedPath, state: filepath.Join(c.guard.physical, ".aixim-setup"), guard: c.guard}
}

func (s *Store) resolve(client, id string) (target, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	spec, err := specFor(client)
	if err != nil {
		return target{}, err
	}
	l, c, state, reason := s.refresh(spec)
	if id != "" && id != l.targetID {
		return target{}, errors.New(pathChanged)
	}
	if state != "ready" || c == nil {
		return target{}, errors.New(reason)
	}
	t := c.toTarget(spec)
	// Use the pinned identity, so a just-created regular directory can be
	// discovered without accepting a link or changing the previously chosen root.
	t.guard = l.active.guard
	return t, nil
}

func (s *Store) target(client string) (target, error) {
	return s.resolve(client, "")
}

func (s *Store) ConfirmedLocation(client, id string) (Location, error) {
	if id == "" {
		return Location{}, errors.New("请先确认客户端配置位置。")
	}
	location, _ := s.Locate(client)
	if location.State != "ready" || location.TargetID != id {
		return Location{}, errors.New(pathChanged)
	}
	return location, nil
}

func knownWorkingDirectoryOverrides(spec clientSpec, loc Location) []string {
	dir, err := os.Getwd()
	if err != nil || filepath.Dir(dir) == dir {
		return nil
	}
	project := filepath.Join(dir, spec.defaultDir)
	if samePath(filepath.Join(project, spec.file), loc.Path) {
		return nil
	}
	if actual, err := filepath.EvalSymlinks(project); err == nil && samePath(filepath.Join(actual, spec.file), loc.ResolvedPath) {
		return nil
	}
	names := []string{spec.file}
	if spec.id == "claude" {
		names = append(names, "settings.local.json")
	}
	for _, name := range names {
		if f, err := os.Stat(filepath.Join(project, name)); err == nil && f.Mode().IsRegular() {
			return []string{"当前工作目录已有客户端项目配置。客户端在这个项目加载的设置可能覆盖用户配置；本工具只修改上方用户文件。"}
		}
	}
	return nil
}
