package plugin

import (
	"bytes"
	"encoding/json"
	"net/url"
	"path/filepath"
	"testing"

	"cpa-key-policy/internal/policy"
)

func TestDirectoryFollowsAuthenticatedGrant(t *testing.T) {
	app := NewApp()
	keys := []policy.KeyConfig{
		{ID: "a", KeyHash: hashForTest(t, "test-key-a"), Enabled: true, AllowModelsEndpoint: true, Models: []policy.ModelRule{{Alias: "visible", Provider: "p", TargetModel: "underlying"}}},
		{ID: "b", KeyHash: hashForTest(t, "test-key-b"), Enabled: true, AllowModelsEndpoint: true, Models: []policy.ModelRule{{Alias: "another", Provider: "p", TargetModel: "another"}}},
		{ID: "closed", KeyHash: hashForTest(t, "test-key-closed"), Enabled: true},
	}
	if err := app.store.Configure(policy.Config{Enabled: true, StateFile: filepath.Join(t.TempDir(), "state.json"), Keys: keys}); err != nil {
		t.Fatal(err)
	}
	hostBody := []byte(`{"object":"list","data":[{"id":"underlying","object":"model","max_tokens":12345},{"id":"another","object":"model","created":9007199254740993},{"id":"secret-model"}]}`)
	metadata := func(id string) map[string]any {
		return map[string]any{"access_provider": "plugin:cpa-key-policy:cpa-key-policy", "frontend_auth_metadata": map[string]any{"provider": PluginID, "key_id": id}}
	}
	filter := func(meta map[string]any) []byte {
		t.Helper()
		args, err := json.Marshal(ResponseInterceptRequest{Kind: "model_list", SourceFormat: "openai", Metadata: meta, Body: hostBody})
		if err != nil {
			t.Fatal(err)
		}
		buf, err := app.HandleMethod(MethodResponseInterceptAfter, args)
		if err != nil {
			t.Fatal(err)
		}
		var env Envelope
		if err = json.Unmarshal(buf, &env); err != nil {
			t.Fatal(err)
		}
		var resp ResponseInterceptResponse
		if err = json.Unmarshal(env.Result, &resp); err != nil {
			t.Fatal(err)
		}
		return resp.Body
	}
	for _, tc := range []struct{ id, alias string }{{"a", "visible"}, {"b", "another"}, {"closed", ""}} {
		// Use query authentication (no Authorization header to look at later).
		d := app.store.Authenticate("GET", "/v1/models", nil, url.Values{"key": {"test-key-" + tc.id}}, nil)
		if d.Allowed != (tc.alias != "") {
			t.Fatalf("%s: allowed=%v", tc.id, d.Allowed)
		}
		body := filter(metadata(tc.id))
		var list struct {
			Data []modelEntry `json:"data"`
		}
		if err := json.Unmarshal(body, &list); err != nil {
			t.Fatal(err)
		}
		if tc.alias == "" {
			if list.Data == nil || len(list.Data) != 0 {
				t.Fatal(string(body))
			}
			continue
		}
		if len(list.Data) != 1 || list.Data[0]["id"] != tc.alias {
			t.Fatal(string(body))
		}
		if tc.id == "a" && (list.Data[0]["max_tokens"] != float64(12345) || bytes.Contains(body, []byte("underlying"))) {
			t.Fatal(string(body))
		}
		if tc.id == "b" && !bytes.Contains(body, []byte("9007199254740993")) {
			t.Fatal("host metadata lost precision", string(body))
		}
	}
	if got := filter(map[string]any{"access_provider": "config-api-key"}); len(got) != 0 {
		t.Fatal("modified native-key response")
	}
	if err := app.store.DeleteKey("a"); err != nil {
		t.Fatal(err)
	}
	for _, meta := range []map[string]any{nil, metadata("a"), metadata(""), {"access_provider": "plugin:cpa-key-policy:cpa-key-policy"}} {
		if got := filter(meta); !bytes.Contains(got, []byte(`"data":[]`)) {
			t.Fatalf("missing grant did not yield empty list: %s", got)
		}
	}
}

func TestAliasDirectoryFormats(t *testing.T) {
	rules := []policy.ModelRule{{Alias: "a", TargetModel: "target"}, {Alias: "A", TargetModel: "other"}, {Alias: "v", TargetModel: "missing"}}
	cases := []struct{ format, body, field, id, first, last string }{
		{"openai", `{"object":"list","data":[{"id":"target","object":"model","context_window":1000},{"id":"hidden"}]}`, "data", "id", "a", "v"},
		{"openai", `{"models":[{"slug":"target","display_name":"target","supports_tool_search":true,"upgrade":{"model":"hidden"}},{"slug":"hidden"}]}`, "models", "slug", "a", "v"},
		{"claude", `{"data":[{"id":"target","display_name":"target"},{"id":"hidden"}],"has_more":false,"first_id":"target","last_id":"hidden"}`, "data", "id", "a", "v"},
		{"gemini", `{"models":[{"name":"models/target","displayName":"target","outputTokenLimit":1000},{"name":"models/hidden"}]}`, "models", "name", "models/a", "models/v"},
		{"openai", `{"data":[{"id":"target","model":"target","name":"target","api_backend":"responses"}]}`, "data", "id", "a", "v"},
	}
	for _, tc := range cases {
		t.Run(tc.format+"-"+tc.id, func(t *testing.T) {
			body := directoryBody(tc.format, []byte(tc.body), rules)
			var envelope map[string]json.RawMessage
			var rows []modelEntry
			if err := json.Unmarshal(body, &envelope); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(envelope[tc.field], &rows); err != nil {
				t.Fatal(err)
			}
			if len(rows) != 2 || rows[0][tc.id] != tc.first || rows[1][tc.id] != tc.last || bytes.Contains(body, []byte("hidden")) || bytes.Contains(body, []byte("target")) {
				t.Fatal(string(body))
			}
			if tc.id == "slug" && rows[0]["supports_tool_search"] != true {
				t.Fatal("lost target capabilities", string(body))
			}
			if tc.format == "claude" && (string(envelope["first_id"]) != "\"a\"" || string(envelope["last_id"]) != "\"v\"") {
				t.Fatal(string(body))
			}
		})
	}
}

func TestCatalogPathsRespectGrant(t *testing.T) {
	app, secret := configureTestApp(t)
	headers := map[string][]string{"Authorization": {"Bearer " + secret}}
	for _, path := range []string{"/v1/models", "/v1/models/fast", "/proxy/v1/models/fast", "/v1beta/models", "/v1beta/models/fast", "/muse-code/models"} {
		if app.store.Authenticate("GET", path, headers, nil, nil).Allowed {
			t.Fatal("disabled catalog accepted " + path)
		}
	}
	key := app.store.FindByAPIKey(secret)
	key.AllowModelsEndpoint = true
	if err := app.store.UpsertKey(*key, false); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/models/fast", "/proxy/v1/models/fast", "/v1beta/models", "/muse-code/models"} {
		if !app.store.Authenticate("GET", path, headers, nil, nil).Allowed {
			t.Fatal("enabled catalog rejected " + path)
		}
	}
	if app.store.Authenticate("GET", "/v1beta/models/gpt-5-codex", headers, nil, nil).Allowed {
		t.Fatal("exposed underlying Gemini model detail")
	}
	if app.store.Authenticate("GET", "/v1beta/models/fast", headers, nil, nil).Allowed {
		t.Fatal("exposed unrelated native model for a virtual alias")
	}
	// POST is generation and remains subject to regular per-model auth.
	if app.store.Authenticate("POST", "/v1beta/models/unauthorized:generateContent", headers, nil, nil).Allowed {
		t.Fatal("unauthorized generation accepted")
	}
}
