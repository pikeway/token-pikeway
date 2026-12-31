package gemini

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseCachedContentCreate(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	req, err := ParseCachedContentCreate([]byte(`{"model":"models/gemini-3-pro","display_name":"doc","expire_time":"2027-01-01T00:10:00.5Z","contents":[{"parts":[{"text":"a"}]}],"n":12345678901234567890}`), now, 24*time.Hour)
	require.NoError(t, err)
	require.Equal(t, "gemini-3-pro", req.Model)
	require.Equal(t, "doc", req.DisplayName)
	require.Equal(t, 601*time.Second, req.TTL)
	body, err := req.UpstreamBody("models/real", "tag")
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"models/real","displayName":"tag","ttl":"601s","contents":[{"parts":[{"text":"a"}]}],"n":12345678901234567890}`, string(body))
	require.Contains(t, string(body), "12345678901234567890")

	req, err = ParseCachedContentCreate([]byte(`{"model":"m"}`), now, 24*time.Hour)
	require.NoError(t, err)
	require.Equal(t, time.Hour, req.TTL)

	for _, body := range []string{
		`[]`, `null`, `{}`, `{"model":1}`, `{"model":"m","ttl":60}`, `{"model":"m","ttl":"60"}`, `{"model":"m","ttl":"0s"}`,
		`{"model":"m","ttl":"NaNs"}`, `{"model":"m","ttl":"+Infs"}`, `{"model":"m","ttl":"86401s"}`,
		`{"model":"m","ttl":"60s","expireTime":"2027-01-02T00:00:00Z"}`, `{"model":"m","expireTime":"2026-12-31T00:00:00Z"}`,
		`{"model":"m","displayName":"a","display_name":"b"}`,
	} {
		_, err := ParseCachedContentCreate([]byte(body), now, 24*time.Hour)
		require.Error(t, err, body)
	}
}

func TestParseCachedContentPatch(t *testing.T) {
	now := time.Now()
	ttl, err := ParseCachedContentPatch([]byte(`{"name":"cachedContents/a","ttl":"90.2s"}`), "ttl", now, time.Hour)
	require.NoError(t, err)
	require.Equal(t, 91*time.Second, ttl)
	for mask, body := range map[string]string{"": `{"model":"m","ttl":"1s"}`, "displayName": `{"ttl":"1s"}`, "ttl": `{}`} {
		_, err := ParseCachedContentPatch([]byte(body), mask, now, time.Hour)
		require.Error(t, err, body)
	}
}

func TestCachedContentReference(t *testing.T) {
	ref, err := FindCachedContent([]byte(`{"contents":[{"parts":[{"text":"a cached word"}]}]}`))
	require.NoError(t, err)
	require.Nil(t, ref)

	body := []byte(`{"cachedContent":"cachedContents/a","generateContentRequest":{"cachedContent":"cachedContents/a"}}`)
	ref, err = FindCachedContent(body)
	require.NoError(t, err)
	require.Equal(t, "cachedContents/a", ref.Name)
	body, err = ref.Rewrite(body, "cachedContents/up")
	require.NoError(t, err)
	require.JSONEq(t, `{"cachedContent":"cachedContents/up","generateContentRequest":{"cachedContent":"cachedContents/up"}}`, string(body))

	for _, body := range []string{
		`{"cached_content":"x"}`, `{"generate_content_request":{"cachedContent":"x"}}`, `{"cachedContent":1}`,
		`{"cachedContent":"a","generateContentRequest":{"cachedContent":"b"}}`,
	} {
		_, err := FindCachedContent([]byte(body))
		require.Error(t, err, body)
	}
}
