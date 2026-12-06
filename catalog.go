package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Use the original, database-unique group name. Both endpoints return their
// unlocalized name for Accept-Language: *. Display translations are not unique.
type catalogAPI struct {
	http           *http.Client
	gateway, plaza string
}

func productionCatalog() *catalogAPI {
	return &catalogAPI{http: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		gateway: "https://api.aixim.cc/v1", plaza: "https://console.aixim.cc/api/v1/model-plaza"}
}

type billingGroup struct {
	Name        string `json:"group_name"`
	Description string `json:"group_description"`
}
type plazaModel struct {
	Name                string `json:"name"`
	RequestBillingBasis string `json:"request_billing_basis"`
	Pricing             struct {
		Mode string `json:"billing_mode"`
	} `json:"pricing"`
}
type plazaGroup struct {
	ID          int64        `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Platform    string       `json:"platform"`
	Status      string       `json:"catalog_status"`
	Models      []plazaModel `json:"models"`
}

func (c *catalogAPI) read(ctx context.Context, endpoint, client, key string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errors.New("无法建立目录请求。")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", "*")
	req.Header.Set("User-Agent", "AIXIM-Setup/0.2")
	if key != "" {
		if client == "claude" {
			req.Header.Set("x-api-key", key)
			req.Header.Set("anthropic-version", "2023-06-01")
		} else {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("暂时无法连接 AIXIM，请检查网络后重试。")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if key != "" {
			switch resp.StatusCode {
			case 401:
				return errors.New("AIXIM 未接受这把密钥，请检查是否完整、有效。")
			case 403:
				return errors.New("这把密钥的分组、状态或出口限制暂不允许访问。")
			}
		}
		return fmt.Errorf("AIXIM 目录返回 HTTP %d，请稍后重新检查。", resp.StatusCode)
	}
	// No supplier text or authenticated response bodies enter UI errors/logs.
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(into); err != nil {
		return errors.New("AIXIM 返回的目录暂时无法读取。")
	}
	return nil
}

func (c *catalogAPI) Models(ctx context.Context, client, key string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	var binding billingGroup
	if err := c.read(ctx, c.gateway+"/sub2api/billing?include=group", client, key, &binding); err != nil {
		return nil, err
	}
	if binding.Name == "" {
		return nil, errors.New("密钥未返回绑定分组，请在 AIXIM 密钥页核对。")
	}
	var public struct {
		Code int `json:"code"`
		Data struct {
			Groups []plazaGroup `json:"groups"`
		} `json:"data"`
	}
	// Public metadata must never receive a customer's bearer credential.
	if err := c.read(ctx, c.plaza, "", "", &public); err != nil {
		return nil, err
	}
	if public.Code != 0 || public.Data.Groups == nil {
		return nil, errors.New("当前公开模型目录不可用，请稍后重试。")
	}
	var group *plazaGroup
	for i := range public.Data.Groups {
		candidate := &public.Data.Groups[i]
		if candidate.Name != binding.Name {
			continue
		}
		if group != nil || candidate.Description != binding.Description {
			return nil, errors.New("分组资料正在变更，请重新检查密钥。")
		}
		group = candidate
	}
	if group == nil || group.ID <= 0 || group.Status != "models_available" {
		return nil, errors.New("当前公开目录未列出这把密钥的有效分组或模型。专属分组请使用本站密钥页的接入说明。")
	}
	if !compatiblePlatform(client, group.Platform) {
		return nil, errors.New("此分组未提供所选客户端的已支持接入方式，请换用对应分组的密钥。")
	}
	var scoped struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := c.read(ctx, c.gateway+"/models", client, key, &scoped); err != nil {
		return nil, err
	}
	available := make(map[string]bool, len(scoped.Data))
	for _, m := range scoped.Data {
		available[m.ID] = true
	}
	out := make([]string, 0, len(group.Models))
	for _, m := range group.Models {
		if !available[m.Name] || m.Pricing.Mode != "token" || m.RequestBillingBasis != "" || !textModel(m.Name) {
			continue
		}
		out = append(out, m.Name)
		delete(available, m.Name)
	}
	if len(out) == 0 {
		return nil, errors.New("此密钥没有可导入的文本模型，请选择支持该客户端的文本分组。")
	}
	return out, nil
}

// The public directory exposes native platform contracts, but not private
// per-group cross-protocol switches. Never infer an opt-in bridge from a name.
func compatiblePlatform(client, platform string) bool {
	return (client == "claude" && platform == "anthropic") || (client == "codex" && platform == "openai")
}

func textModel(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if r <= 0x20 || r == 0x7f {
			return false
		}
	}
	name := strings.ToLower(id)
	if name == "codex-auto-review" {
		return false // Reserved by Codex for automatic review, not a user-selected model.
	}
	for _, part := range strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '.' || r == '/' }) {
		switch part {
		case "image", "video", "audio", "tts", "transcribe", "realtime", "embedding", "moderation":
			return false
		}
	}
	for _, prefix := range []string{"dall-e-", "whisper-", "sora-", "imagen-", "veo-", "kling-", "wan-", "seedance-"} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	return true
}
