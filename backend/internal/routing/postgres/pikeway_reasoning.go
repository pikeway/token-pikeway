package postgres

import (
	"encoding/json"
	"fmt"
	"math"
)

// pikeway_reasoning.go serializes administrator effort overrides for additive JSONB storage.
// Empty maps persist as objects and read failures propagate instead of silently
// discarding an administrator's multiplier. The legacy max column remains independent.

func marshalReasoningEffortMultipliers(factors map[string]float64) ([]byte, error) {
	if factors == nil {
		return []byte("{}"), nil
	}
	data, err := json.Marshal(factors)
	if err != nil {
		return nil, fmt.Errorf("marshal reasoning effort multipliers: %w", err)
	}
	return data, nil
}

func unmarshalReasoningEffortMultipliers(data []byte, factors *map[string]float64) error {
	if err := json.Unmarshal(data, factors); err != nil {
		return err
	}
	for effort, factor := range *factors {
		switch effort {
		case "none", "minimal", "low", "medium", "high", "xhigh", "max":
		default:
			return fmt.Errorf("unsupported reasoning effort %q", effort)
		}
		if factor <= 0 || math.IsNaN(factor) || math.IsInf(factor, 0) {
			return fmt.Errorf("invalid reasoning multiplier for %s", effort)
		}
	}
	return nil
}
