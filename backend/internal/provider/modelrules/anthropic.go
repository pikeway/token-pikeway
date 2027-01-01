package modelrules

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/modelcatalog"
)

// anthropic.go defines Claude reasoning and signature rules for direct, hosted
// and Messages-compatible routes. Effective model metadata selects budget or
// adaptive encoding, while Bedrock routes derive explicit cache TTL and tool
// search eligibility from retained catalog entries before falling back to
// standalone rules on unbacked views.

// applyAnthropicAccess selects thinking and signature encodings for the native Claude endpoint.
func (r *Resolution) applyAnthropicAccess(model string, entry modelcatalog.Entry, conditions modelcatalog.ParameterConditions) {
	t := r.Target
	if t.ProviderType == "bedrock" {
		r.Rules = r.bedrockRules(model, entry)
	}
	if strings.HasPrefix(canonicalClaudeModelName(model), "claude-") || t.ProviderType == "bedrock" || t.ProviderType == "service_account" {
		conditions["temperature"] = modelcatalog.ParameterCondition{Thinking: new(false)}
		r.Rules.SignatureMode = "anthropic"
		if mode := claudeThinkingMode(model, r.Attributes); mode != "" {
			r.Rules.ThinkingMode = mode
		}
	}
}

// bedrockRules derives Bedrock cache TTL, tool search, and thinking controls
// from a matched catalog entry when available. Pre-4.5 Claude entries only
// advertise 5m caching in models.dev and reject explicit wire ttl fields on
// Bedrock, so CacheTTL and ToolSearch activate only when 1h caching is present.
func (r *Resolution) bedrockRules(model string, entry modelcatalog.Entry) ExecutionRules {
	if entry.Model != "" {
		rules := ExecutionRules{
			ThinkingMode: claudeThinkingMode(model, r.Attributes),
		}
		if slices.Contains(entry.ExplicitCacheTTL, "1h") {
			rules.CacheTTL = []string{"5m", "1h"}
			canonical := canonicalClaudeModelName(model)
			switch {
			case strings.HasPrefix(canonical, "claude-haiku-"), strings.HasPrefix(canonical, "claude-fable-"):
				rules.ToolSearch = new(false)
			case strings.HasPrefix(canonical, "claude-sonnet-"), strings.HasPrefix(canonical, "claude-opus-"):
				rules.ToolSearch = new(true)
			}
		}
		return rules
	}
	// Standalone views without a retained catalog publication still support
	// registered Bedrock model IDs in unit fixtures; real catalog publications
	// leave uncatalogued future models empty.
	if r.Version == "" {
		return BedrockExecutionRules(model)
	}
	return ExecutionRules{}
}

// claudeThinkingMode selects a Claude thinking encoding from resolved reasoning
// controls and the full model name. Wholly unknown reasoning declarations or
// explicitly disabled reasoning return no encoding; budget controls take
// precedence over adaptive inference.
//
// A budget option with effort choices selects adaptive_or_budget (except Claude
// Opus 4.5, which pairs effort beta with budget thinking), while a budget
// option alone selects budget. Without budget controls, special variant
// encodings such as claude-sonnet-5-5 take precedence, models declaring toggle
// or effort controls infer adaptive automatically, and known adaptive identities
// remain covered when only a boolean reasoning flag was supplied.
func claudeThinkingMode(model string, attrs modelcatalog.Attributes) string {
	if attrs.Reasoning == nil && attrs.ReasoningOptions == nil {
		return ""
	}
	if attrs.Reasoning != nil && !*attrs.Reasoning {
		return ""
	}
	identity := canonicalClaudeModelName(model)
	if attrs.HasReasoningOption("budget_tokens") {
		if strings.HasPrefix(identity, "claude-opus-4-5") {
			return "budget"
		}
		if attrs.HasReasoningOption("effort") {
			return "adaptive_or_budget"
		}
		return "budget"
	}
	if identity == "claude-sonnet-5-5" {
		return "adaptive_between_tools"
	}
	if attrs.HasReasoningOption("toggle") || attrs.HasReasoningOption("effort") {
		return "adaptive"
	}
	switch identity {
	case "claude-opus-4-7", "claude-opus-4-8", "claude-opus-5", "claude-opus-5-5", "claude-opus-5-6",
		"claude-sonnet-5", "claude-sonnet-5-6", "claude-haiku-5-5",
		"claude-fable-5", "claude-fable-5-1", "claude-fable-5-2", "claude-mythos-5-2":
		return "adaptive"
	default:
		return ""
	}
}

// ClaudeThinksByDefault reports whether a Claude model runs adaptive thinking
// when the request has no thinking field. Opus 4.7 and 4.8 and earlier models
// do not think unless asked.
func ClaudeThinksByDefault(model string) bool {
	switch canonicalClaudeModelName(model) {
	case "claude-opus-5", "claude-opus-5-5", "claude-opus-5-6",
		"claude-sonnet-5", "claude-sonnet-5-5", "claude-sonnet-5-6", "claude-haiku-5-5",
		"claude-fable-5", "claude-fable-5-1", "claude-fable-5-2",
		"claude-mythos-5", "claude-mythos-5-1", "claude-mythos-5-2":
		return true
	default:
		return false
	}
}

// ClaudeHidesThinking reports whether a Claude model leaves the text of its
// thinking blocks empty unless the request sets thinking.display. Anthropic made
// this the default with Opus 4.7.
func ClaudeHidesThinking(model string) bool {
	family, major, minor := claudeVersion(model)
	switch family {
	case "opus":
		return major > 4 || major == 4 && minor >= 7
	case "sonnet", "haiku":
		return major >= 5
	case "fable", "mythos":
		return true
	default:
		return false
	}
}

// ClaudeThinkingOptIn reports whether a Claude model answers without thinking
// unless the request enables it. Claude 3.7 through 4.8 behave this way, so a
// request can turn thinking off by omitting the thinking field. Newer and unknown
// models return false, because omission may leave their default thinking on.
func ClaudeThinkingOptIn(model string) bool {
	identity := canonicalClaudeModelName(model)
	return slices.ContainsFunc([]string{"claude-3-7-", "claude-opus-4", "claude-sonnet-4", "claude-haiku-4"}, func(prefix string) bool {
		return strings.HasPrefix(identity, prefix)
	})
}

// ClaudeRejectsForcedTools reports whether a Claude model answers 400 when a
// request forces a tool call. Anthropic documents this for Opus and Sonnet 5.5
// and 5.6, Fable 5.1 and 5.2, and Mythos 5.1 and 5.2. Opus 5 and Haiku 5.5 accept it.
func ClaudeRejectsForcedTools(model string) bool {
	family, major, minor := claudeVersion(model)
	switch family {
	case "opus", "sonnet":
		return major > 5 || major == 5 && minor >= 5
	case "fable", "mythos":
		return major > 5 || major == 5 && minor >= 1
	default:
		return false
	}
}

// ClaudeRejectsPrefill reports whether a Claude model answers 400 when the
// conversation ends with an assistant message. Opus and Sonnet do so since 4.6,
// Haiku since 5, and every Fable and Mythos model does.
func ClaudeRejectsPrefill(model string) bool {
	family, major, minor := claudeVersion(model)
	switch family {
	case "opus", "sonnet":
		return major > 4 || major == 4 && minor >= 6
	case "haiku":
		return major >= 5
	case "fable", "mythos":
		return true
	default:
		return false
	}
}

// claudeVersion splits a name such as claude-opus-4-6 or claude-sonnet-5.5-high
// into family and version. Snapshot dates are not versions, and names without a
// version after the family return zeros.
func claudeVersion(model string) (family string, major, minor int) {
	name, ok := strings.CutPrefix(canonicalClaudeModelName(model), "claude-")
	if !ok {
		return "", 0, 0
	}
	fields := strings.Split(strings.ReplaceAll(name, ".", "-"), "-")
	number := func(i int) int {
		if i >= len(fields) || len(fields[i]) > 2 {
			return 0
		}
		n, err := strconv.Atoi(fields[i])
		if err != nil {
			return 0
		}
		return n
	}
	return fields[0], number(1), number(2)
}

// claudeCannotThink reports whether model belongs to a Claude generation older
// than extended thinking, which arrived with Claude 3.7. The catalog no longer
// lists these retired models, so without this rule their support would be unknown
// and a converted request would carry a thinking budget they reject.
func claudeCannotThink(model string) bool {
	identity := canonicalClaudeModelName(model)
	return slices.ContainsFunc([]string{"claude-3-5-", "claude-3-haiku", "claude-3-sonnet", "claude-3-opus", "claude-2", "claude-instant"}, func(prefix string) bool {
		return strings.HasPrefix(identity, prefix)
	})
}

// canonicalClaudeModelName strips Vertex @date markers, Anthropic author
// qualification, and Bedrock service or regional routing prefixes after
// full-identity catalog lookup has completed.
func canonicalClaudeModelName(model string) string {
	identity, _, _ := strings.Cut(normalize(model), "@")
	identity = strings.TrimPrefix(identity, "anthropic/")
	return stripBedrockModelPrefixes(identity)
}
