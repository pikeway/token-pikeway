package sdk

import (
	"context"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pluginpb "github.com/TokenFlux/TokenRouter/plugin-sdk/go/pluginpb/v1"
)

// hook_server.go adapts hook RPCs to the author interfaces. Each stream event
// is an independent call, so an update can drain this process between two
// events. The filter of a stream therefore lives in a table keyed by the call
// identity. The host names finished streams; entries of a lost host expire
// after an idle period and the table never exceeds a fixed size.

const (
	// Filters survive normal model pauses, while the table stays bounded even when the host never reports the end of its streams.
	hookFilterIdle  = 15 * time.Minute
	hookFilterLimit = 4096
)

// hookFilters retains the author's state of each open stream.
type hookFilters struct {
	// mu protects open; author callbacks always run outside this lock.
	mu   sync.Mutex
	open map[string]*hookFilter // call identity to stream state
}

// hookFilter joins one author filter with its last use.
type hookFilter struct {
	filter StreamFilter // author state, nil when the author keeps the stream
	used   time.Time    // most recent event time
}

// HookRequest forwards one client request to the author's RequestHook.
func (s *server) HookRequest(ctx context.Context, request *pluginpb.HookRequestRequest) (*pluginpb.HookVerdict, error) {
	if _, err := s.environment(); err != nil {
		return nil, err
	}
	hook, ok := s.implementation.(RequestHook)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "plugin has no request hook")
	}
	defer s.track(ctx)()
	return hookResult(hook.HookRequest(ctx, hookCall(request.GetCall()), request.GetBody()))
}

// HookResponse forwards one complete response to the author's ResponseHook.
func (s *server) HookResponse(ctx context.Context, request *pluginpb.HookResponseRequest) (*pluginpb.HookVerdict, error) {
	if _, err := s.environment(); err != nil {
		return nil, err
	}
	hook, ok := s.implementation.(ResponseHook)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "plugin has no response hook")
	}
	defer s.track(ctx)()
	return hookResult(hook.HookResponse(ctx, hookCall(request.GetCall()), request.GetBody()))
}

// HookStreamEvent forwards one event to the filter of its stream and creates
// that filter for the first event this process sees.
func (s *server) HookStreamEvent(ctx context.Context, request *pluginpb.HookStreamEventRequest) (*pluginpb.HookVerdict, error) {
	if _, err := s.environment(); err != nil {
		return nil, err
	}
	hook, ok := s.implementation.(StreamHook)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "plugin has no stream hook")
	}
	defer s.track(ctx)()
	filter := s.filters.get(hookCall(request.GetCall()), hook)
	if filter == nil {
		return &pluginpb.HookVerdict{}, nil
	}
	return hookResult(filter.HookEvent(ctx, StreamEvent{Name: request.GetEvent(), Body: request.GetBody(), Index: request.GetIndex()}))
}

// HookStreamEnd releases the state of one stream. Unknown streams succeed.
func (s *server) HookStreamEnd(_ context.Context, request *pluginpb.HookStreamEndRequest) (*pluginpb.HookStreamEndResponse, error) {
	s.filters.remove(request.GetCallId())
	return &pluginpb.HookStreamEndResponse{}, nil
}

// get returns the filter of a stream, creating it through the author's hook.
// The host sends events of one stream in order, so creation outside the lock
// cannot run twice for the same call.
func (f *hookFilters) get(call HookCall, hook StreamHook) StreamFilter {
	now := time.Now()
	f.mu.Lock()
	if entry := f.open[call.ID]; entry != nil {
		entry.used = now
		f.mu.Unlock()
		return entry.filter
	}
	f.mu.Unlock()
	entry := &hookFilter{filter: hook.HookStream(call), used: now}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.open == nil {
		f.open = make(map[string]*hookFilter)
	}
	if len(f.open) >= hookFilterLimit {
		f.shrinkLocked(now)
	}
	f.open[call.ID] = entry
	return entry.filter
}

// shrinkLocked removes expired streams, or the least recently used one when
// every stream is still active. The caller holds mu.
func (f *hookFilters) shrinkLocked(now time.Time) {
	oldest := ""
	for id, entry := range f.open {
		if now.Sub(entry.used) > hookFilterIdle {
			delete(f.open, id)
			continue
		}
		if oldest == "" || entry.used.Before(f.open[oldest].used) {
			oldest = id
		}
	}
	if len(f.open) >= hookFilterLimit {
		delete(f.open, oldest)
	}
}

// remove forgets one stream after the host reports its end.
func (f *hookFilters) remove(id string) {
	f.mu.Lock()
	delete(f.open, id)
	f.mu.Unlock()
}

// hookCall copies the transport identity into the author-facing value.
func hookCall(call *pluginpb.HookCall) HookCall {
	return HookCall{
		ID:        call.GetId(),
		Protocol:  call.GetProtocol(),
		Operation: call.GetOperation(),
		Model:     call.GetModel(),
		Stream:    call.GetStream(),
		GroupID:   call.GetGroupId(),
		Caller:    call.GetCaller(),
	}
}

// hookResult converts an author verdict or failure to its transport form.
func hookResult(verdict HookVerdict, err error) (*pluginpb.HookVerdict, error) {
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	result := &pluginpb.HookVerdict{Body: verdict.body, Drop: verdict.drop}
	if verdict.reject != nil {
		result.Reject = &pluginpb.HookRejection{Status: int32(verdict.reject.status), Message: verdict.reject.message}
	}
	return result, nil
}
