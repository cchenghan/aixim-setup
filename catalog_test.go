package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestModelsUseExactGroupAndAuthenticatedDirectory(t *testing.T) {
	for _, item := range []struct{ client, platform, model string }{
		{"codex", "openai", "glm-5.2"},
		{"claude", "anthropic", "claude-opus-4-5"},
	} {
		t.Run(item.client, func(t *testing.T) {
			const key = "fixture-key"
			const name = "选中的组"
			const description = "供应档"
			siteModel := func(id, mode string) map[string]any {
				return map[string]any{"name": id, "pricing": map[string]string{"billing_mode": mode}}
			}
			tool := siteModel("search", "token")
			tool["request_billing_basis"] = "success"
			items := []map[string]any{
				siteModel(item.model, "token"), siteModel("off-route", "token"),
				siteModel("gpt-image-2", "image"), siteModel("codex-auto-review", "token"), tool,
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.Header.Get("Accept-Language") != "*" {
					t.Errorf("unexpected request method or language")
				}
				var response any
				if r.URL.Path == "/plaza" {
					if r.Header.Get("Authorization") != "" || r.Header.Get("x-api-key") != "" {
						t.Error("public catalogue received credential")
					}
					groups := []map[string]any{{"id": 1, "name": name, "description": description,
						"platform": item.platform, "catalog_status": "models_available", "models": items}}
					response = map[string]any{"code": 0, "data": map[string]any{"groups": groups}}
				} else {
					if item.client == "codex" && r.Header.Get("Authorization") != "Bearer "+key ||
						item.client == "claude" && (r.Header.Get("x-api-key") != key || r.Header.Get("anthropic-version") == "") {
						t.Error("client credential header missing")
					}
					switch r.URL.Path {
					case "/v1/sub2api/billing":
						if r.URL.Query().Get("include") != "group" {
							t.Error("missing group lookup")
						}
						response = map[string]string{"group_name": name, "group_description": description}
					case "/v1/models":
						var rows []map[string]string
						for _, id := range []string{item.model, "extra-from-supplier", "gpt-image-2", "codex-auto-review", "search"} {
							rows = append(rows, map[string]string{"id": id})
						}
						response = map[string]any{"data": rows}
					default:
						http.NotFound(w, r)
						return
					}
				}
				_ = json.NewEncoder(w).Encode(response)
			}))
			defer server.Close()
			api := catalogAPI{http: server.Client(), gateway: server.URL + "/v1", plaza: server.URL + "/plaza"}
			got, err := api.Models(context.Background(), item.client, key)
			if err != nil || !reflect.DeepEqual(got, []string{item.model}) {
				t.Fatalf("got %v, error %v", got, err)
			}
		})
	}
}
