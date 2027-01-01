package antigravity

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// pikeway_cloak_session_id_test.go verifies FNV-1a 64 signed decimal formatting,
// random signed int64 generation, credential-scoped derivation formulas, and
// negative-preserving reasoning replay scope keys.

func referenceFNV1aSignedDecimal(input []byte) string {
	var h uint64 = 0xcbf29ce484222325
	for _, b := range input {
		h ^= uint64(b)
		h *= 0x100000001b3
	}
	return strconv.FormatInt(int64(h), 10)
}

func requireCanonicalSignedInt64(t *testing.T, value string) int64 {
	t.Helper()
	parsed, err := strconv.ParseInt(value, 10, 64)
	require.NoError(t, err, "value=%q", value)
	require.Equal(t, strconv.FormatInt(parsed, 10), value)
	return parsed
}

func TestHashAntigravitySessionIDFNV1a(t *testing.T) {
	for _, sample := range []string{"", "a", "hello", "session-1", "session-2", "cli-proxy-api\x00antigravity\x00canonical-session\x00auth-a\x00sess-1"} {
		got := HashAntigravitySessionID([]byte(sample))
		require.Equal(t, referenceFNV1aSignedDecimal([]byte(sample)), got)
		requireCanonicalSignedInt64(t, got)
	}
	// FNV-1a 64 of "a" is 0xaf63dc4c8601ec8c, which is a negative int64.
	var rawHash uint64 = 0xaf63dc4c8601ec8c
	require.Equal(t, strconv.FormatInt(int64(rawHash), 10), HashAntigravitySessionID([]byte("a")))
}

func TestGenerateAntigravityInt64SessionIDSigns(t *testing.T) {
	var pos, neg int
	for range 128 {
		id, err := GenerateAntigravityInt64SessionID()
		require.NoError(t, err)
		switch v := requireCanonicalSignedInt64(t, id); {
		case v > 0:
			pos++
		case v < 0:
			neg++
		}
	}
	require.Positive(t, pos)
	require.Positive(t, neg)
}

func TestDeriveAndScopeAntigravityInt64SessionID(t *testing.T) {
	require.Equal(t, "", DeriveAntigravityInt64SessionID("   "))
	require.Equal(t, HashAntigravitySessionID([]byte("ctx:v1:abc\x00cli-proxy-api:antigravity:derived-session")),
		DeriveAntigravityInt64SessionID(" ctx:v1:abc "))

	// Credential-scoped derivation matches upstream's variable-before-suffix input.
	want := HashAntigravitySessionID([]byte("sess-1\x00auth-a\x00canonical-session\x00antigravity\x00cli-proxy-api"))
	got := DeriveAntigravitySessionIDForCredential("canonical-session", "  auth-a  ", " sess-1 ")
	require.Equal(t, want, got)
	require.Equal(t, "", DeriveAntigravitySessionIDForCredential("canonical-session", "auth-a", ""))
	require.NotEqual(t, got, DeriveAntigravitySessionIDForCredential("canonical-session", "auth-b", "sess-1"))

	// Explicit session scoping: blank credential returns trimmed ID unchanged.
	require.Equal(t, "-987654321", ScopeAntigravitySessionIDForCredential("  ", " -987654321 "))
	require.Equal(t, "", ScopeAntigravitySessionIDForCredential("auth-a", " "))
	scoped := ScopeAntigravitySessionIDForCredential("auth-a", "-987654321")
	requireCanonicalSignedInt64(t, scoped)
	require.NotEqual(t, "-987654321", scoped)
	require.Equal(t, DeriveAntigravitySessionIDForCredential("explicit-session", "auth-a", "-987654321"), scoped)
	require.NotEqual(t, scoped, ScopeAntigravitySessionIDForCredential("auth-b", "-987654321"))

	// Sequential trailing identities avalanche into both positive and negative signs.
	var derivedPos, derivedNeg, authPos, authNeg int
	for i := range 64 {
		if v := requireCanonicalSignedInt64(t, DeriveAntigravityInt64SessionID(fmt.Sprintf("session-%d", i))); v > 0 {
			derivedPos++
		} else {
			derivedNeg++
		}
		if v := requireCanonicalSignedInt64(t, DeriveAntigravitySessionIDForCredential("canonical-session", "auth-a", fmt.Sprintf("claude:%d", i))); v > 0 {
			authPos++
		} else {
			authNeg++
		}
	}
	require.Positive(t, derivedPos)
	require.Positive(t, derivedNeg)
	require.Positive(t, authPos)
	require.Positive(t, authNeg)
}

func TestAntigravityReasoningReplayScopeKeyPreservesNegative(t *testing.T) {
	negID := HashAntigravitySessionID([]byte("a"))
	require.True(t, strings.HasPrefix(negID, "-"), "fixture must hash to a negative session ID")

	require.Equal(t, "session:"+negID, AntigravityReasoningReplayScopeKey("", negID))
	require.Equal(t, "session:"+negID, AntigravityReasoningReplayScopeKey("   ", negID))
	require.Equal(t, "", AntigravityReasoningReplayScopeKey("caller-1", "  "))

	sum := sha256.Sum256([]byte("caller-1"))
	wantScoped := "caller:" + hex.EncodeToString(sum[:]) + ":session:" + negID
	require.Equal(t, wantScoped, AntigravityReasoningReplayScopeKey(" caller-1 ", negID))
}
