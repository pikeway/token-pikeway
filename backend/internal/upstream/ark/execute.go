package ark

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
	"github.com/TokenFlux/TokenRouter/internal/upstream"
)

// execute.go sends one Ark task request and returns its original reply.
// Creation never follows a redirect, because a repeated POST could start and
// charge a second video. Callers decide what a lost or failed reply means.

// Target provides one selected Ark provider with its response policy callbacks.
type Target struct {
	ProviderID int64
	Operation  Operation
	URL        string
	Token      string `json:"-"`
	UserAgent  string
	StartedAt  time.Time

	ApplyHeaders func(http.Header)
	Do           func(*http.Request) (*http.Response, error)
	// Enter optionally registers the attempt with application shutdown.
	Enter func() (func(), error)
	// AfterExchange classifies a transport error; its result ends the attempt.
	AfterExchange func(time.Duration, error) error
	// BeforeResponse handles rejected replies before the body is read.
	BeforeResponse func(*http.Response) error
	ReadBody       func(io.Reader) ([]byte, error)
	// TransformBody may replace the reply delivered to the client.
	TransformBody func([]byte) []byte
	CopyHeaders   func(http.Header, http.Header)
}

// Executor exchanges one Ark task request.
type Executor struct{}

// TargetID returns the selected provider identifier, or zero for nil targets.
func (t *Target) TargetID() int64 {
	if t == nil {
		return 0
	}
	return t.ProviderID
}

// String identifies the target without its credential.
func (t *Target) String() string { return fmt.Sprintf("ark target provider=%d", t.TargetID()) }

// GoString keeps the credential out of formatted diagnostics.
func (t *Target) GoString() string { return t.String() }

// Execute sends the request and delivers a successful reply. MediaBody keeps the
// original reply, before TransformBody, for task and usage inspection.
func (Executor) Execute(ctx context.Context, input upstream.AttemptInput, sink upstream.OutputSink) (result upstream.AttemptResult, failure error) {
	defer func() { result.Finish(ctx, failure) }()
	t, ok := input.Target.(*Target)
	if !ok || t == nil || t.Do == nil || t.ReadBody == nil {
		return result, errors.New("ark target is not configured")
	}
	if input.Protocol != protocol.ProtocolArkVideoTasks {
		return result, errors.New("unsupported ark protocol")
	}
	if t.Enter != nil {
		done, err := t.Enter()
		if err != nil {
			return result, err
		}
		defer done()
	}
	var body io.Reader
	if t.Operation == Create {
		body = bytes.NewReader(input.Body)
		ctx = upstream.WithHTTPUpstreamRedirectsDisabled(ctx)
	}
	req, err := http.NewRequestWithContext(ctx, t.Operation.Method(), t.URL, body)
	if err != nil {
		return result, fmt.Errorf("build ark request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+t.Token)
	req.Header.Set("Accept", "application/json")
	if t.Operation == Create {
		req.Header.Set("Content-Type", "application/json")
	}
	if t.UserAgent != "" {
		req.Header.Set("User-Agent", t.UserAgent)
	}
	if t.ApplyHeaders != nil {
		t.ApplyHeaders(req.Header)
	}
	sent := time.Now()
	resp, err := t.Do(req)
	result.CaptureRequestAttempt(resp)
	if t.AfterExchange != nil {
		err = t.AfterExchange(time.Since(sent), err)
	}
	if err != nil {
		return result, err
	}
	defer func() { _ = resp.Body.Close() }()
	if t.BeforeResponse != nil {
		if err := t.BeforeResponse(resp); err != nil {
			return result, err
		}
	}
	data, err := t.ReadBody(resp.Body)
	if err != nil {
		return result, err
	}
	result.RequestID = resp.Header.Get("x-request-id")
	result.UpstreamHeaders = resp.Header
	result.MediaBody = data
	result.Served = true
	if sink != nil {
		if t.TransformBody != nil {
			data = t.TransformBody(data)
		}
		output := upstream.NewOutputContext(sink)
		if t.CopyHeaders != nil {
			t.CopyHeaders(output.Writer.Header(), resp.Header)
		}
		contentType := resp.Header.Get("Content-Type")
		if contentType == "" {
			contentType = "application/json"
		}
		output.NextEvent(len(data) > 0, true)
		output.Data(resp.StatusCode, contentType, data)
		result.ClientDisconnect = output.Err() != nil
	}
	result.Duration = time.Since(t.StartedAt)
	return result, nil
}
