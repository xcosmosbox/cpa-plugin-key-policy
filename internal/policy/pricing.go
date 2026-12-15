package policy

import (
	"errors"
	"fmt"
	"strings"
)

// A newly advertised model can be priced before anyone creates an alias for it.
// Materialize only requested identities, never routes supplied by a price editor.
// The account pool is still the sole grant for native models.
func (s *Store) addNativePriceRows(cfg *Config, refs []KeyAliasRef) error {
	if len(refs) == 0 || s.AccountSource == nil {
		return nil
	}
	missing := make(map[string]bool)
	for _, ref := range refs {
		missing[strings.ToLower(strings.TrimSpace(ref.Alias))] = true
	}
	for _, a := range cfg.Aliases {
		delete(missing, strings.ToLower(a.Alias))
	}
	if len(missing) == 0 {
		return nil
	}
	accounts, err := s.AccountSource()
	if err != nil {
		return errors.New("account catalog unavailable")
	}
	added := make(map[string]int)
	for _, acct := range accounts {
		if acct.ID == "" || acct.Provider == "" {
			continue
		}
		for _, model := range acct.Models {
			name := strings.ToLower(model)
			if !missing[name] || name == "" {
				continue
			}
			i, ok := added[name]
			if !ok {
				i = len(cfg.Aliases)
				added[name] = i
				cfg.Aliases = append(cfg.Aliases, AliasMapping{Alias: model})
			}
			mergeAliasTarget(&cfg.Aliases[i], AliasTarget{Provider: acct.Provider, TargetModel: model})
		}
	}
	return nil
}

// UpdatePrices edits the same alias table used for usage.handle and mapping.
// Omitted fields stay unchanged. Publishing after the atomic save keeps the
// current in-memory rates intact if validation or persistence fails.
func (s *Store) UpdatePrices(changes []KeyAliasRef) error {
	if len(changes) == 0 {
		return errors.New("missing prices")
	}
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	cfg := Config{Enabled: true, StateFile: s.StatePath(), Aliases: s.AliasesSnapshot()}
	if err := s.addNativePriceRows(&cfg, changes); err != nil {
		return err
	}
	byName := make(map[string]*AliasMapping, len(cfg.Aliases))
	for i := range cfg.Aliases {
		a := &cfg.Aliases[i]
		byName[strings.ToLower(a.Alias)] = a
	}
	for _, p := range changes {
		name := strings.ToLower(strings.TrimSpace(p.Alias))
		a := byName[name]
		if a == nil {
			return fmt.Errorf("unknown or duplicate model %q", p.Alias)
		}
		delete(byName, name)
		if p.BillingMode == "" && p.InputPricePerMillion == nil && p.OutputPricePerMillion == nil && p.CacheReadPricePerMillion == nil && p.PerCallUSD == nil {
			return fmt.Errorf("empty price for %q", p.Alias)
		}
		if p.BillingMode != "" {
			a.BillingMode = p.BillingMode
		}
		if p.InputPricePerMillion != nil {
			a.InputPricePerMillion = *p.InputPricePerMillion
		}
		if p.OutputPricePerMillion != nil {
			a.OutputPricePerMillion = *p.OutputPricePerMillion
		}
		if p.CacheReadPricePerMillion != nil {
			a.CacheReadPricePerMillion = *p.CacheReadPricePerMillion
		}
		if p.PerCallUSD != nil {
			a.PerCallUSD = *p.PerCallUSD
		}
	}
	if err := normalizeConfig(&cfg); err != nil {
		return err
	}
	s.mu.RLock()
	keys, usage, rules := s.keysSnapshotLocked(), s.usageSnapshotLocked(), s.classifyRulesSnapshotLocked()
	s.mu.RUnlock()
	if err := s.saveState(cfg.StateFile, keys, usage, cfg.Aliases, rules); err != nil {
		return err
	}
	s.mu.Lock()
	s.updateAliasesLocked(cfg.Aliases)
	s.resolveAllModelsLocked()
	s.mu.Unlock()
	return nil
}
