package anthropic

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient"
	"github.com/TokenFlux/TokenRouter/internal/upstream/internal/responsebody"
)

// pikeway_oauth.go is a Pikeway addition: plain account requests that belong to an
// OAuth access token.

const pikewayOAuthBase = "https://api.anthropic.com"

// SendOAuthRequest sends a GET, or a POST when body is not empty, and returns
// the reply whatever its status. Errors never carry the proxy address.
func SendOAuthRequest(ctx context.Context, accessToken, proxyURL, path string, body []byte) (int, []byte, error) {
	shared, err := httpclient.GetClient(httpclient.Options{ProxyURL: proxyURL, Timeout: 25 * time.Second, ValidateResolvedIP: true})
	if err != nil {
		return 0, nil, errors.New("oauth request: no http client")
	}
	client := *shared
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse } // keeps the token here
	return sendOAuthRequest(ctx, &client, pikewayOAuthBase+path, accessToken, body)
}

func sendOAuthRequest(ctx context.Context, client *http.Client, url, accessToken string, body []byte) (int, []byte, error) {
	method := http.MethodGet
	if len(body) > 0 {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("User-Agent", "token-pikeway")
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, errors.New("oauth request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	reply, err := io.ReadAll(io.LimitReader(resp.Body, responsebody.DefaultMaxBytes))
	if err != nil {
		return 0, nil, fmt.Errorf("oauth request: reply interrupted")
	}
	return resp.StatusCode, reply, nil
}
