package grok

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// pikeway_model_catalog.go parses advisory and manual catalogs with the same
// protocol-ID precedence, strict collection shape, and exact case preservation.

// ParsePikewayModelCatalog accepts string and object entries in data/models
// wrappers or a top-level array. Invalid or empty results never become a success.
func ParsePikewayModelCatalog(body []byte) ([]string, error) {
	var root json.RawMessage
	if err := json.Unmarshal(body, &root); err != nil {
		return nil, err
	}
	root = bytes.TrimSpace(root)
	var entries []json.RawMessage
	decode := func(raw json.RawMessage) error {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 || raw[0] != '[' {
			return errors.New("invalid Grok catalog collection")
		}
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return err
		}
		entries = append(entries, items...)
		return nil
	}
	if len(root) > 0 && root[0] == '[' {
		if err := decode(root); err != nil {
			return nil, err
		}
	} else {
		var object map[string]json.RawMessage
		if err := json.Unmarshal(root, &object); err != nil {
			return nil, err
		}
		if raw, ok := object["error"]; ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return nil, errors.New("Grok catalog error response")
		}
		for _, key := range []string{"data", "models"} {
			if raw, ok := object[key]; ok {
				if err := decode(raw); err != nil {
					return nil, err
				}
			}
		}
	}
	var models []string
	seen := map[string]bool{}
	for _, raw := range entries {
		var id string
		if len(raw) > 0 && raw[0] == '"' {
			if err := json.Unmarshal(raw, &id); err != nil {
				return nil, err
			}
		} else {
			var entry struct {
				Model        string          `json:"model"`
				ModelID      string          `json:"modelId"`
				ModelIDSnake string          `json:"model_id"`
				ID           string          `json:"id"`
				Name         string          `json:"name"`
				Meta         json.RawMessage `json:"_meta"`
			}
			if len(raw) == 0 || raw[0] != '{' {
				return nil, errors.New("invalid Grok catalog entry")
			}
			if err := json.Unmarshal(raw, &entry); err != nil {
				return nil, err
			}
			candidates := []string{entry.Model, entry.ModelID, entry.ModelIDSnake, entry.ID}
			var meta struct {
				Model        string `json:"model"`
				ModelID      string `json:"modelId"`
				ModelIDSnake string `json:"model_id"`
				ID           string `json:"id"`
				Name         string `json:"name"`
			}
			if json.Unmarshal(entry.Meta, &meta) == nil {
				candidates = append(candidates, meta.Model, meta.ModelID, meta.ModelIDSnake, meta.ID, meta.Name)
			}
			candidates = append(candidates, entry.Name)
			for _, candidate := range candidates {
				if id = strings.TrimSpace(candidate); id != "" {
					break
				}
			}
		}
		id = strings.TrimPrefix(strings.TrimSpace(id), "models/")
		if id != "" && !seen[id] {
			seen[id] = true
			models = append(models, id)
		}
	}
	if len(models) == 0 {
		return nil, errors.New("empty Grok model catalog")
	}
	return models, nil
}
