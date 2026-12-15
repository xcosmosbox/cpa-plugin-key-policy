package plugin

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"cpa-key-policy/internal/policy"
)

func TestSharedPriceManagementAndUsage(t *testing.T) {
	app, _ := configureTestApp(t)
	source := func() ([]policy.AccountModels, error) {
		return []policy.AccountModels{
			{ID: "a", Provider: "codex", Models: []string{"core", "gpt-5-codex"}},
			{ID: "b", Provider: "codex", Models: []string{"private", "core"}},
		}, nil
	}
	app.SetAccountSource(source)
	request := func(method, path, body string, status int) {
		t.Helper()
		msg, _ := json.Marshal(ManagementRequest{Method: method, Path: "/v0/management/plugins/cpa-key-policy" + path, Body: []byte(body)})
		raw, err := app.HandleMethod(MethodManagementHandle, msg)
		if err != nil {
			t.Fatal(err)
		}
		resp := managementResponseFromEnvelope(t, raw)
		if resp.StatusCode != status {
			t.Fatalf("%s %s got %d want %d", method, path, resp.StatusCode, status)
		}
	}
	request("PATCH", "/prices", `{"prices":[{"alias":"core","input_price_per_million":2,"output_price_per_million":10,"cache_read_price_per_million":0.075},{"alias":"private","billing_mode":"per_call","per_call_usd":1}]}`, 200)
	request("POST", "/keys", `{"id":"fresh","allow_models_endpoint":true,"account_pool":{"ids":["a"]}}`, 201)
	request("POST", "/keys", `{"id":"edited","aliases":[{"alias":"core","output_price_per_million":0}]}`, 201)
	charge := func(key string, want float64) {
		t.Helper()
		got := app.store.RecordUsage(key, "core", "core", false, policy.UsageDetail{InputTokens: 1000000, OutputTokens: 1000000, CacheReadTokens: 200000})
		if !nearly(got, want) {
			t.Fatalf("%s got %v want %v", key, got, want)
		}
	}
	charge("fresh", 11.615)
	charge("edited", 1.615)
	before := app.store.AliasesSnapshot()
	request("PATCH", "/prices", `{"prices":[{"alias":"core","input_price_per_million":600},{"alias":"private","per_call_usd":-1}]}`, 400)
	request("PATCH", "/prices", `{"prices":[{"alias":"missing","output_price_per_million":1}]}`, 400)
	if !reflect.DeepEqual(before, app.store.AliasesSnapshot()) {
		t.Fatal("partial price update")
	}
	request("PATCH", "/prices", `{"prices":[{"alias":"CORE","input_price_per_million":4,"output_price_per_million":20,"targets":[{"provider":"other","target_model":"private"}]}]}`, 200)
	charge("fresh", 23.215)
	charge("edited", 3.215)
	key, rows, ok := app.store.AliasUsageFor("fresh")
	if !ok || len(key.Aliases) != 0 || !reflect.DeepEqual(app.store.AvailableModelIDs(key), []string{"core", "gpt-5-codex"}) {
		t.Fatal("pricing changed grants or pinned defaults")
	}
	if len(rows) != 2 || rows[0].Alias != "core" || !rows[0].InConfig {
		t.Fatal("unexpected inherited usage", rows)
	}
	if !nearly(app.store.UsageSummaryFor(key).DailyUSD, 34.83) {
		t.Fatal("history was recalculated")
	}
	request("PATCH", "/keys", `{"id":"edited","aliases":[{"alias":"core","billing_mode":"per_call","per_call_usd":0.04}]}`, 200)
	charge("edited", 0.04)
	if err := app.store.FlushUsage(); err != nil {
		t.Fatal(err)
	}
	cfg := policy.Config{Enabled: true, StateFile: app.store.StatePath()}
	if err := app.store.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	charge("edited", 0.04)
	charge("fresh", 23.215)
	request("PATCH", "/keys", `{"id":"edited","aliases":[]}`, 200)
	charge("edited", 23.215)
	request("PATCH", "/keys", `{"id":"fresh","aliases":[{"alias":"gpt-5-codex","input_price_per_million":8}]}`, 200)
	if got := app.store.RecordUsage("fresh", "", "gpt-5-codex", false, policy.UsageDetail{InputTokens: 1000000}); got != 8 {
		t.Fatal(got)
	}
	if got := app.store.RecordUsage("edited", "", "gpt-5-codex", false, policy.UsageDetail{InputTokens: 1000000}); got != 0 {
		t.Fatal("override leaked")
	}
}

func TestPriceChangePreservesMultiTargetDispatch(t *testing.T) {
	s := policy.NewStore()
	a := policy.AliasMapping{Alias: "multi", Dispatch: "priority", Targets: []policy.AliasTarget{
		{Provider: "codex", TargetModel: "first", Group: "pro"},
		{Provider: "codex", TargetModel: "second", Group: "team"},
	}}
	if err := s.Configure(policy.Config{Enabled: true, StateFile: filepath.Join(t.TempDir(), "state"), Aliases: []policy.AliasMapping{a}}); err != nil {
		t.Fatal(err)
	}
	v := 2.5
	if err := s.UpdatePrices([]policy.KeyAliasRef{{Alias: "multi", OutputPricePerMillion: &v}}); err != nil {
		t.Fatal(err)
	}
	got := s.AliasesSnapshot()[0]
	if got.Dispatch != "priority" || !reflect.DeepEqual(got.Targets, a.Targets) || got.OutputPricePerMillion != v {
		t.Fatal(got)
	}
}
