package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aixim.local/setup/internal/clientconfig"
)

type fixtureWriter struct {
	written  string
	location string
}

func (f *fixtureWriter) Locate(client string) (clientconfig.Location, bool) {
	id := f.location
	if id == "" {
		id = "initial"
	}
	return clientconfig.Location{State: "ready", TargetID: client + "/" + id}, f.written != ""
}

func (f *fixtureWriter) Select(client, candidateID, path string, reset bool) (clientconfig.Location, bool, error) {
	f.location = path
	status, backup := f.Locate(client)
	return status, backup, nil
}

func (f *fixtureWriter) ConfirmedLocation(client, targetID string) (clientconfig.Location, error) {
	loc, _ := f.Locate(client)
	if targetID != loc.TargetID {
		return clientconfig.Location{}, fmt.Errorf("target changed")
	}
	return loc, nil
}

func (f *fixtureWriter) ApplyAt(client, targetID, key, model string) error {
	f.written = client + "/" + model
	return nil
}
func (f *fixtureWriter) RestoreAt(client, targetID string) error {
	if _, err := f.ConfirmedLocation(client, targetID); err != nil {
		return err
	}
	f.written = ""
	return nil
}

type fixtureModels struct{ calls int }

func (m *fixtureModels) Models(_ context.Context, client, key string) ([]string, error) {
	m.calls++
	return []string{client + "/" + key}, nil
}

func TestApplyUsesTheDisplayedKeysGroup(t *testing.T) {
	writer := new(fixtureWriter)
	models := new(fixtureModels)
	assets, err := fs.Sub(bundled, "ui")
	if err != nil {
		t.Fatal(err)
	}
	app := application{host: "127.0.0.1:1234", session: "test-session", assets: assets, store: writer, catalog: models}
	request := func(path, client, key, model, session string) int {
		t.Helper()
		body, _ := json.Marshal(actionRequest{Client: client, Key: key, Model: model, TargetID: client + "/initial"})
		r := httptest.NewRequest(http.MethodPost, "http://"+app.host+path, strings.NewReader(string(body)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-AIXIM-Session", session)
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		return w.Code
	}
	if got := request("/api/models", "codex", "fixture1", "", ""); got != 403 {
		t.Fatalf("unbound window status %d", got)
	}
	if got := request("/api/models", "codex", "fixture1", "", "test-session"); got != 200 {
		t.Fatalf("catalog status %d", got)
	}
	if got := request("/api/apply", "codex", "fixture2", "codex/fixture1", "test-session"); got != 409 || writer.written != "" {
		t.Fatal("changed key reused previous selection")
	}
	if got := request("/api/apply", "codex", "fixture2", "codex/fixture2", "test-session"); got != 200 || writer.written != "codex/codex/fixture2" || models.calls != 2 {
		t.Fatalf("wrong apply result %d", got)
	}
	if got := request("/api/restore", "codex", "", "", "test-session"); got != 200 || writer.written != "" {
		t.Fatalf("restore status %d", got)
	}
}

func TestTargetSwitchRejectsStaleModelsApplyRestoreAndOpen(t *testing.T) {
	writer := new(fixtureWriter)
	models := new(fixtureModels)
	launched := ""
	app := application{host: "127.0.0.1:1234", session: "session", store: writer, catalog: models,
		openClient: func(_ string, loc clientconfig.Location) error {
			launched = loc.TargetID
			return nil
		}}
	post := func(path string, body actionRequest, want int) {
		t.Helper()
		body.Client = "codex"
		payload, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "http://"+app.host+path, strings.NewReader(string(payload)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-AIXIM-Session", "session")
		res := httptest.NewRecorder()
		app.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s status %d, want %d: %s", path, res.Code, want, res.Body.String())
		}
	}

	a := actionRequest{TargetID: "codex/initial", Key: "fixture", Model: "codex/fixture"}
	post("/api/models", a, 200)
	post("/api/target", actionRequest{Path: "new"}, 200)
	for _, p := range []string{"/api/models", "/api/apply", "/api/restore", "/api/open"} {
		post(p, a, 409)
	}
	b := a
	b.TargetID = "codex/new"
	post("/api/apply", b, 409)
	if models.calls != 1 || writer.written != "" || launched != "" {
		t.Fatal("a stale target triggered a model request, file operation, or client launch")
	}
	post("/api/models", b, 200)
	post("/api/apply", b, 200)
	post("/api/open", b, 200)
	post("/api/restore", b, 200)
	if launched != b.TargetID || writer.written != "" || models.calls != 2 {
		t.Fatal("new target was not used consistently")
	}
}
