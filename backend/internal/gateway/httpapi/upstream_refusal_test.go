package httpapi

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/moderation"
	"github.com/TokenFlux/TokenRouter/internal/ops"
)

// refusalSpy keeps recorded refusals; other moderation calls allow the request.
type refusalSpy struct {
	ModerationPort
	refusals []moderation.UpstreamRefusal
}

// Check allows every request.
func (s *refusalSpy) Check(context.Context, moderation.ContentModerationCheckInput) (*moderation.ContentModerationDecision, error) {
	return &moderation.ContentModerationDecision{Allowed: true}, nil
}

// RecordUpstreamRefusal keeps the refusal.
func (s *refusalSpy) RecordUpstreamRefusal(_ context.Context, refusal moderation.UpstreamRefusal) error {
	s.refusals = append(s.refusals, refusal)
	return nil
}

// TestUpstreamRefusalIsRecordedOncePerTurn sends two reviewed turns. The first is
// refused twice, by two providers, and the second only fails. One refusal is
// stored with the prompt of its own turn, when the next turn starts.
func TestUpstreamRefusalIsRecordedOncePerTurn(t *testing.T) {
	c := newContentModerationHelperTestContext()
	spy := &refusalSpy{}
	review := func(prompt string) {
		CheckContentModeration(c, nil, spy, moderation.ContentModerationCheckInput{
			UserID: 5, Protocol: moderation.ContentModerationProtocolOpenAIChat,
			Body: []byte(`{"messages":[{"role":"user","content":"` + prompt + `"}]}`),
		})
	}
	fail := func(id, body string) {
		AppendOpsUpstreamError(c, ops.OpsUpstreamErrorEvent{Platform: "anthropic", ProviderID: 1, UpstreamStatusCode: 400, UpstreamRequestID: id, RuleBody: []byte(body)})
	}
	review("first prompt")
	fail("up-1", `{"error":{"message":"This request triggered bio-related safeguards"}}`)
	fail("up-2", `{"error":{"code":"content_filter","message":"no"}}`)
	require.Empty(t, spy.refusals)

	review("second prompt")
	fail("up-3", `{"error":{"message":"bad request"}}`)
	recordUpstreamRefusal(c)

	require.Len(t, spy.refusals, 1)
	refusal := spy.refusals[0]
	require.Equal(t, "first prompt", refusal.Prompt)
	require.Equal(t, "upstream_safety", refusal.Action)
	require.Equal(t, "bio", refusal.Category)
	require.Equal(t, "up-1", refusal.RequestID)
	require.Equal(t, "anthropic", refusal.Request.Provider)
	require.Equal(t, int64(5), refusal.Request.UserID)
	require.Empty(t, refusal.Request.Body)
}
