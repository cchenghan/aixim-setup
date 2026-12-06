package clientconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const apiBase = "https://api.aixim.cc"
const providerID = "aixim_setup"

var (
	validKey   = regexp.MustCompile("^[!-~]+$")
	validModel = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._:/-]{0,255}$")
)

type target struct {
	client string
	config string
	state  string
	guard  directoryGuard
}

type config map[string]any

func (t target) decode(doc document) (config, error) {
	values := make(config)
	if !doc.Exists {
		return values, nil
	}
	var err error
	if t.client == "codex" {
		err = toml.Unmarshal(doc.Data, &values)
	} else {
		dec := json.NewDecoder(strings.NewReader(string(doc.Data)))
		dec.UseNumber()
		err = dec.Decode(&values)
		if !json.Valid(doc.Data) {
			err = errors.New("invalid JSON")
		}
	}
	if err != nil || values == nil {
		return nil, errors.New("现有客户端配置无法解析，已保留原文件")
	}
	return values, nil
}

func (t target) encode(values config) (document, error) {
	var data []byte
	var err error
	if t.client == "codex" {
		data, err = toml.Marshal(values)
	} else {
		data, err = json.MarshalIndent(values, "", "  ")
		data = append(data, '\n')
	}
	if err != nil {
		return document{}, errors.New("无法写入客户端配置")
	}
	doc := document{Exists: true, Data: data}
	check, err := t.decode(doc)
	if err != nil || !reflect.DeepEqual(values, check) {
		return document{}, errors.New("客户端配置重新读取后不一致，已保留原文件")
	}
	return doc, nil
}

type field struct {
	parent string
	name   string
}

type value struct {
	data    any
	present bool
}

func (f field) lookup(c config) value {
	if f.parent != "" {
		c, _ = c[f.parent].(map[string]any)
	}
	x, ok := c[f.name]
	return value{x, ok}
}

func (f field) put(c config, x value) error {
	if f.parent != "" {
		parent, exists := c[f.parent]
		if !exists {
			if !x.present {
				return nil
			}
			parent = make(map[string]any)
			c[f.parent] = parent
		}
		table, ok := parent.(map[string]any)
		if !ok {
			return fmt.Errorf("配置字段 %s 不是可合并的对象", f.parent)
		}
		c = table
	}
	if x.present {
		c[f.name] = x.data
	} else {
		delete(c, f.name)
	}
	return nil
}

func (f field) label() string {
	if f.parent == "" {
		return f.name
	}
	return f.parent + "." + f.name
}

var claudeModelEnv = []string{
	"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL",
	"ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", "ANTHROPIC_DEFAULT_FABLE_MODEL",
	"ANTHROPIC_SMALL_FAST_MODEL", "CLAUDE_CODE_SUBAGENT_MODEL",
}

var claudeAuthEnv = []string{
	"ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_CUSTOM_HEADERS", "CLAUDE_CODE_OAUTH_TOKEN",
	"ANTHROPIC_PROFILE", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	"CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD",
}

func (t target) fields() []field {
	if t.client == "codex" {
		return []field{{"", "model"}, {"", "model_provider"}, {"", "profile"}, {"model_providers", providerID}}
	}
	fields := []field{
		{"", "model"}, {"", "apiKeyHelper"}, {"", "fallbackModel"}, {"", "modelOverrides"},
		{"env", "ANTHROPIC_BASE_URL"}, {"env", "CLAUDE_CODE_API_KEY_HELPER_TTL_MS"},
	}
	for _, name := range claudeModelEnv {
		fields = append(fields, field{"env", name})
	}
	for _, name := range claudeAuthEnv {
		fields = append(fields, field{"env", name})
	}
	return fields
}

func (t target) validateParent(c config) error {
	parent := "model_providers"
	if t.client == "claude" {
		parent = "env"
	}
	if x, exists := c[parent]; exists {
		if _, ok := x.(map[string]any); !ok {
			return fmt.Errorf("配置字段 %s 不是可合并的对象，已保留原文件", parent)
		}
	}
	return nil
}

func (t target) configure(c config, model, tokenPath string) error {
	command, args, helper, err := credentialCommands(tokenPath)
	if err != nil {
		return err
	}

	c["model"] = model
	if t.client == "codex" {
		c["model_provider"] = providerID
		delete(c, "profile")
		provider := map[string]any{
			"name": "AIXIM", "base_url": apiBase + "/v1", "wire_api": "responses", "supports_websockets": false,
			"auth": map[string]any{"command": command, "args": args},
		}
		return (field{"model_providers", providerID}).put(c, value{provider, true})
	}

	c["apiKeyHelper"] = helper
	delete(c, "fallbackModel")
	delete(c, "modelOverrides")
	if err := (field{"env", "ANTHROPIC_BASE_URL"}).put(c, value{apiBase, true}); err != nil {
		return err
	}
	env := c["env"].(map[string]any)
	// Re-evaluate the target for each request instead of caching helper output.
	env["CLAUDE_CODE_API_KEY_HELPER_TTL_MS"] = "0"
	for _, name := range claudeModelEnv {
		env[name] = model
	}
	for _, name := range claudeAuthEnv {
		env[name] = ""
	}
	return nil
}

func (t target) checkLaunchEnv(model string) error {
	if t.client != "claude" {
		return nil
	}
	if base := os.Getenv("ANTHROPIC_BASE_URL"); base != "" && base != apiBase {
		return errors.New("当前环境的 ANTHROPIC_BASE_URL 指向另一服务，请在干净环境重开配置工具")
	}
	for _, name := range claudeAuthEnv {
		if os.Getenv(name) != "" {
			return fmt.Errorf("当前环境已有 %s，请解除冲突后重开配置工具；原有登录未改动", name)
		}
	}
	for _, name := range claudeModelEnv {
		if id := os.Getenv(name); id != "" && id != model {
			return fmt.Errorf("当前环境已有 %s 的模型覆盖，请解除冲突后重开配置工具", name)
		}
	}
	for _, name := range []string{"CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST", "CLAUDE_CODE_USE_GATEWAY", "CLAUDE_CODE_SUBAGENT_MODEL_FORCE"} {
		if os.Getenv(name) != "" {
			return fmt.Errorf("当前环境已有 %s 的受管或模型覆盖配置，请确认客户端使用独立用户配置", name)
		}
	}
	return nil
}
