package completion

import "strings"

// pikeway_helium_audit.go folds observed Helium base aliases for audit comparison only.

func pikewayHeliumTierBase(sent, declared string) bool {
	sent = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(sent)), "models/")
	declared = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(declared)), "models/")
	if declared != "gemini-helium" && declared != "gemini-4-helium" {
		return false
	}
	for _, base := range []string{"gemini-helium", "gemini-4-helium"} {
		for _, tier := range geminiThinkingTiers {
			if sent == base+tier {
				return true
			}
		}
	}
	return false
}
