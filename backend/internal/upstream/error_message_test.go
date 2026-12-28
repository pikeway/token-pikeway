package upstream

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestResponseIndicatesInsufficientBalance checks Chinese and English phrases
// in several raw response shapes. It also checks that unrelated quota or
// rate-limit wording and empty input stay unmatched.
func TestResponseIndicatesInsufficientBalance(t *testing.T) {
	t.Parallel()
	positive := []string{
		`{"error":{"message":"余额不足"}}`,
		`{"error":{"message":"Insufficient balance"}}`,
		`{"error":{"type":"insufficient_balance_error","code":"insufficient_balance"}}`,
		`{"code":"insufficient_credit"}`,
		`"balance is not enough"`,
		`"no enough balance"`,
	}
	for _, body := range positive {
		require.True(t, ResponseIndicatesInsufficientBalance([]byte(body)), body)
	}
	negative := []string{
		`{"error":{"message":"rate limit exceeded"}}`,
		`{"error":{"message":"quota exhausted"}}`,
		``,
	}
	for _, body := range negative {
		require.False(t, ResponseIndicatesInsufficientBalance([]byte(body)), body)
	}
}

// TestIsHTMLResponse varies HTML prefix case and leading whitespace alongside
// JSON, plain text, empty, and XML inputs. It checks prefix classification
// against each expected result.
func TestIsHTMLResponse(t *testing.T) {
	cases := []struct {
		name string // named response prefix scenario
		body string // raw response text fixture
		want bool   // expected HTML prefix classification
	}{
		{"doctype_lower", "<!doctype html><html></html>", true},
		{"doctype_upper", "<!DOCTYPE HTML>", true},
		{"bare_html", "<html lang=\"en\">", true},
		{"leading_whitespace", "\n\n   <html>", true},
		{"json_error", `{"error":{"message":"forbidden"}}`, false},
		{"plain_text", "Forbidden", false},
		{"empty", "", false},
		{"xml_declaration", `<?xml version="1.0"?><error/>`, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, IsHTMLResponse([]byte(tc.body)))
		})
	}
}

// TestIsCloudflareBlock separates Cloudflare's 1010 edge rejection from other
// 403 bodies, including one that happens to use the number 1010.
func TestIsCloudflareBlock(t *testing.T) {
	for body, want := range map[string]bool{
		"error code: 1010": true,
		`{"cloudflare_error":true,"error_code":1010}`:                      true,
		`{"error":{"cloudflare_error":true,"code":"1010"}}`:                true,
		`{"errors":[{"error_name":"browser_signature_banned"}]}`:           true,
		`{"error":{"code":1010,"message":"Forbidden"}}`:                    false,
		`{"cloudflare_error":true,"error_code":1020}`:                      false,
		`{"error":{"message":"account disabled, ref error code: 1010-b"}}`: false,
		"Forbidden": false,
	} {
		require.Equal(t, want, IsCloudflareBlock([]byte(body)), body)
	}
}

// TestResponseIndicatesRequestRateLimit separates request frequency from an
// exhausted quota, which needs the longer cooldown.
func TestResponseIndicatesRequestRateLimit(t *testing.T) {
	for body, want := range map[string]bool{
		`{"error":{"message":"您的账户已达到速率限制，请您控制请求频率"}}`:             true,
		`{"error":{"message":"Too many requests"}}`:                true,
		`{"error":{"message":"已达到 5 小时的使用上限，额度已用尽，请求频率"}}`:         false,
		`{"error":{"message":"rate limit exceeded: usage limit"}}`: false,
		`{"error":{"message":"bad request"}}`:                      false,
	} {
		require.Equal(t, want, ResponseIndicatesRequestRateLimit([]byte(body)), body)
	}
}
