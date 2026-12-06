package clientconfig

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

const fixtureKey = "aixim-test-only.synthetic-token"
const fixtureModel = "claude-opus-4-5"

func fixture(t *testing.T) *Store {
	t.Helper()
	for _, name := range append(append([]string{"ANTHROPIC_BASE_URL", "CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST", "CLAUDE_CODE_USE_GATEWAY", "CLAUDE_CODE_SUBAGENT_MODEL_FORCE"}, claudeAuthEnv...), claudeModelEnv...) {
		t.Setenv(name, "")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex custom '路径"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "claude custom '路径"))
	for _, name := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		if err := os.MkdirAll(os.Getenv(name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return mustStore(t)
}

func mustStore(t *testing.T) *Store {
	t.Helper()
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	s.observe = func(string, string) []directoryDeclaration { return nil }
	return s
}

func seed(t *testing.T, path, data string) document {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	doc := document{true, []byte(data)}
	if err := writeDocument(path, doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func read(t *testing.T, path string) document {
	t.Helper()
	doc, err := readDocument(path)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func decode(t *testing.T, x target) config {
	t.Helper()
	c, err := x.decode(read(t, x.config))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func apply(t *testing.T, s *Store, client, key, model string) {
	t.Helper()
	if err := s.Apply(client, key, model); err != nil {
		t.Fatal(err)
	}
}

func TestCodexProviderAndRepeatRestore(t *testing.T) {
	s := fixture(t)
	x, _ := s.target("codex")
	before := seed(t, x.config, `# keep on exact restore
model_provider = "old"
model = "old-model"
profile = "old-profile"
approval_policy = "on-request"

[model_providers.old]
name = "Previous"
base_url = "https://previous.invalid/v1"
env_key = "PREVIOUS_API_KEY"

[profiles.old-profile]
model = "profile-model"

[mcp_servers.sample]
command = "echo"
`)
	auth := filepath.Join(filepath.Dir(x.config), "auth.json")
	authBefore := seed(t, auth, `{"tokens":{"access_token":"synthetic-original-login"}}`)
	if s.HasBackup("codex") {
		t.Fatal("unexpected restore state")
	}
	apply(t, s, "codex", fixtureKey, "gpt-5.6-sol")
	c := decode(t, x)
	p := c["model_providers"].(map[string]any)
	a := p[providerID].(map[string]any)
	if c["model"] != "gpt-5.6-sol" || c["model_provider"] != providerID || c["profile"] != nil ||
		a["base_url"] != apiBase+"/v1" || a["wire_api"] != "responses" || a["requires_openai_auth"] == true {
		t.Fatal("wrong default Codex model, provider or transport")
	}
	old, _ := x.decode(before)
	if !reflect.DeepEqual(p["old"], old["model_providers"].(map[string]any)["old"]) ||
		!reflect.DeepEqual(c["profiles"], old["profiles"]) || !reflect.DeepEqual(c["mcp_servers"], old["mcp_servers"]) {
		t.Fatal("existing Codex providers, profiles or MCP settings changed")
	}
	first := read(t, x.config)
	if bytes.Contains(first.Data, []byte(fixtureKey)) || !s.HasBackup("codex") {
		t.Fatal("credential leaked into Codex settings or restore state is missing")
	}
	record, _ := x.loadBackup()
	authConfig := a["auth"].(map[string]any)
	if runtime.GOOS != "windows" {
		cmd := exec.Command(authConfig["command"].(string), "--", filepath.Join(x.state, record.Token))
		out, err := cmd.Output()
		if err != nil || string(out) != fixtureKey {
			t.Fatal("official command auth fixture could not load private credential")
		}
		info, err := os.Stat(filepath.Join(x.state, record.Token))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("credential is not owner-only")
		}
	}
	apply(t, s, "codex", fixtureKey, "gpt-5.6-sol")
	if !read(t, x.config).equal(first) {
		t.Fatal("repeated activation rewrote identical configuration")
	}
	apply(t, s, "codex", "second-synthetic-key", "gpt-6.1-sol")
	if read(t, filepath.Join(x.state, record.Token)).Exists {
		t.Fatal("replaced AIXIM credential stayed on disk")
	}
	if err := s.Restore("codex"); err != nil {
		t.Fatal(err)
	}
	if !read(t, x.config).equal(before) || !read(t, auth).equal(authBefore) || s.HasBackup("codex") {
		t.Fatal("original Codex config or official auth not preserved exactly")
	}
}

func TestClaudeGuardAndSelectiveRestore(t *testing.T) {
	s := fixture(t)
	x, _ := s.target("claude")
	old := seed(t, x.config, `{
 "model": "stale", "fallbackModel": ["other"], "modelOverrides": {"claude-opus-4-5":"foreign"},
 "apiKeyHelper":"old-helper", "permissions":{"deny":["Write(*)"]},
 "env":{"ANTHROPIC_MODEL":"stale-env","ANTHROPIC_BASE_URL":"https://previous.invalid",
 "ANTHROPIC_API_KEY":"old-test-key", "CLAUDE_CODE_USE_VERTEX":"1", "CUSTOM_SETTING":"preserve"}
}`)
	credentialPath := filepath.Join(filepath.Dir(x.config), ".credentials.json")
	login := seed(t, credentialPath, `{"claudeAiOauth":{"accessToken":"old-official-fixture"}}`)
	apply(t, s, "claude", fixtureKey, fixtureModel)
	c := decode(t, x)
	env := c["env"].(map[string]any)
	for _, name := range claudeModelEnv {
		if env[name] != fixtureModel {
			t.Fatalf("inherited model setting %s was not replaced", name)
		}
	}
	if env["ANTHROPIC_BASE_URL"] != apiBase || env["CUSTOM_SETTING"] != "preserve" ||
		env["ANTHROPIC_API_KEY"] != "" || env["CLAUDE_CODE_USE_VERTEX"] != "" ||
		c["model"] != fixtureModel || c["fallbackModel"] != nil || c["modelOverrides"] != nil {
		t.Fatal("wrong Claude routing, auth, model or unrelated setting")
	}
	helper := c["apiKeyHelper"].(string)
	if bytes.Contains(read(t, x.config).Data, []byte(fixtureKey)) || strings.Contains(helper, fixtureKey) {
		t.Fatal("Claude settings or command exposes credential")
	}
	if runtime.GOOS != "windows" {
		for _, host := range []string{apiBase, "https://other.invalid", "https://api.aixim.cc.other.invalid", ""} {
			t.Setenv("ANTHROPIC_BASE_URL", host)
			out, err := exec.Command("/bin/sh", "-c", helper).Output()
			if host == apiBase && (err != nil || string(out) != fixtureKey) {
				t.Fatal("helper failed to select AIXIM key")
			}
			if host != apiBase && (err == nil || len(out) != 0) {
				t.Fatal("helper gave a credential for a different destination")
			}
		}
	}
	c["theme"] = "dark"
	env["NEW_USER_SETTING"] = "preserved"
	edited, err := x.encode(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeDocument(x.config, edited); err != nil {
		t.Fatal(err)
	}
	if err := s.Restore("claude"); err != nil {
		t.Fatal(err)
	}
	c = decode(t, x)
	original, _ := x.decode(old)
	original["theme"] = "dark"
	original["env"].(map[string]any)["NEW_USER_SETTING"] = "preserved"
	if !reflect.DeepEqual(c, original) || !read(t, credentialPath).equal(login) {
		t.Fatal("selective restore changed an unrelated setting or original login")
	}
}

func TestRestorePreservesUnrelatedEditsAfterReapply(t *testing.T) {
	s := fixture(t)
	x, _ := s.target("codex")
	seed(t, x.config, "model = \"previous-model\"\n")
	apply(t, s, "codex", fixtureKey, "gpt-5.6-sol")
	c := decode(t, x)
	c["approval_policy"] = "on-request"
	edited, err := x.encode(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeDocument(x.config, edited); err != nil {
		t.Fatal(err)
	}
	apply(t, s, "codex", "replacement-synthetic", "gpt-6.1-sol")
	if err := s.Restore("codex"); err != nil {
		t.Fatal(err)
	}
	if got := decode(t, x); !reflect.DeepEqual(got, config{"model": "previous-model", "approval_policy": "on-request"}) {
		t.Fatal("restore after reapplying lost an unrelated change")
	}
}

func TestRestoreConflictAndMissingOriginal(t *testing.T) {
	s := fixture(t)
	x, _ := s.target("claude")
	apply(t, s, "claude", fixtureKey, fixtureModel)
	c := decode(t, x)
	c["model"] = "operator-change"
	edited, err := x.encode(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeDocument(x.config, edited); err != nil {
		t.Fatal(err)
	}
	if err := s.Restore("claude"); err == nil || !read(t, x.config).equal(edited) || !s.HasBackup("claude") {
		t.Fatal("managed field conflict should leave both settings and backup intact")
	}
	if err := s.Apply("claude", fixtureKey, fixtureModel); err == nil {
		t.Fatal("re-apply should also report conflicting manual changes")
	}
	c["model"] = fixtureModel
	c["theme"] = "dark"
	edited, err = x.encode(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeDocument(x.config, edited); err != nil {
		t.Fatal(err)
	}
	if err := s.Restore("claude"); err != nil {
		t.Fatal(err)
	}
	if c := decode(t, x); !reflect.DeepEqual(c, config{"theme": "dark"}) {
		t.Fatal("restore of initially absent settings kept unexpected fields")
	}
	apply(t, s, "codex", fixtureKey, "gpt-5.6-sol")
	codex, _ := s.target("codex")
	if err := s.Restore("codex"); err != nil || read(t, codex.config).Exists {
		t.Fatal("untouched newly created config was not removed by restore")
	}
}

func TestJournalRecoversBothSidesOfAtomicConfigWrite(t *testing.T) {
	for _, written := range []bool{false, true} {
		name := "before-replace"
		if written {
			name = "after-replace"
		}
		t.Run(name, func(t *testing.T) {
			s := fixture(t)
			x, _ := s.target("codex")
			apply(t, s, "codex", fixtureKey, "gpt-5.6-sol")
			old, err := x.loadBackup()
			if err != nil {
				t.Fatal(err)
			}
			const newKey = "rotated-test-only-key"
			token, err := x.selectToken(old.Token, newKey)
			if err != nil {
				t.Fatal(err)
			}
			c := decode(t, x)
			if err := x.configure(c, "gpt-6.1-sol", filepath.Join(x.state, token)); err != nil {
				t.Fatal(err)
			}
			next, err := x.encode(c)
			if err != nil {
				t.Fatal(err)
			}
			change := pendingChange{Before: old.Applied, After: next, Next: &backup{Original: old.Original, Applied: next, Token: token}, OldToken: old.Token, NewToken: token}
			if err := writeRecord(x.journalPath(), change); err != nil {
				t.Fatal(err)
			}
			seed(t, filepath.Join(x.state, token), newKey)
			if written {
				if err := writeDocument(x.config, next); err != nil {
					t.Fatal(err)
				}
			}
			s = mustStore(t)
			if err := x.recoverChange(); err != nil {
				t.Fatal(err)
			}
			if read(t, x.journalPath()).Exists ||
				read(t, filepath.Join(x.state, old.Token)).Exists == written ||
				read(t, filepath.Join(x.state, token)).Exists != written {
				t.Fatal("recovery retained the wrong credential or journal")
			}
			if err := s.Restore("codex"); err != nil || read(t, x.config).Exists {
				t.Fatal("cannot restore pre-install state after interrupted write")
			}
		})
	}
}

func TestRejectInvalidAndConflictingConfigurationWithoutWrite(t *testing.T) {
	s := fixture(t)
	x, _ := s.target("claude")
	before := seed(t, x.config, `{"env":{"UNRELATED":"value"}}`)
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "private-synthetic-other-provider-token")
	if err := s.Apply("claude", fixtureKey, fixtureModel); err == nil ||
		!strings.Contains(err.Error(), "ANTHROPIC_AUTH_TOKEN") ||
		strings.Contains(err.Error(), "private-synthetic") || !read(t, x.config).equal(before) {
		t.Fatal("existing conflicting shell auth was not safely rejected")
	}
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	before = seed(t, x.config, `{"env": broken json}`)
	if err := s.Apply("claude", fixtureKey, fixtureModel); err == nil || !read(t, x.config).equal(before) || s.HasBackup("claude") {
		t.Fatal("broken settings should remain intact")
	}
}
