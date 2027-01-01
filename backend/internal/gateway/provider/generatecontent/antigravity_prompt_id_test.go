package generatecontent

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/infra/telemetry"
	"github.com/TokenFlux/TokenRouter/internal/provider"
	"github.com/TokenFlux/TokenRouter/internal/upstream/antigravity"
)

type promptIDTestOutput struct {
	Output
	keyID int64
}

func (o promptIDTestOutput) APIKeyID() int64         { return o.keyID }
func (o promptIDTestOutput) GetHeader(string) string { return "" }

func TestPikewayPreparedPromptIDCrossAccountFailover(t *testing.T) {
	const rawPromptID = "11111111-1111-4111-8111-111111111111"
	body := []byte(`{"project":"proj","model":"gemini","labels":{"prompt_id":"top-stale","X-Aicode-Prompt-Id":"stale"},"request":{"labels":{"prompt_id":"` + rawPromptID + `","cascade_id":"cascade-1"}}}`)

	prepareFor := func(ctx context.Context, providerID int64) []byte {
		p := antigravityRetryLoopParams{
			ctx:      ctx,
			provider: &gatewayprovider.ExecutionProvider{Record: provider.Record{ID: providerID}},
			c:        &attempt{Output: promptIDTestOutput{keyID: 9}},
		}
		_, in := pikewayPrepared(p)(nil, antigravity.RetryInput{})
		return in.PrepareBody(body)
	}
	ctxFor := func(name string) context.Context {
		return context.WithValue(context.Background(), telemetry.RequestID, "test-"+name)
	}
	promptIDOf := func(b []byte) string { return gjson.GetBytes(b, "request.labels.prompt_id").String() }

	t.Run("same-account retry keeps native id, cross-account remaps, A-B-A returns native", func(t *testing.T) {
		ctx := ctxFor(t.Name())

		firstA := prepareFor(ctx, 101)
		require.Equal(t, rawPromptID, promptIDOf(firstA))
		require.Equal(t, "top-stale", gjson.GetBytes(firstA, "labels.prompt_id").String(), "non-failover body unchanged")

		againA := prepareFor(ctx, 101)
		require.Equal(t, rawPromptID, promptIDOf(againA), "same-account retry does not remap")

		onB := prepareFor(ctx, 202)
		mappedB := promptIDOf(onB)
		require.NotEmpty(t, mappedB)
		require.NotEqual(t, rawPromptID, mappedB)
		require.Equal(t, antigravity.RemapAntigravityPromptIDForCredential("202", rawPromptID, "cascade-1"), mappedB)
		require.False(t, gjson.GetBytes(onB, "labels.prompt_id").Exists(), "stale top-level prompt_id removed")
		require.False(t, gjson.GetBytes(onB, "labels.X-Aicode-Prompt-Id").Exists())
		require.False(t, gjson.GetBytes(onB, "request.labels.X-Aicode-Prompt-Id").Exists())

		againB := prepareFor(ctx, 202)
		require.Equal(t, mappedB, promptIDOf(againB), "B retries pin the same per-credential remap")

		backA := prepareFor(ctx, 101)
		require.Equal(t, rawPromptID, promptIDOf(backA), "A-B-A back to A keeps native prompt_id")
	})

	t.Run("different requests are isolated and missing request ID never cross-remaps", func(t *testing.T) {
		ctxB := ctxFor(t.Name())
		outB := prepareFor(ctxB, 202)
		require.Equal(t, rawPromptID, promptIDOf(outB))

		withoutID := prepareFor(context.Background(), 303)
		require.Equal(t, rawPromptID, promptIDOf(withoutID))
	})

	t.Run("tracker expires stale entries and bounds size", func(t *testing.T) {
		antigravityPromptOrigins.mu.Lock()
		antigravityPromptOrigins.entries = make(map[string]antigravityPromptOriginEntry)
		antigravityPromptOrigins.mu.Unlock()

		for i := range antigravityPromptOriginMaxEntries + 16 {
			ctx := context.WithValue(context.Background(), telemetry.RequestID, fmt.Sprintf("bounded-%d", i))
			antigravityPromptIDCrossAccount(ctx, int64(i+1))
		}
		antigravityPromptOrigins.mu.Lock()
		count := len(antigravityPromptOrigins.entries)
		antigravityPromptOrigins.mu.Unlock()
		require.LessOrEqual(t, count, antigravityPromptOriginMaxEntries)
	})
}
