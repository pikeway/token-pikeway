package antigravity

import "github.com/TokenFlux/TokenRouter/internal/protocol/gemini"

// pikeway_schema_constraints.go validates selected native schemas before restricted cleanup can erase conflicts.

func pikewayValidateRequestSchemas(payload map[string]any) error {
	if tools, ok := payload["tools"].([]any); ok {
		for _, value := range tools {
			tool, _ := value.(map[string]any)
			functions, ok := tool["functionDeclarations"].([]any)
			if !ok {
				functions, _ = tool["function_declarations"].([]any)
			}
			for _, value := range functions {
				function, _ := value.(map[string]any)
				if err := pikewayValidateSelectedSchema(function, "parameters", "parametersJsonSchema", "parameters_json_schema"); err != nil {
					return err
				}
			}
		}
	}
	config, ok := payload["generationConfig"].(map[string]any)
	if !ok {
		config, _ = payload["generation_config"].(map[string]any)
	}
	return pikewayValidateSelectedSchema(config, "responseSchema", "response_schema", "responseJsonSchema", "response_json_schema")
}

func pikewayValidateSelectedSchema(container map[string]any, keys ...string) error {
	for _, key := range keys {
		if schema, ok := container[key].(map[string]any); ok {
			return gemini.ValidatePikewayStringConstraints(schema)
		}
	}
	return nil
}
