package plugin

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"cpa-key-policy/internal/policy"
)

var epoch = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func testPoolBalancer(t *testing.T) (*poolBalancer, *time.Time) {
	t.Helper()
	now := epoch
	b := &poolBalancer{now: func() time.Time { return now }}
	b.configure(time.Hour)
	now = now.Add(time.Hour)
	return b, &now
}

func balanceRequest(key, sid, model, request string) SchedulerPickRequest {
	return SchedulerPickRequest{Provider: "codex", Model: model, Options: SchedulerPickOptions{
		Headers:  map[string][]string{"Session_id": {sid}},
		Metadata: map[string]any{"caller_scope": key, "request_id": request},
	}}
}
func candidateIDs(ids ...string) []SchedulerAuthCandidate {
	out := make([]SchedulerAuthCandidate, len(ids))
	for i, id := range ids {
		out[i] = SchedulerAuthCandidate{ID: id}
	}
	return out
}
func callBalance(b *poolBalancer, key, sid, model, request string, allowed ...string) string {
	got := b.pick(key, balanceRequest(key, sid, model, request), candidateIDs(allowed...))
	if got != "" {
		b.selected(poolRequest{key, request}, got)
	}
	b.complete(poolRequest{key, request})
	return got
}

func TestPerKeyPoolBalancesSharedOccupancy(t *testing.T) {
	b, _ := testPoolBalancer(t)
	for i := 0; i < 4; i++ {
		if got := callBalance(b, "restricted", fmt.Sprint(i), "m", "r", "A"); got != "A" {
			t.Fatal(got)
		}
	}
	for i := 0; i < 8; i++ {
		if got := callBalance(b, "full", fmt.Sprint(i), "m", "r", "A", "B", "C"); got == "A" || got == "" {
			t.Fatal(i, got)
		}
	}
	for _, id := range []string{"A", "B", "C"} {
		if n := len(b.accounts[id]); n != 4 {
			t.Fatalf("%s has %d", id, n)
		}
	}
	if c := callBalance(b, "third", "new", "m", "r", "A", "B"); c != "A" && c != "B" {
		t.Fatal(c)
	}
}

func TestCompatibleModelsCountOneSessionPerAccount(t *testing.T) {
	b, _ := testPoolBalancer(t)
	if got := callBalance(b, "key", "same", "m1", "r1", "A"); got != "A" {
		t.Fatal(got)
	}
	if got := callBalance(b, "key", "same", "m2", "r2", "A", "B"); got != "A" {
		t.Fatal(got)
	}
	if n := len(b.accounts["A"]); n != 1 {
		t.Fatal(n)
	}
	if got := callBalance(b, "key", "same", "m3", "r3", "B"); got != "B" {
		t.Fatal(got)
	}
	if got := callBalance(b, "key", "fresh", "m1", "r4", "A", "B", "C"); got != "C" {
		t.Fatal(got)
	}
	if got := callBalance(b, "key", "same", "m1", "r5", "A", "B", "C"); got != "A" {
		t.Fatal(got)
	}
}

func TestPoolBalancerReservesAtomicallyAndRollsBackAborted(t *testing.T) {
	b, _ := testPoolBalancer(t)
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			k := fmt.Sprintf("key%d", i%3)
			s := fmt.Sprint(i)
			if b.pick(k, balanceRequest(k, s, "m", s), candidateIDs("A", "B", "C")) == "" {
				t.Error("not reserved")
			}
		}(i)
	}
	wg.Wait()
	for _, c := range []string{"A", "B", "C"} {
		if n := len(b.accounts[c]); n != 10 {
			t.Fatalf("%s holds %d", c, n)
		}
	}
	for i := 0; i < 30; i++ {
		b.complete(poolRequest{fmt.Sprintf("key%d", i%3), fmt.Sprint(i)})
	}
	if len(b.accounts) != 0 || len(b.requests) != 0 || len(b.sessions) != 0 {
		t.Fatal("aborted requests retained")
	}
}

func TestAdoptExistingHostBindingAndFailoverWithoutStaleRestore(t *testing.T) {
	now := epoch
	b := &poolBalancer{now: func() time.Time { return now }}
	b.configure(time.Hour)

	now = now.Add(10 * time.Second)
	hex := fmt.Sprintf("%012x", now.UnixMilli())
	newSID := hex[:8] + "-" + hex[8:] + "-7abc-aaaa-bbbbbbbbbbbb"
	if chosen := callBalance(b, "k", newSID, "m", "brand-new", "C"); chosen != "C" {
		t.Fatal("new UUIDv7 was not balanced", chosen)
	}
	for _, req := range []string{"old1", "old2"} {
		if got := b.pick("k", balanceRequest("k", "opaque", "m", req), candidateIDs("A", "B", "C")); got != "" {
			t.Fatal("old host binding was overridden", got)
		}
	}
	b.selected(poolRequest{"k", "old1"}, "C")
	if got := b.pick("k", balanceRequest("k", "opaque", "m", "failover"), candidateIDs("A", "B")); got == "" || got == "C" {
		t.Fatal("no failover", got)
	} else {
		b.selected(poolRequest{"k", "failover"}, got)
		b.selected(poolRequest{"k", "old2"}, "C")
		for _, req := range []string{"old1", "old2", "failover"} {
			b.complete(poolRequest{"k", req})
		}
		if stable := callBalance(b, "k", "opaque", "m", "next", "A", "B", "C"); stable != got {
			t.Fatalf("late callback restored unavailable: %s -> %s", got, stable)
		}
	}
	if len(b.accounts["C"]) != 1 {
		t.Fatal("old account retained duplicate old session")
	}
}

func TestPoolTTLActiveStreamsAndPolicyRevocation(t *testing.T) {
	b, now := testPoolBalancer(t)
	callBalance(b, "k", "idle", "m", "one", "A")
	if got := b.pick("other", balanceRequest("other", "long", "m", "two"), candidateIDs("A")); got != "A" {
		t.Fatal(got)
	}
	b.selected(poolRequest{"other", "two"}, "A")
	*now = now.Add(2 * time.Hour)
	if got := callBalance(b, "k", "fresh", "m", "three", "A", "B"); got != "B" {
		t.Fatal(got)
	}
	if len(b.accounts["A"]) != 1 {
		t.Fatal("idle lease kept or active lease expired")
	}
	b.complete(poolRequest{"other", "two"})
	b.revoke("k", &policy.AccountPool{IDs: []string{"A"}}, true)
	if len(b.accounts["B"]) != 0 || len(b.accounts["A"]) != 1 {
		t.Fatal("narrowed pool has stale count")
	}
	b.revoke("other", nil, false)
	if len(b.accounts) != 0 {
		t.Fatal("removed key has stale count")
	}
}

func TestPoolBalancerSkipsAnonymousAndCountsTokens(t *testing.T) {
	b, _ := testPoolBalancer(t)
	req := balanceRequest("k", "", "m", "x")
	if got := b.pick("k", req, candidateIDs("a")); got != "" {
		t.Fatal(got)
	}
	req = balanceRequest("k", "s", "m", "x")
	req.Options.Metadata["_count_tokens_operation"] = true
	if got := b.pick("k", req, candidateIDs("a")); got != "" {
		t.Fatal(got)
	}
	if len(b.sessions) != 0 {
		t.Fatal("no-op requests held a lease")
	}
}

func TestChildFirstPickAdoptsHostCredential(t *testing.T) {
	b, _ := testPoolBalancer(t)
	req := balanceRequest("key", "child", "m", "r")
	req.Options.Metadata["parent_session_id"] = "parent"
	if got := b.pick("key", req, candidateIDs("A", "B")); got != "" {
		t.Fatal(got)
	}
	b.selected(poolRequest{"key", "r"}, "B")
	b.complete(poolRequest{"key", "r"})
	if got := callBalance(b, "key", "child", "m", "r2", "A", "B"); got != "B" {
		t.Fatal(got)
	}
}
