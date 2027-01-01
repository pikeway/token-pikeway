package antigravity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash/fnv"
	"strconv"
	"strings"
)

// pikeway_cloak_session_id.go implements the signed 64-bit Antigravity Hub session
// ID rules from refused commit 55e5a7ead8. Random session IDs span the full signed
// int64 range, deterministic session IDs hash domain-separated inputs with 64-bit
// FNV-1a and format the bits as signed decimal (about half positive, half
// negative), and reasoning replay keys preserve the leading minus sign.

const antigravityDerivedSessionDomain = "cli-proxy-api:antigravity:derived-session"

// HashAntigravitySessionID hashes input with 64-bit FNV-1a and formats the bits as
// a canonical signed int64 decimal string matching Antigravity Hub's request.sessionId.
func HashAntigravitySessionID(input []byte) string {
	h := fnv.New64a()
	_, _ = h.Write(input)
	return strconv.FormatInt(int64(h.Sum64()), 10)
}

// GenerateAntigravityInt64SessionID draws eight random bytes from crypto/rand and
// formats them as a canonical signed int64 decimal string.
func GenerateAntigravityInt64SessionID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return strconv.FormatInt(int64(binary.BigEndian.Uint64(raw[:])), 10), nil
}

// DeriveAntigravityInt64SessionID deterministically maps a non-blank derived
// identity to a signed int64 session ID by placing the variable identity before
// the fixed domain suffix so trailing-byte variations avalanche into the FNV-1a
// sign bit. Blank identities return "".
func DeriveAntigravityInt64SessionID(identity string) string {
	identity = strings.TrimSpace(identity)
	if identity == "" {
		return ""
	}
	return HashAntigravitySessionID([]byte(identity + "\x00" + antigravityDerivedSessionDomain))
}

// DeriveAntigravitySessionIDForCredential deterministically scopes an identity
// (for example a canonical, execution, or derived session identity) to credentialID
// and kind using upstream's variable-before-domain-suffix FNV-1a input order.
// Blank identity returns "".
func DeriveAntigravitySessionIDForCredential(kind, credentialID, identity string) string {
	identity = strings.TrimSpace(identity)
	if identity == "" {
		return ""
	}
	input := strings.Join([]string{identity, strings.TrimSpace(credentialID), kind, "antigravity", "cli-proxy-api"}, "\x00")
	return HashAntigravitySessionID([]byte(input))
}

// ScopeAntigravitySessionIDForCredential deterministically scopes an explicit
// incoming request.sessionId (including a negative signed ID) to credentialID.
// When credentialID is blank, the trimmed sessionID is returned unchanged; when
// sessionID is blank, "" is returned.
func ScopeAntigravitySessionIDForCredential(credentialID, sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ""
	}
	if strings.TrimSpace(credentialID) == "" {
		return sessionID
	}
	return DeriveAntigravitySessionIDForCredential("explicit-session", credentialID, sessionID)
}

// AntigravityReasoningReplayScopeKey builds a "session:<sessionID>" replay key
// that preserves negative signed session IDs (never stripping "-") and, when
// callerScope is non-blank, namespaces the key as "caller:<sha256hex>:session:...".
// Blank sessionID returns "".
func AntigravityReasoningReplayScopeKey(callerScope, sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ""
	}
	key := "session:" + sessionID
	if caller := strings.TrimSpace(callerScope); caller != "" {
		sum := sha256.Sum256([]byte(caller))
		key = "caller:" + hex.EncodeToString(sum[:]) + ":" + key
	}
	return key
}
