package policy

import (
	"encoding/json"
	"strings"
)

const neon = "gemini-4-neon"

// agy sends a single public model name with a discrete thinkingLevel. Only
// synthesize this route for a matching, already granted Antigravity variant.
func neonAction(path string) bool {
	switch path {
	case "/v1beta/models/" + neon + ":generateContent", "/v1beta/models/" + neon + ":streamGenerateContent", "/v1beta/models/" + neon + ":countTokens":
		return true
	}
	return false
}

func neonVariant(model string) bool {
	switch model {
	case neon + "-low", neon + "-medium", neon + "-high", neon + "-xhigh":
		return true
	}
	return false
}

// Never let a model field nested in a tool response override the URL.
// The default matches agy 1.5.31. Never downgrade an unavailable level.
func (key *KeyConfig) neonRule(body []byte) (ModelRule, bool) {
	var req struct {
		GenerationConfig struct {
			ThinkingConfig struct {
				Level string `json:"thinkingLevel"`
			} `json:"thinkingConfig"`
		} `json:"generationConfig"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return ModelRule{}, false
	}
	level := strings.ToLower(strings.TrimSpace(req.GenerationConfig.ThinkingConfig.Level))
	if level == "" {
		level = "medium"
	}
	target := neon + "-" + level
	if !neonVariant(target) {
		return ModelRule{}, false
	}
	for _, r := range key.Models {
		if r.Provider == "antigravity" && r.Alias == target && r.TargetModel == target {
			return r, true
		}
	}
	return ModelRule{}, false
}

// GeminiCatalog adds a single virtual model to the Gemini list only. A
// real entry (e.g. a Gemini API key) always takes precedence.
func GeminiCatalog(rules []ModelRule) []ModelRule {
	key := KeyConfig{Models: rules}
	if _, exists := key.ModelForAlias(neon); exists {
		return rules
	}
	if r, ok := key.neonRule([]byte("{}")); ok {
		r.Alias = neon
		return append(rules, r)
	}
	return rules
}
