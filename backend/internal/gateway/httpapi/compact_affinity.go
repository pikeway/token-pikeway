package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/TokenFlux/TokenRouter/internal/gateway/session"
)

// compact_affinity.go carries the identity of a new compaction item from the
// response reader to the request lifecycle, which binds it to the provider that
// produced it once the answer was served.

// openAICompactionSeedKey holds the affinity seed of the observed compaction item.
const openAICompactionSeedKey = "openai_compaction_affinity_seed"

// ObserveOpenAICompaction watches resp for a compaction item when the request
// asked for one. Other requests keep their body reader. A new observation
// forgets the item of an earlier attempt, which another provider may have
// produced.
func ObserveOpenAICompaction(c *gin.Context, resp *http.Response) {
	if c == nil || resp == nil || !IsOpenAIResponsesCompactPath(c) && !IsOpenAINativeCompactionV2(c) {
		return
	}
	c.Set(openAICompactionSeedKey, "")
	resp.Body = session.ObserveCompactionResponse(resp.Body, func(seed string) { c.Set(openAICompactionSeedKey, seed) })
}

// RecordOpenAICompaction remembers the compaction item of a response body the
// gateway assembled itself, whose upstream bytes do not contain the item.
func RecordOpenAICompaction(c *gin.Context, body []byte) {
	if c == nil {
		return
	}
	if seed := session.OpenAICompactionResponseSeed(body); seed != "" {
		c.Set(openAICompactionSeedKey, seed)
	}
}

// OpenAICompactionSessionHash returns the routing hash that requests carrying
// the observed compaction item will derive without an explicit session, or
// empty when this request produced none. requestBody supplies the model for Grok
// affinity; grokAffinity is the classification this request had at admission,
// because the next request is hashed before a provider is selected as well.
func OpenAICompactionSessionHash(c *gin.Context, requestBody []byte, grokAffinity bool) string {
	if c == nil {
		return ""
	}
	return openAISessionHashFromSeed(c.GetString(openAICompactionSeedKey), requestBody, grokAffinity)
}
