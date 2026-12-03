package plugin

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"

	"cpa-key-policy/internal/policy"
)

func TestHostSelectionReturnsExclusionsWithoutPickingAnAccount(t *testing.T) {
	app, _ := configureTestApp(t)
	app.hostAccountSelection.Store(true)
	k := policy.KeyConfig{ID: "scope-test", Enabled: true, KeyHash: hashForTest(t, "scope-test-secret"), Models: []policy.ModelRule{{Alias: "scope-model", Provider: "codex", TargetModel: "scope-upstream", Group: "pro"}}}
	if err := app.store.UpsertKey(k, true); err != nil {
		t.Fatal(err)
	}
	request := SchedulerPickRequest{Provider: "codex", Model: "scope-upstream", Options: SchedulerPickOptions{Headers: map[string][]string{"Authorization": {"Bearer scope-test-secret"}}, Metadata: map[string]any{"requested_model": "scope-model"}}, Candidates: []SchedulerAuthCandidate{
		{ID: "A", Priority: 1, Attributes: map[string]string{"plan_type": "pro"}}, {ID: "B", Priority: 0, Attributes: map[string]string{"plan_type": "pro"}}, {ID: "wrong-tier", Priority: 10, Attributes: map[string]string{"plan_type": "free"}}, {ID: "paused", Weight: 0, Attributes: map[string]string{"plan_type": "pro"}},
	}}
	raw, err := app.filterForHost(request)
	if err != nil {
		t.Fatal(err)
	}
	var response SchedulerPickResponse
	if err := unmarshalOK(raw, &response); err != nil {
		t.Fatal(err)
	}
	if response.Handled || response.AuthID != "" || len(response.ExcludeCandidates) != 2 || response.ExcludeCandidates[0] != "wrong-tier" || response.ExcludeCandidates[1] != "paused" {
		t.Fatalf("unexpected filter: %+v", response)
	}
	if !app.registration().Capabilities.SchedulerAcrossPriorities {
		t.Fatal("group filter must see lower tiers")
	}
}

func TestHostSelectionChecksAuthenticatedQueryScopeAndNativeKey(t *testing.T) {
	app, secret := configureTestApp(t)
	key := app.store.FindByAPIKey(secret)
	scope := fmt.Sprintf("%x", sha256.Sum256([]byte("cli-proxy-api:caller-scope:v1\x00"+key.ID)))
	if got := app.store.SchedulerKey("", scope); got == nil || got.ID != key.ID {
		t.Fatal("query-authenticated key must retain its credential policy")
	}
	if got := app.store.SchedulerKey(secret, "different-host-principal"); got != nil {
		t.Fatal("a different authenticated principal must not inherit a key policy")
	}
	raw, err := app.filterForHost(SchedulerPickRequest{Options: SchedulerPickOptions{Headers: map[string][]string{"Authorization": {"Bearer native-key"}}}})
	if err != nil {
		t.Fatal(err)
	}
	var response SchedulerPickResponse
	if err := unmarshalOK(raw, &response); err != nil || response.Handled || len(response.ExcludeCandidates) != 0 {
		t.Fatalf("native request not delegated intact: %+v, %v", response, err)
	}
}

func TestHostSelectionRejectsUnknownGroupAndUnresolvableTarget(t *testing.T) {
	app, plain := configureTestApp(t)
	key := app.store.FindByAPIKey(plain)
	request := SchedulerPickRequest{Provider: "codex", Model: "does-not-match", Options: SchedulerPickOptions{Headers: map[string][]string{"Authorization": {"Bearer " + plain}}, Metadata: map[string]any{"requested_model": key.Models[0].Alias}}}
	raw, err := app.filterForHost(request)
	if err != nil {
		t.Fatal(err)
	}
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil || env.OK || env.Error == nil {
		t.Fatalf("failed to reject ungranted route: %s", raw)
	}
	rule := policy.ModelRule{Alias: "alias", Provider: "codex", TargetModel: "target", Group: "pro"}
	k := policy.KeyConfig{Models: []policy.ModelRule{rule}}
	rule.Group = "free"
	k.Models = append(k.Models, rule)
	request.Model = "target"
	if _, ok := routedGroup(&k, "alias", request, ""); ok {
		t.Fatal("ambiguous group must not broaden credential access")
	}
	if group, ok := routedGroup(&k, "alias", request, "pro"); !ok || group != "pro" {
		t.Fatal("host-provided route group should disambiguate")
	}
}
