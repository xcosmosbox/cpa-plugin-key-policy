package plugin

import (
	"net/http"
	"strings"

	"cpa-key-policy/internal/policy"
)

// Keep credential policy in the plugin and session bindings in CPA. A handled
// AuthID bypasses the configured host selector; exclusions survive a decline.
func (a *App) filterForHost(req SchedulerPickRequest) ([]byte, error) {
	meta := req.Options.Metadata
	scope, _ := meta["caller_scope"].(string)
	secret := policy.ExtractAPIKey(http.Header(req.Options.Headers), nil)
	key := a.store.SchedulerKey(secret, scope)
	if key == nil {
		return OKEnvelope(SchedulerPickResponse{})
	}
	if !key.Enabled {
		return ErrorEnvelope("auth_not_found", "credential policy key was disabled", http.StatusServiceUnavailable), nil
	}
	requested, _ := meta["requested_model"].(string)
	group := schedulerGroupFromMetadata(meta)
	if a.store.AccountSource != nil {
		group = "" // Per-key credential IDs replace tier selection.
	} else if !a.store.GlobalWeightedRoundRobin() {
		var ok bool
		group, ok = routedGroup(key, requested, req, group)
		if !ok {
			return ErrorEnvelope("auth_not_found", "no unambiguous credential group for the selected policy route", http.StatusServiceUnavailable), nil
		}
	} else {
		group = ""
	}
	excluded := make([]string, 0)
	eligible := make([]SchedulerAuthCandidate, 0, len(req.Candidates))
	for _, c := range req.Candidates {
		// CPA already evaluated cooldowns for this particular model. The account-wide
		// status can still say "error" after this model has recovered.
		if !key.AccountPool.Allows(c.ID) || schedulerCandidateWeight(c) <= 0 ||
			(group != "" && !a.candidateMatchesGroup(c, group)) {
			excluded = append(excluded, c.ID)
		} else {
			eligible = append(eligible, c)
		}
	}
	if len(excluded) == len(req.Candidates) {
		return ErrorEnvelope("auth_not_found", "no available credential in the selected policy group", http.StatusServiceUnavailable), nil
	}
	if account := a.balancer.pick(key.ID, req, eligible); account != "" {
		for _, c := range eligible {
			if c.ID != account {
				excluded = append(excluded, c.ID)
			}
		}
	}
	return OKEnvelope(SchedulerPickResponse{ExcludeCandidates: excluded})
}

// CPA v8.1.11 supplies requested_model and the resolved provider/model.
// Reuse the matching grant without advancing multi-target round robin again.
// If two otherwise identical targets require different groups, only a trusted
// group from the host can distinguish them safely.
func routedGroup(key *policy.KeyConfig, requested string, req SchedulerPickRequest, hostGroup string) (string, bool) {
	providers := req.Providers
	if req.Provider != "" {
		providers = []string{req.Provider}
	}
	var selected string
	found := false
	for _, rule := range key.Models {
		if !strings.EqualFold(requested, rule.Alias) || !strings.EqualFold(req.Model, rule.TargetModel) {
			continue
		}
		provider := resolveProviderKey(rule.Provider, providers)
		for _, offered := range providers {
			if !strings.EqualFold(offered, provider) {
				continue
			}
			group := strings.ToLower(strings.TrimSpace(rule.Group))
			if hostGroup != "" && group != hostGroup {
				continue
			}
			if found && selected != group {
				return "", false
			}
			selected, found = group, true
		}
	}
	return selected, found
}
