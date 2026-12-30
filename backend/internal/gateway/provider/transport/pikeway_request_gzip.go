package transport

import (
	"net/http"

	"github.com/TokenFlux/TokenRouter/internal/infra/httpclient"
)

// pikeway_request_gzip.go binds application opt-in hosts to technical request encoding.

func (s *Client) pikewayGzipRequest(req *http.Request) *http.Request {
	if options := s.options(); options != nil {
		return httpclient.PikewayGzipRequest(req, options.PikewayGzipRequestHosts)
	}
	return req
}
