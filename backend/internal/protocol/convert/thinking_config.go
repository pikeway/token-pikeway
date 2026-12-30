package convert

import (
	"errors"
	"fmt"
	"strings"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/protocol/ir"
)

const (
	ThinkingModeUnset  ThinkingMode = ""       // the client left the choice to the model
	ThinkingModeNone   ThinkingMode = "none"   // thinking is explicitly off
	ThinkingModeAuto   ThinkingMode = "auto"   // thinking is on and the model sizes it
	ThinkingModeBudget ThinkingMode = "budget" // thinking is on within a token budget
	ThinkingModeLevel  ThinkingMode = "level"  // thinking is on at a named effort
)

// ErrThinkingUnsupported reports a request for thinking on a model known not to
// think. Conversion removes the controls instead of rejecting the request.
var ErrThinkingUnsupported = errors.New("selected model does not support thinking")

// thinking_config.go reduces the thinking controls of every client protocol to
// one intent. Chat and Responses name an effort, Messages combines a mode with a
// token budget and an effort, and Gemini uses a budget or a level. A request can
// carry several of them, and they can disagree: some SDKs always send
// thinking.type=enabled next to reasoning_effort=none.
//
// An explicit off switch wins over every other control. Anything else would turn
// a request to stop thinking into a paid thinking budget. Conversion therefore
// asks NormalizeThinking for the intent before it applies target defaults, and
// ApplyThinking decides whether the target can honour it.

// ThinkingMode names how a request controls thinking.
type ThinkingMode string

// ThinkingConfig is the protocol-neutral thinking intent of one request.
type ThinkingConfig struct {
	Mode   ThinkingMode // control the client used, after conflicts are resolved
	Budget int          // positive token budget; set only in budget mode
	Level  string       // canonical effort; also kept next to a budget when both were sent
}

// NormalizeThinking resolves the client's thinking controls into one intent.
// The off switches are mode disabled, a zero budget and effort none; each wins
// over any other control. A positive budget then wins over an effort, and a
// dynamic budget of -1 or a bare enabled mode selects auto. A dialect with
// StripEffort ignores named efforts other than none, because the target model
// already encodes its effort.
func NormalizeThinking(clientConfig *ir.ReasoningConfig, dialect ir.Dialect) ThinkingConfig {
	if clientConfig == nil {
		return ThinkingConfig{}
	}
	if thinkingDisabled(clientConfig) {
		return ThinkingConfig{Mode: ThinkingModeNone}
	}
	level := ""
	if !dialect.StripEffort {
		level = strings.ToLower(strings.TrimSpace(clientConfig.Effort))
		if canonical := protocol.NormalizeReasoningEffort(level); canonical != "" {
			level = canonical
		}
	}
	switch {
	case clientConfig.BudgetTokens != nil && *clientConfig.BudgetTokens > 0:
		return ThinkingConfig{Mode: ThinkingModeBudget, Budget: int(*clientConfig.BudgetTokens), Level: level}
	case level != "":
		return ThinkingConfig{Mode: ThinkingModeLevel, Level: level}
	case clientConfig.BudgetTokens != nil, clientConfig.Mode != "":
		return ThinkingConfig{Mode: ThinkingModeAuto}
	default:
		return ThinkingConfig{}
	}
}

// ApplyThinking checks whether a target can carry config. Unset and disabled
// thinking always pass, since both can be expressed by sending no controls. A
// model known not to think returns ErrThinkingUnsupported, and "ultra", which no
// upstream accepts, returns a request error. Budgets and efforts outside the
// model's range pass because the target codec moves them to the nearest allowed value.
func ApplyThinking(config ThinkingConfig, dialect ir.Dialect) error {
	if config.Mode == ThinkingModeUnset || config.Mode == ThinkingModeNone {
		return nil
	}
	if supported := dialect.Reasoning.Supported; supported != nil && !*supported {
		return ErrThinkingUnsupported
	}
	if config.Level == "ultra" {
		return fmt.Errorf("reasoning effort %q is not supported", config.Level)
	}
	return nil
}

// reconcileThinking rewrites req.Reasoning so later defaults and the target
// codec see one consistent intent. It clears a mode or budget contradicted by
// effort none, and removes every control when the target cannot think, recording
// that removal. Same-protocol routes keep contradictory controls verbatim.
func reconcileThinking(req *ir.Request, route Route) ([]ir.Loss, error) {
	config := NormalizeThinking(req.Reasoning, route.Dialect)
	err := ApplyThinking(config, route.Dialect)
	if errors.Is(err, ErrThinkingUnsupported) {
		req.Reasoning.Mode = ""
		req.Reasoning.Effort = ""
		req.Reasoning.BudgetTokens = nil
		req.Reasoning.Summary = ""
		return []ir.Loss{{Kind: ir.LossThinkingDropped, Path: "reasoning", Detail: string(config.Mode)}}, nil
	}
	if route.Client == route.Upstream {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if config.Mode == ThinkingModeNone && effortDisablesThinking(req.Reasoning.Effort) {
		req.Reasoning.BudgetTokens = nil
		req.Reasoning.Summary = ""
		if req.Reasoning.Mode != "disabled" {
			req.Reasoning.Mode = ""
		}
	}
	return nil, nil
}

// thinkingDisabled reports whether any control in rc turns thinking off.
func thinkingDisabled(rc *ir.ReasoningConfig) bool {
	return rc != nil && (rc.Mode == "disabled" ||
		(rc.BudgetTokens != nil && *rc.BudgetTokens == 0) ||
		effortDisablesThinking(rc.Effort))
}

// effortDisablesThinking reports whether an effort label means no thinking.
func effortDisablesThinking(effort string) bool {
	return strings.EqualFold(strings.TrimSpace(effort), protocol.ReasoningNone)
}
