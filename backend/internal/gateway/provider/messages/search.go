package messages

import (
	"context"
	"errors"
	"net/http"

	"github.com/tidwall/gjson"

	gatewayexecution "github.com/TokenFlux/TokenRouter/internal/gateway/execution"
	"github.com/TokenFlux/TokenRouter/internal/gateway/failover"
	gatewayadapter "github.com/TokenFlux/TokenRouter/internal/gateway/provider"
	"github.com/TokenFlux/TokenRouter/internal/gateway/provider/search"
	"github.com/TokenFlux/TokenRouter/internal/gateway/requeststate"
	"github.com/TokenFlux/TokenRouter/internal/gateway/searchtools"
)

// search.go admits and executes emulated search for Messages requests.
// Messages requests containing emulated search can complete through the search
// service before a model exchange. Provider mode and group policy decide
// admission, and a search proxy failure is converted into a gateway failover
// signal for the outer provider loop.

// shouldEmulate asks the shared search emulator whether provider mode and group
// policy enable this request, returning the snapshotted searcher so emulate
// reuses it without reading Current a second time.
func (r *Runtime) shouldEmulate(ctx context.Context, target *gatewayadapter.ExecutionProvider, group *int64, body []byte) (searchtools.Searcher, bool) {
	return r.dependencies.Search.ResolveSearcher(ctx, searchtools.PolicyInput{
		Body:         body,
		Mode:         search.SearchProviderMode(&searchtools.ProviderPolicy{ID: target.Record.ID, Platform: target.Record.Platform, Type: target.Record.Type, Extra: target.Record.Extra}),
		Platform:     target.Record.Platform,
		ProviderType: target.Record.Type, // Pikeway
		GroupID:      group,
	})
}

// EmulateSearch answers a Messages request that only asks for web search when
// the provider's upstream speaks another protocol and has no such tool. The
// bool reports whether the request was taken; otherwise nothing was written.
func (r *Runtime) EmulateSearch(ctx context.Context, output HTTPBoundary, target *gatewayadapter.ExecutionProvider, group *int64, body []byte) (*gatewayexecution.NativeResult, bool, error) {
	if r == nil || r.dependencies.Search == nil {
		return nil, false, nil
	}
	searcher, ok := r.shouldEmulate(ctx, target, group, body)
	if !ok {
		return nil, false, nil
	}
	parsed := &requeststate.ParsedRequest{
		Body:  requeststate.NewRequestBodyRef(body),
		Model: gjson.GetBytes(body, "model").String(), Stream: gjson.GetBytes(body, "stream").Bool(),
	}
	result, err := r.emulate(ctx, output, target, parsed, searcher)
	if result != nil {
		result.Stream = parsed.Stream
	}
	return result, true, err
}

// emulate executes search using the parsed request, snapshotted searcher, and
// selected provider proxy, forwarding acceptance and output callbacks.
// ProxyFailure becomes a gateway failover signal; other errors pass back to the caller.
func (r *Runtime) emulate(ctx context.Context, output HTTPBoundary, target *gatewayadapter.ExecutionProvider, parsed *requeststate.ParsedRequest, searcher searchtools.Searcher) (*gatewayexecution.NativeResult, error) {
	proxyURL := ""
	if target.Record.ProxyID != nil && target.Record.Proxy != nil {
		proxyURL = target.Record.Proxy.URL()
	}
	result, err := r.dependencies.Search.Execute(ctx, searchtools.Request{
		Body: parsed.Body.Bytes(), Model: parsed.Model, Stream: parsed.Stream,
		ProviderID: target.Record.ID, ProviderName: target.Record.Name,
		ProxyURL: proxyURL, OnAccepted: parsed.OnUpstreamAccepted, Searcher: searcher,
	}, output.SearchOutput())
	if err != nil {
		// A proxy failure names an unusable selected path, so expose a
		// gateway failover signal for the outer loop to choose another
		// provider.
		if _, ok := errors.AsType[*searchtools.ProxyFailure](err); ok {
			return nil, &failover.UpstreamFailoverError{StatusCode: http.StatusBadGateway, ResponseBody: []byte(err.Error())}
		}
		return nil, err
	}
	return &gatewayexecution.NativeResult{Model: result.Model, Duration: result.Duration, Usage: result.Usage}, nil
}
