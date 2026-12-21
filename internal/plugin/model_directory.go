package plugin

import (
	"bytes"
	"encoding/json"
	"maps"
	"strings"

	"cpa-key-policy/internal/policy"
)

// CPA sets these identity fields after authenticating the client. They also
// work for query-key clients and do not require reading an Authorization header.
func (a *App) modelDirectory(req ResponseInterceptRequest) ResponseInterceptResponse {
	provider, _ := req.Metadata["access_provider"].(string)
	if provider != "" && provider != "plugin:"+PluginID+":"+PluginID {
		return ResponseInterceptResponse{}
	}
	var rules []policy.ModelRule
	if provider != "" {
		meta, _ := req.Metadata["frontend_auth_metadata"].(map[string]any)
		keyID, _ := meta["key_id"].(string)
		if meta["provider"] == PluginID && keyID != "" {
			rules = a.store.CatalogModels(keyID)
		}
	}
	out := directoryBody(req.SourceFormat, req.Body, rules)
	if id := req.RequestHeaders.Get(policy.GeminiDetailHeader); id != "" && req.SourceFormat == "gemini" {
		var catalog struct {
			Models []modelEntry `json:"models"`
		}
		if json.Unmarshal(out, &catalog) == nil {
			for _, m := range catalog.Models {
				if entryString(m, "name") == "models/"+id {
					data, _ := json.Marshal(m)
					return ResponseInterceptResponse{Body: data}
				}
			}
		}
		return ResponseInterceptResponse{Body: []byte("{}")}
	}
	return ResponseInterceptResponse{Body: out}
}

type modelEntry = map[string]any

func entryString(row modelEntry, field string) string {
	value, _ := row[field].(string)
	return value
}

// Normal OpenAI, Claude, Grok and Gemini clients use different directory
// formats. Codex sends the OpenAI source format but expects a models/slug table.
func directoryBody(source string, body []byte, rules []policy.ModelRule) []byte {
	var catalog struct {
		Data   []modelEntry `json:"data"`
		Models []modelEntry `json:"models"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&catalog); err != nil {
		rules = nil
	}
	format, rows, id := source, catalog.Data, "id"
	switch source {
	case "gemini":
		rows, id = catalog.Models, "name"
		rules = policy.GeminiCatalog(rules)
	case "openai":
		if catalog.Models != nil {
			format, rows, id = "codex", catalog.Models, "slug"
		} else if len(rows) > 0 && rows[0]["api_backend"] != nil {
			format = "grok"
		}
	case "claude":
	default:
		// A new protocol cannot safely inherit the global host response.
		return []byte(`{"data":[],"models":[]}`)
	}
	byID := make(map[string]modelEntry, len(rows))
	for _, row := range rows {
		model := entryString(row, id)
		if format == "gemini" {
			model = strings.TrimPrefix(model, "models/")
		}
		byID[strings.ToLower(model)] = row
	}
	list := make([]modelEntry, 0, len(rules))
	seen := make(map[string]bool, len(rules))
	firstID, lastID := "", ""
	for _, rule := range rules {
		alias := rule.Alias
		k := strings.ToLower(alias)
		if alias == "" || seen[k] {
			continue
		}
		seen[k] = true
		if firstID == "" {
			firstID = alias
		}
		lastID = alias
		// Use metadata from the actual granted target. An unrelated global
		// model can have the same name as a virtual alias.
		row := maps.Clone(byID[strings.ToLower(rule.TargetModel)])
		if row == nil {
			row = newDirectoryEntry(format, alias)
		}
		rename := alias != rule.TargetModel
		switch format {
		case "gemini":
			row["name"] = "models/" + alias
		default:
			row[id] = alias
		}
		if rename {
			for _, field := range []string{"id", "model", "slug", "display_name", "displayName", "description"} {
				if _, ok := row[field]; ok {
					row[field] = alias
				}
			}
			if format == "grok" {
				row["name"] = alias
			}
		}
		if format == "codex" {
			// These fields can refer clients to other models outside the grant.
			for _, field := range []string{"upgrade", "auto_review_model_override"} {
				if _, ok := row[field]; ok {
					row[field] = nil
				}
			}
		}
		list = append(list, row)
	}
	var result modelEntry
	switch format {
	case "codex", "gemini":
		result = modelEntry{"models": list}
	case "claude":
		result = modelEntry{"data": list, "has_more": false, "first_id": firstID, "last_id": lastID}
	default:
		result = modelEntry{"object": "list", "data": list}
	}
	rendered, _ := json.Marshal(result) // all values are generated here or came from JSON.
	return rendered
}

func newDirectoryEntry(format, alias string) modelEntry {
	switch format {
	case "codex":
		return modelEntry{
			"slug": alias, "display_name": alias, "description": alias, "visibility": "list", "priority": 0,
			"supported_in_api": true, "supported_reasoning_levels": []string{}, "support_verbosity": false,
			"shell_type": "default", "truncation_policy": modelEntry{"mode": "tokens", "limit": 10000},
			"experimental_supported_tools": []string{}, "base_instructions": "",
		}
	case "claude":
		return modelEntry{"id": alias, "type": "model", "display_name": alias}
	case "gemini":
		return modelEntry{"name": "models/" + alias, "displayName": alias, "supportedGenerationMethods": []string{"generateContent"}}
	case "grok":
		return modelEntry{"id": alias, "model": alias, "name": alias, "api_backend": "responses", "supported_in_api": true}
	default:
		return modelEntry{"id": alias, "object": "model", "owned_by": PluginID}
	}
}
