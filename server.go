package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"aixim.local/setup/internal/clientconfig"
)

type configuration interface {
	Locate(client string) (clientconfig.Location, bool)
	Select(client, candidateID, manualPath string, reset bool) (clientconfig.Location, bool, error)
	ConfirmedLocation(client, targetID string) (clientconfig.Location, error)
	ApplyAt(client, targetID, key, model string) error
	RestoreAt(client, targetID string) error
}
type modelDirectory interface {
	Models(context.Context, string, string) ([]string, error)
}
type selection struct {
	client   string
	targetID string
	keyHash  [32]byte
	models   []string
	checked  time.Time
}
type application struct {
	host, session string
	assets        fs.FS
	store         configuration
	catalog       modelDirectory
	openClient    func(string, clientconfig.Location) error
	mu            sync.Mutex
	last          selection
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func (a *application) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; object-src 'none'; form-action 'none'; frame-ancestors 'none'")
	if r.Host != a.host {
		http.Error(w, "本机地址不匹配", http.StatusForbidden)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		origin := r.Header.Get("Origin")
		if !same(r.Header.Get("X-AIXIM-Session"), a.session) || (origin != "" && origin != "http://"+a.host) {
			replyError(w, http.StatusForbidden, "请从配置工具窗口重新打开。")
			return
		}
		a.handleAPI(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "方法不支持", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == "/" {
		if !same(r.URL.Query().Get("launch"), a.session) {
			http.NotFound(w, r)
			return
		}
		html, err := fs.ReadFile(a.assets, "index.html")
		if err != nil {
			http.Error(w, "缺少工具界面", 500)
			return
		}
		meta := []byte("<head><meta name=\"aixim-session\" content=\"" + a.session + "\">")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(bytes.Replace(html, []byte("<head>"), meta, 1))
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if !fs.ValidPath(name) || path.Ext(name) == ".html" {
		http.NotFound(w, r)
		return
	}
	content, err := fs.ReadFile(a.assets, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
	_, _ = w.Write(content)
}

type actionRequest struct {
	Client      string `json:"client"`
	Key         string `json:"key"`
	Model       string `json:"model"`
	TargetID    string `json:"targetId"`
	CandidateID string `json:"candidateId"`
	Path        string `json:"path"`
	Reset       bool   `json:"reset"`
	Browse      bool   `json:"browse"`
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func replyError(w http.ResponseWriter, status int, msg string) {
	reply(w, status, map[string]string{"error": msg})
}

func (a *application) handleAPI(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/status" && r.Method == http.MethodGet {
		a.mu.Lock()
		clients := localClients(a.store)
		a.mu.Unlock()
		reply(w, 200, map[string]any{"platform": runtime.GOOS, "environment": localEnvironment(), "clients": clients})
		return
	}
	if r.Method != http.MethodPost {
		replyError(w, 405, "此操作需要重新从窗口发起。")
		return
	}
	typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if typ != "application/json" {
		replyError(w, 415, "请求格式不正确。")
		return
	}
	var req actionRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if err := decoder.Decode(&req); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		replyError(w, 400, "请求内容无效。")
		return
	}
	if req.Client != "codex" && req.Client != "claude" {
		replyError(w, 400, "请选择受支持的客户端。")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var err error
	switch r.URL.Path {
	case "/api/target":
		a.selectTarget(w, req)
		return
	case "/api/models", "/api/apply":
		if _, err := a.store.ConfirmedLocation(req.Client, req.TargetID); err != nil {
			replyError(w, 409, err.Error())
			return
		}
		if r.URL.Path == "/api/apply" && a.last.targetID != req.TargetID {
			replyError(w, 409, "配置位置已更改，请在该位置重新检查可用模型。")
			return
		}
		req.Key = strings.TrimSpace(req.Key)
		if !validKey(req.Key) {
			replyError(w, 400, "请粘贴完整的 AIXIM API Key。")
			return
		}
		fingerprint := sha256.Sum256([]byte(req.Key))
		// Results belong to both the authenticated model group and the target file.
		if r.URL.Path == "/api/models" || a.last.client != req.Client || a.last.keyHash != fingerprint || time.Since(a.last.checked) > 2*time.Minute {
			a.last = selection{}
			models, dirErr := a.catalog.Models(r.Context(), req.Client, req.Key)
			if dirErr != nil {
				replyError(w, 422, dirErr.Error())
				return
			}
			if _, err := a.store.ConfirmedLocation(req.Client, req.TargetID); err != nil {
				replyError(w, 409, err.Error())
				return
			}
			a.last = selection{client: req.Client, targetID: req.TargetID, keyHash: fingerprint, models: models, checked: time.Now()}
		}
		if r.URL.Path == "/api/models" {
			reply(w, 200, map[string]any{"models": a.last.models, "targetId": a.last.targetID})
			return
		}
		if !slices.Contains(a.last.models, req.Model) {
			replyError(w, 409, "所选模型不在这把密钥的当前客户端目录，请重新检查。")
			return
		}
		err = a.store.ApplyAt(req.Client, req.TargetID, req.Key, req.Model)
	case "/api/restore":
		err = a.store.RestoreAt(req.Client, req.TargetID)
	case "/api/open":
		location, checkErr := a.store.ConfirmedLocation(req.Client, req.TargetID)
		if checkErr != nil {
			replyError(w, 409, checkErr.Error())
			return
		}
		open := a.openClient
		if open == nil {
			open = launchClient
		}
		err = open(req.Client, location)
	case "/api/install":
		err = openInstaller(req.Client)
	default:
		replyError(w, 404, "未知操作。")
		return
	}
	if err != nil {
		replyError(w, 409, err.Error())
		return
	}
	reply(w, 200, map[string]bool{"ok": true})
}

func (a *application) selectTarget(w http.ResponseWriter, req actionRequest) {
	var location clientconfig.Location
	var canRestore, cancelled bool
	var err error
	if req.Browse {
		if req.CandidateID != "" || req.Path != "" || req.Reset {
			replyError(w, 400, "每次只能选择一种配置位置。")
			return
		}
		req.Path, err = pickConfigDirectory(req.Client)
		if err != nil {
			replyError(w, 409, err.Error())
			return
		}
		cancelled = req.Path == ""
	}
	if cancelled {
		location, canRestore = a.store.Locate(req.Client)
	} else {
		location, canRestore, err = a.store.Select(req.Client, req.CandidateID, req.Path, req.Reset)
		if err != nil {
			replyError(w, 409, err.Error())
			return
		}
		if a.last.client == req.Client && a.last.targetID != location.TargetID {
			a.last = selection{}
		}
	}
	found := detectTarget(req.Client)
	_, canOpen, launchHint := prepareLaunch(req.Client, location, found)
	reply(w, 200, map[string]any{"location": location, "canRestore": canRestore,
		"canConfigure": configurable(location, found.present()), "canOpen": canOpen, "launchHint": launchHint, "cancelled": cancelled})
}

func validKey(key string) bool {
	if key == "" || len(key) > 4096 {
		return false
	}
	for _, c := range key {
		if c < 33 || c > 126 {
			return false
		}
	}
	return true
}

var errNoClient = errors.New("未检测到此客户端。请打开官方安装页面，安装后再试。")
