package ir

// pikeway_compatibility.go carries explicit conversion choices without process configuration.

// PikewayCompatibility contains caller-supplied optional protocol defaults.
type PikewayCompatibility struct {
	// MinResponsesOutputTokens is nil for the historical 128-token floor; zero disables it.
	MinResponsesOutputTokens *int64
	// OmitAutomaticIncludeThoughts leaves Gemini summaries to the upstream when not requested.
	OmitAutomaticIncludeThoughts bool
}

// Clone detaches optional values so attempt-local changes cannot affect other routes.
func (p PikewayCompatibility) Clone() PikewayCompatibility {
	if p.MinResponsesOutputTokens != nil {
		value := *p.MinResponsesOutputTokens
		p.MinResponsesOutputTokens = &value
	}
	return p
}
