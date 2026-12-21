package plugin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"cpa-key-policy/internal/policy"
)

func TestGeminiNeonRequestRouting(t *testing.T) {
	const base = "gemini-4-neon"
	app, secret := configureTestApp(t)
	headers := http.Header{"X-Goog-Api-Key": {secret}}
	key := app.store.FindByAPIKey(secret)
	key.AccountPool = &policy.AccountPool{IDs: []string{"primary"}}
	key.AllowModelsEndpoint = true
	if err := app.store.UpsertKey(*key, true); err != nil {
		t.Fatal(err)
	}
	source := []policy.AccountModels{
		{ID: "primary", Provider: "antigravity", Models: []string{base + "-low", base + "-medium", base + "-high", base + "-xhigh"}},
		{ID: "other", Provider: "antigravity", Models: []string{base + "-high"}},
		{ID: "unrelated", Provider: "codex", Models: []string{base + "-low"}},
	}
	app.SetAccountSource(func() ([]policy.AccountModels, error) { return source, nil })
	request := func(action string, body []byte) policy.AuthDecision {
		return app.store.Authenticate("POST", "/v1beta/models/"+base+":"+action, headers, nil, body)
	}
	body := func(level string) []byte {
		return []byte(fmt.Sprintf(`{"contents":[{"parts":[{"functionResponse":{"response":{"model":"nested"}}}]}],"generationConfig":{"thinkingConfig":{"thinkingLevel":%q}}}`, level))
	}
	route := func(level string) ModelRouteResponse {
		raw, _ := json.Marshal(ModelRouteRequest{Headers: headers, SourceFormat: "gemini", RequestedModel: base, Body: body(level), AvailableProviders: []string{"antigravity"}})
		b, err := app.HandleMethod(MethodModelRoute, raw)
		var r ModelRouteResponse
		if err != nil || unmarshalOK(b, &r) != nil {
			t.Fatal("router error", err)
		}
		return r
	}
	levels := []string{"LOW", "medium", "HIGH", "XHIGH"}
	for _, l := range levels {
		d := request("streamGenerateContent", body(l))
		if !d.Allowed || d.Rule.TargetModel != base+"-"+strings.ToLower(l) {
			t.Fatal(l, d.Reason, d.Rule)
		}
	}
	// Route in reverse order to catch key + alias FIFO mixing concurrent levels.
	for i := len(levels) - 1; i >= 0; i-- {
		r := route(levels[i])
		if !r.Handled || r.Target != "antigravity" || r.TargetModel != base+"-"+strings.ToLower(levels[i]) {
			t.Fatal(r)
		}
	}
	for _, action := range []string{"generateContent", "countTokens"} {
		if d := request(action, []byte("{}")); !d.Allowed || d.Rule.TargetModel != base+"-medium" {
			t.Fatal(d)
		}
	}
	for _, b := range [][]byte{body("bogus"), []byte("{"), []byte(`{"generationConfig":{"thinkingConfig":{"thinkingLevel":42}}}`)} {
		if request("generateContent", b).Allowed {
			t.Fatal("unexpected acceptance")
		}
	}
	if app.store.Authenticate("POST", "/v1/responses", headers, nil, []byte(`{"model":"gemini-4-neon"}`)).Allowed {
		t.Fatal("leaked to Responses")
	}
	rules := app.store.CatalogModels(key.ID)
	if bytes.Count(directoryBody("gemini", []byte(`{"models":[]}`), rules), []byte(`"models/gemini-4-neon"`)) != 1 ||
		bytes.Contains(directoryBody("openai", []byte(`{"data":[]}`), rules), []byte(`"gemini-4-neon"`)) {
		t.Fatal("wrong model listing")
	}
	source[0].Models = []string{base + "-low"}
	if request("generateContent", body("high")).Allowed || route("high").Handled {
		t.Fatal("outside pool")
	}
	if request("generateContent", []byte("{}")).Allowed {
		t.Fatal("unexpected fallback")
	}
	source[0].Models = nil
	if request("generateContent", body("low")).Allowed {
		t.Fatal("unrelated account granted")
	}
	source[0].Models = []string{base, base + "-high"}
	source[0].Provider = "gemini"
	if d := request("streamGenerateContent", body("HIGH")); !d.Allowed || d.Rule.Provider != "gemini" || d.Rule.TargetModel != base {
		t.Fatal("direct Gemini route changed", d)
	}
}

func TestGeminiNeonBilling(t *testing.T) {
	app, secret := configureTestApp(t)
	const tier = "gemini-4-neon-high"
	app.SetAccountSource(func() ([]policy.AccountModels, error) {
		return []policy.AccountModels{{ID: "allowed", Provider: "antigravity", Models: []string{tier}}}, nil
	})
	input, output, cache := 3.0, 15.0, .15
	if err := app.store.UpdatePrices([]policy.KeyAliasRef{{Alias: tier, InputPricePerMillion: &input, OutputPricePerMillion: &output, CacheReadPricePerMillion: &cache}}); err != nil {
		t.Fatal(err)
	}
	bill := func() {
		r := UsageHandleRequest{Provider: "antigravity", APIKey: "team-a", Alias: "gemini-4-neon", Model: tier, Detail: UsageDetail{InputTokens: 1000000, CachedTokens: 200000, OutputTokens: 100000}}
		raw, _ := json.Marshal(r)
		if _, err := app.HandleMethod(MethodUsageHandle, raw); err != nil {
			t.Fatal(err)
		}
	}
	bill()
	key := app.store.FindByAPIKey(secret)
	if cost := app.store.UsageSummaryFor(*key).DailyUSD; !nearly(cost, 3.93) {
		t.Fatal("global tier", cost)
	}
	override := 2.0
	key.Aliases = []policy.KeyAliasRef{{Alias: tier, OutputPricePerMillion: &override}}
	key.Models = nil
	if err := app.store.UpsertKey(*key, true); err != nil {
		t.Fatal(err)
	}
	bill()
	if cost := app.store.UsageSummaryFor(*key).DailyUSD; !nearly(cost, 6.56) {
		t.Fatal("override", cost)
	}
}
