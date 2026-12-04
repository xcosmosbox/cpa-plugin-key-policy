package plugin

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"cpa-key-policy/internal/policy"
)

func TestAccountPoolsChangeLiveModelsAndRouteCandidates(t *testing.T) {
	app, secret := configureTestApp(t)
	key := app.store.FindByAPIKey(secret)
	key.AllowModelsEndpoint = true
	source := []policy.AccountModels{
		{ID: "pro-A", Provider: "codex", Models: []string{"shared", "a-only"}},
		{ID: "pro-B", Provider: "codex", Models: []string{"shared", "b-only"}},
		{ID: "plus-C", Provider: "codex", Models: []string{"shared", "c-only"}},
	}
	app.SetAccountSource(func() ([]policy.AccountModels, error) { return source, nil })
	save := func(p *policy.AccountPool) {
		t.Helper()
		key.AccountPool = p
		if err := app.store.UpsertKey(*key, true); err != nil {
			t.Fatal(err)
		}
	}
	ids := func() []string { return app.store.AvailableModelIDs(*key) }
	save(nil)
	if !slices.Equal(ids(), []string{"a-only", "b-only", "c-only", "shared"}) {
		t.Fatal(ids())
	}
	// New credentials automatically join 'all' while explicit pools are stable.
	source = append(source, policy.AccountModels{ID: "pro-D", Provider: "codex", Models: []string{"d-only"}})
	if !slices.Contains(ids(), "d-only") {
		t.Fatal(ids())
	}
	save(&policy.AccountPool{IDs: []string{"pro-A", "plus-C"}})
	if !slices.Equal(ids(), []string{"a-only", "c-only", "shared"}) {
		t.Fatal(ids())
	}
	headers := http.Header{"Authorization": {"Bearer " + secret}}
	req := app.store.Authenticate("POST", "/v1/responses", headers, nil, []byte(`{"model":"b-only"}`))
	if req.Allowed {
		t.Fatal("model outside account selection was allowed")
	}
	if !app.store.Authenticate("POST", "/v1/responses", headers, nil, []byte(`{"model":"c-only"}`)).Allowed {
		t.Fatal("selected Plus account unavailable")
	}
	candidates := []SchedulerAuthCandidate{{ID: "pro-A"}, {ID: "plus-C"}, {ID: "pro-B"}, {ID: "pro-D"}}
	msg := SchedulerPickRequest{Provider: "codex", Model: "shared", Options: SchedulerPickOptions{Headers: headers}, Candidates: candidates}
	f := func(req SchedulerPickRequest) []byte {
		r, _ := json.Marshal(req)
		raw, err := app.pickScheduler(r)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	var choice SchedulerPickResponse
	if err := unmarshalOK(f(msg), &choice); err != nil || choice.Handled || !slices.Equal(choice.ExcludeCandidates, []string{"pro-B", "pro-D"}) {
		t.Fatalf("unexpected pool %+v %v", choice, err)
	}
	msg.Candidates = candidates[2:]
	if unmarshalOK(f(msg), &choice) == nil {
		t.Fatal("failover escaped empty pool")
	}
	save(&policy.AccountPool{IDs: []string{}})
	if len(ids()) != 0 {
		t.Fatal("empty pool treated as all")
	}
	saved := app.store.FindByAPIKey(secret)
	if saved.AccountPool == nil || saved.AccountPool.Allows("pro-A") {
		t.Fatal("empty pool did not persist")
	}
	app.SetAccountSource(func() ([]policy.AccountModels, error) { return nil, errors.New("catalog not ready") })
	save(nil)
	if len(ids()) > 0 {
		t.Fatal("unknown inventory granted access")
	}
}
