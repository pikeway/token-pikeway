package accessview

// pikeway_response_model.go defines private-by-default user response-model
// disclosure and exposes its boolean management schema.

// ResponseModelExposed opts in to displaying the final model in user usage
// records. Missing, malformed and false values keep upstream identity private.
func (f GroupFeaturesConfig) ResponseModelExposed() bool {
	enabled, _ := f["expose_response_model"].(bool)
	return enabled
}

// pikewayResponseModelSchema extends management discovery without narrowing
// legacy feature keys accepted by the upstream schema.
func pikewayResponseModelSchema(schema map[string]any) map[string]any {
	properties := schema["properties"].(map[string]any)
	properties["expose_response_model"] = map[string]any{
		"type": "boolean", "default": false,
		"description": "Show the final response model in user usage records. Intermediate mappings and provider costs remain administrator-only.",
	}
	return schema
}
