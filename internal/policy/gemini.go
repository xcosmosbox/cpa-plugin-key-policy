package policy

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

// CPA 8.1.11 registers Antigravity's individual variants. Gemini clients
// send the family name and thinking level separately. These are the groups
// observed in the host's catalog. An explicitly registered name wins.
const GeminiDetailHeader = "X-CPA-Gemini-Detail"

var geminiGroups = []string{"gemini-4-neon", "gemini-4-carbon", "gemini-4-hydrogen", "gemini-helium", "gemini-3.8-flash"}

func groupTarget(base, level string) string {
	if level == "" || !slices.Contains(geminiGroups, base) {
		return ""
	}
	if base == "gemini-3.8-flash" {
		return base + "-tiered"
	}
	switch level {
	case "low", "medium", "high", "xhigh":
		return base + "-" + level
	}
	return ""
}

type levelFields struct {
	Level string `json:"thinkingLevel"`
	Snake string `json:"thinking_level"`
}

type generationFields struct {
	levelFields
	Config      levelFields `json:"thinkingConfig"`
	SnakeConfig levelFields `json:"thinking_config"`
}

func (g generationFields) level(interactions bool) string {
	if interactions && g.Snake != "" {
		return g.Snake
	}
	if interactions && g.Level != "" {
		return g.Level
	}
	for _, v := range []string{g.Config.Level, g.Config.Snake, g.SnakeConfig.Snake, g.SnakeConfig.Level} {
		if v != "" {
			return v
		}
	}
	return ""
}

func requestedLevel(body []byte, interactions bool) string {
	var r struct {
		Gen      generationFields `json:"generationConfig"`
		SnakeGen generationFields `json:"generation_config"`
		Reason   struct {
			Effort        string `json:"effort"`
			ThinkingLevel string `json:"thinking_level"`
		} `json:"reasoning"`
	}
	if json.Unmarshal(body, &r) != nil {
		return ""
	}
	if interactions {
		r.Gen, r.SnakeGen = r.SnakeGen, r.Gen
	}
	l := r.Gen.level(interactions)
	if l == "" {
		l = r.SnakeGen.level(interactions)
	}
	if interactions {
		if r.Reason.Effort != "" {
			l = r.Reason.Effort
		} else if r.Reason.ThinkingLevel != "" {
			l = r.Reason.ThinkingLevel
		}
	}
	l = strings.ToLower(strings.TrimSpace(l))
	if l == "" || l == "auto" {
		return "medium"
	}
	return l
}

func (k *KeyConfig) geminiTier(base, level string) (ModelRule, bool) {
	target := groupTarget(base, level)
	if target != "" {
		for _, r := range k.Models {
			if r.Provider == "antigravity" && r.Alias == target && r.TargetModel == target {
				return r, true
			}
		}
	}
	return ModelRule{}, false
}

// Use the path for model methods even when the conversation contains tools
// with nested fields named "model". Interactions takes a top-level model.
func geminiRequest(method, path string, body []byte) (string, string) {
	if method != http.MethodPost {
		return "", ""
	}
	if path == "/v1beta/interactions" {
		var r struct {
			Model string `json:"model"`
			Agent string `json:"agent"`
		}
		if json.Unmarshal(body, &r) != nil {
			return "interactions", ""
		}
		if r.Agent != "" {
			return "interactions", strings.TrimSpace(r.Agent)
		}
		return "interactions", strings.TrimPrefix(strings.TrimSpace(r.Model), "models/")
	}
	if strings.HasPrefix(path, "/v1beta/models/") {
		model, action, ok := strings.Cut(strings.TrimPrefix(path, "/v1beta/models/"), ":")
		if ok && (action == "generateContent" || action == "streamGenerateContent" || action == "countTokens") {
			return "gemini", model
		}
	}
	return "", ""
}

func (k *KeyConfig) geminiRule(base, format string, body []byte) (ModelRule, bool) {
	if (format != "gemini" && format != "interactions") || groupTarget(base, "medium") == "" {
		return ModelRule{}, false
	}
	return k.geminiTier(base, requestedLevel(body, format == "interactions"))
}

// Include base names only when their default tier is in this key's pool.
func GeminiCatalog(rules []ModelRule) []ModelRule {
	k := KeyConfig{Models: rules}
	for _, base := range geminiGroups {
		if _, ok := k.ModelForAlias(base); ok {
			continue
		}
		if r, ok := k.geminiTier(base, "medium"); ok {
			r.Alias = base
			rules = append(rules, r)
		}
	}
	return rules
}

func isBilledVariant(base, model string) bool {
	for _, level := range []string{"low", "medium", "high", "xhigh"} {
		if model != "" && groupTarget(base, level) == model {
			return true
		}
	}
	return false
}
