package policy

import "strings"

// AccountModels contains only the metadata returned by CPA's host.auth.models.
type AccountModels struct {
	ID        string   `json:"id"`
	AuthIndex string   `json:"auth_index,omitempty"`
	Provider  string   `json:"provider"`
	Models    []string `json:"models"`
}

type accountModel struct{ provider, model string }

func modelPair(provider, model string) accountModel {
	return accountModel{strings.ToLower(strings.TrimPrefix(provider, "openai-compatible-")), strings.ToLower(model)}
}

// Resolve against the live registry outside the store lock. A missing catalog
// grants no models. Explicit selections stay restrictive when an account goes away.
func (s *Store) useAccountModels(key *KeyConfig) {
	if s.AccountSource == nil {
		return
	}
	accounts, err := s.AccountSource()
	if err != nil {
		key.Models = nil
		return
	}
	registered := make(map[accountModel]bool)
	var native []ModelRule
	for _, account := range accounts {
		if account.ID == "" || account.Provider == "" || !key.AccountPool.Allows(account.ID) {
			continue
		}
		for _, id := range account.Models {
			pair := modelPair(account.Provider, id)
			if id == "" || registered[pair] {
				continue
			}
			registered[pair] = true
			native = append(native, ModelRule{Alias: id, Provider: account.Provider, TargetModel: id})
		}
	}

	// Keep existing prices and custom aliases only if their target belongs to
	// a selected credential. The account ID, rather than its tier, bounds routing.
	type route struct {
		alias  string
		target accountModel
	}
	seen := make(map[route]bool)
	out := make([]ModelRule, 0, len(native))
	add := func(rule ModelRule) {
		pair := modelPair(rule.Provider, rule.TargetModel)
		r := route{strings.ToLower(rule.Alias), pair}
		if !registered[pair] || seen[r] {
			return
		}
		seen[r] = true
		rule.Group = ""
		out = append(out, rule)
	}
	for _, rule := range key.Models {
		add(rule)
	}
	// An existing global price for a native model applies to keys that did not
	// already have a per-key override before account-based access was enabled.
	for _, rule := range native {
		if priced, ok := s.globalPrice(rule); ok {
			rule = priced
		}
		add(rule)
	}
	key.Models = out
}

func (s *Store) globalPrice(rule ModelRule) (ModelRule, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a := s.aliases[strings.ToLower(rule.Alias)]
	if a == nil {
		return rule, false
	}
	for _, target := range a.Targets {
		if (rule.Provider == "" || modelPair(rule.Provider, rule.TargetModel) == modelPair(target.Provider, target.TargetModel)) && strings.EqualFold(target.TargetModel, rule.TargetModel) {
			rule.Provider = target.Provider
			rule.InputPricePerMillion = a.InputPricePerMillion
			rule.OutputPricePerMillion = a.OutputPricePerMillion
			rule.CacheReadPricePerMillion = a.CacheReadPricePerMillion
			rule.BillingMode = a.BillingMode
			rule.PerCallUSD = a.PerCallUSD
			return rule, true
		}
	}
	return rule, false
}
