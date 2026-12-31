package session

import (
	"bytes"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/cespare/xxhash/v2"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol/openai"
	"github.com/TokenFlux/TokenRouter/internal/protocol/wirejson"
)

// compaction_affinity.go keeps a conversation on its provider across a
// Responses compaction. Compaction replaces the history, so the first user
// message that anchors content affinity may be gone, while the new compaction
// item is encrypted for the account that produced it. The item itself is
// therefore the identity: the gateway binds its digest to the serving provider
// when the compaction completes, and every later request that carries the item
// derives the same digest.
//
// The digest selects a provider only. Access to stored responses is decided by
// ValidateHTTPResponseOwner, which never sees it.

const (
	// compactionSeedPrefix separates compaction identities from explicit IDs
	// and first-message seeds.
	compactionSeedPrefix = "compat_compaction_"
	// maxObservedCompactionBytes bounds the copy of one compaction response.
	// Larger responses pass through without an affinity binding.
	maxObservedCompactionBytes = 8 << 20
)

// compactionObserver copies a response body and reports its seed when closed.
type compactionObserver struct {
	io.ReadCloser              // upstream response body
	buffer        bytes.Buffer // bytes read so far, up to maxObservedCompactionBytes
	overflow      bool         // the response exceeded the limit and is ignored
	observe       func(string) // receives the nonempty seed once; nil afterwards
}

// OpenAICompactionSeed returns the affinity seed of the latest compaction item
// in a Responses request's input, or empty when the input has none. The latest
// item wins because it covers every earlier one.
func OpenAICompactionSeed(body []byte) string {
	if !bytes.Contains(body, []byte("compaction")) {
		return ""
	}
	return compactionSeed(wirejson.ParseView(body).Get("input"))
}

// OpenAICompactionResponseSeed returns the affinity seed of the compaction item
// in a buffered response or a Server-Sent Events stream, or empty when the
// response carries none.
func OpenAICompactionResponseSeed(body []byte) string {
	if gjson.ValidBytes(body) {
		return compactionSeed(gjson.GetBytes(body, "output"))
	}
	seed := ""
	for line := range bytes.Lines(body) {
		data, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:"))
		if !ok || !bytes.Contains(data, []byte("compaction")) {
			continue
		}
		event := gjson.ParseBytes(data)
		if found := compactionItemSeed(event.Get("item")); found != "" {
			seed = found
		}
		if found := compactionSeed(event.Get("response.output")); found != "" {
			seed = found
		}
	}
	return seed
}

// compactionSeed returns the seed of the last compaction item in items.
func compactionSeed(items gjson.Result) string {
	if !items.IsArray() {
		return ""
	}
	for _, item := range slices.Backward(items.Array()) {
		if seed := compactionItemSeed(item); seed != "" {
			return seed
		}
	}
	return ""
}

// compactionItemSeed digests the ciphertext, the only field clients must send
// back unchanged. The item ID is dropped by clients that disable storage.
func compactionItemSeed(item gjson.Result) string {
	if !openai.IsCompactionItemType(item.Get("type").String()) {
		return ""
	}
	encrypted := strings.TrimSpace(item.Get("encrypted_content").String())
	if encrypted == "" {
		return ""
	}
	return compactionSeedPrefix + strconv.FormatUint(xxhash.Sum64String(encrypted), 36)
}

// ObserveCompactionResponse returns body with a passive reader that calls
// observe with the seed of the compaction item once the body is closed. A body
// without such an item never calls it. Bytes reach the caller unchanged.
func ObserveCompactionResponse(body io.ReadCloser, observe func(seed string)) io.ReadCloser {
	if body == nil || observe == nil {
		return body
	}
	return &compactionObserver{ReadCloser: body, observe: observe}
}

// Read forwards one read and keeps a bounded copy of its bytes.
func (o *compactionObserver) Read(p []byte) (int, error) {
	n, err := o.ReadCloser.Read(p)
	if n > 0 && !o.overflow {
		if o.buffer.Len()+n > maxObservedCompactionBytes {
			o.overflow = true
			o.buffer = bytes.Buffer{}
		} else {
			_, _ = o.buffer.Write(p[:n])
		}
	}
	return n, err
}

// Close reports the observed seed and closes the upstream body.
func (o *compactionObserver) Close() error {
	if observe := o.observe; observe != nil {
		o.observe = nil
		if seed := OpenAICompactionResponseSeed(o.buffer.Bytes()); seed != "" {
			observe(seed)
		}
		o.buffer = bytes.Buffer{}
	}
	return o.ReadCloser.Close()
}
