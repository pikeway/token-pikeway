package anthropic

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient"
	"github.com/TokenFlux/TokenRouter/internal/upstream/internal/responsebody"
)

// pikeway_profile.go is a Pikeway addition: it reads the plan fields of the
// OAuth profile that belongs to an access token.

const claudeProfileURL = "https://api.anthropic.com/api/oauth/profile"

// FetchProfilePlan returns the organization type and rate limit tier. Errors
// never carry the proxy address or a response body.
func FetchProfilePlan(ctx context.Context, accessToken, proxyURL string) (orgType, tier string, err error) {
	client, err := httpclient.GetClient(httpclient.Options{ProxyURL: proxyURL, Timeout: 30 * time.Second, ValidateResolvedIP: true})
	if err != nil {
		return "", "", fmt.Errorf("oauth profile: no http client")
	}
	return fetchProfilePlan(ctx, client, claudeProfileURL, accessToken)
}

func fetchProfilePlan(ctx context.Context, client *http.Client, url, accessToken string) (orgType, tier string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("User-Agent", "token-pikeway")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("oauth profile request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("oauth profile: HTTP %d", resp.StatusCode)
	}
	var body struct {
		Organization struct {
			Type string `json:"organization_type"`
			Tier string `json:"rate_limit_tier"`
		} `json:"organization"`
	}
	if err := responsebody.DecodeJSONLimited(resp.Body, responsebody.DefaultMaxBytes, &body); err != nil {
		return "", "", fmt.Errorf("oauth profile: invalid response")
	}
	if body.Organization.Type == "" {
		return "", "", fmt.Errorf("oauth profile: no organization_type")
	}
	return body.Organization.Type, body.Organization.Tier, nil
}
