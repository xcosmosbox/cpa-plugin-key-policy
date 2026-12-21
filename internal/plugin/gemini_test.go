package plugin

import (
	"encoding/json"
	"net/http"
	"testing"

	"cpa-key-policy/internal/policy"
)

func TestGeminiPublicNames(t *testing.T) {
	app, secret := configureTestApp(t)
	h := http.Header{"X-Goog-Api-Key": {secret}}
	key := app.store.FindByAPIKey(secret)
	key.AccountPool = &policy.AccountPool{IDs: []string{"allowed"}}
	key.AllowModelsEndpoint = true
	if err := app.store.UpsertKey(*key, true); err != nil {
		t.Fatal(err)
	}
	source := []policy.AccountModels{
		{ID: "allowed", Provider: "antigravity", Models: []string{
			"gemini-4-carbon-medium", "gemini-4-carbon-low", "gemini-4-hydrogen-high", "gemini-4-hydrogen-medium",
			"gemini-4-neon-medium", "gemini-4-neon-xhigh", "gemini-helium-medium", "gemini-3.8-flash-tiered", "gemini-3.5-flash-lite",
		}},
		{ID: "outside", Provider: "antigravity", Models: []string{"gemini-4-carbon-high"}},
	}
	app.SetAccountSource(func() ([]policy.AccountModels, error) { return source, nil })
	for _, tt := range []struct{ model, format, body, want string }{
		{"gemini-4-carbon", "gemini", `{"generation_config":{"thinking_config":{"thinking_level":"low"}}}`, "gemini-4-carbon-low"},
		{"gemini-4-carbon", "gemini", `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH"}}}`, ""},
		{"gemini-4-hydrogen", "interactions", `{"model":"models/gemini-4-hydrogen","generation_config":{"thinking_level":"high"}}`, "gemini-4-hydrogen-high"},
		{"gemini-4-neon", "interactions", `{"model":"gemini-4-neon","reasoning":{"effort":"xhigh"}}`, "gemini-4-neon-xhigh"},
		{"gemini-3.8-flash", "gemini", `{}`, "gemini-3.8-flash-tiered"},
		{"gemini-helium", "gemini", `{}`, "gemini-helium-medium"},
		{"gemini-3.5-flash-lite", "gemini", `{"contents":[{"parts":[{"functionResponse":{"response":{"model":"nested-value"}}}]}]}`, "gemini-3.5-flash-lite"},
		{"gemini-4-carbon-high", "gemini", `{"model":"gemini-3.5-flash-lite"}`, ""},
	} {
		path := "/v1beta/models/" + tt.model + ":generateContent"
		if tt.format == "interactions" {
			path = "/v1beta/interactions"
		}
		d := app.store.Authenticate(http.MethodPost, path, h, nil, []byte(tt.body))
		if d.Allowed != (tt.want != "") || d.Rule.TargetModel != tt.want {
			t.Fatal(tt, d.Reason, d.Rule)
		}
		r, _, ok := app.store.RouteRequest(h, nil, tt.model, tt.format, []byte(tt.body))
		if ok != (tt.want != "") || r.TargetModel != tt.want {
			t.Fatal("route", tt, r)
		}
	}
	h.Set(policy.GeminiDetailHeader, "gemini-4-neon")
	if !app.store.Authenticate("GET", "/v1beta/models", h, nil, nil).Allowed {
		t.Fatal("missing permitted detail")
	}
	metadata := map[string]any{"access_provider": "plugin:cpa-key-policy:cpa-key-policy", "frontend_auth_metadata": map[string]any{"provider": PluginID, "key_id": key.ID}}
	result := app.modelDirectory(ResponseInterceptRequest{SourceFormat: "gemini", Metadata: metadata, RequestHeaders: h, Body: []byte(`{"models":[{"name":"models/gemini-4-neon-medium","outputTokenLimit":6000},{"name":"models/unrelated"}]}`)})
	var detail map[string]any
	if json.Unmarshal(result.Body, &detail) != nil || detail["name"] != "models/gemini-4-neon" || detail["outputTokenLimit"] != float64(6000) {
		t.Fatalf("detail %s", result.Body)
	}
	h.Set(policy.GeminiDetailHeader, "gemini-4-carbon-high")
	if app.store.Authenticate("GET", "/v1beta/models", h, nil, nil).Allowed {
		t.Fatal("ungranted detail")
	}
}
