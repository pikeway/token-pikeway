package messages

import (
	"net/http"
	"strings"

	gatewayprovider "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient/tlsfingerprint"
)

// token_rotation.go repeats a request once when its Claude token was replaced
// while the request was in flight. The upstream then rejects the previous token
// although the provider already holds a working one, so the rejection must
// neither reach the client nor count against the provider.

// send dispatches request for target. A 401 for a superseded token is retried
// once with the stored token, which is written to token so later rebuilds of
// the same attempt use it too. Any other response is returned unchanged.
func (r *Runtime) send(request *http.Request, proxy string, target *gatewayprovider.ExecutionProvider, profile *tlsfingerprint.Profile, token *string) (*http.Response, error) {
	do := func(request *http.Request) (*http.Response, error) {
		return r.dependencies.Transport.DoWithTLS(request, proxy, target.Record.ID, target.Record.Concurrency, profile)
	}
	resp, err := do(request)
	if err != nil || resp.StatusCode != http.StatusUnauthorized || (request.Body != nil && request.GetBody == nil) {
		return resp, err
	}
	newer := r.dependencies.Credentials.Rotated(request.Context(), gatewayprovider.ExecutionRecord(target), *token)
	if newer == "" {
		return resp, nil
	}
	retry := request.Clone(request.Context())
	if request.GetBody != nil {
		if retry.Body, err = request.GetBody(); err != nil {
			return resp, nil
		}
	}
	for name, values := range retry.Header {
		if strings.EqualFold(name, "authorization") && len(values) == 1 && values[0] == "Bearer "+*token {
			values[0] = "Bearer " + newer
		}
	}
	_ = resp.Body.Close()
	*token = newer
	return do(retry)
}
