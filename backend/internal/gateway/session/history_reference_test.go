package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// history_reference_test.go covers history_reference.go against the in-memory
// owner store, and the record renewal in openai_ws_state_store.go.

// historyAuthorization is one request checked for user 7 in group 1, who owns
// resp_own and the item msg_own.
type historyAuthorization struct {
	name   string
	client protocol.ProtocolID
	body   string
	want   string // forwarded body; empty when a denial is expected
	reason string
	code   string
	thread bool
}

// brokenOwnerCache fails every ownership lookup.
type brokenOwnerCache struct {
	GatewayCache // unused operations
}

func (brokenOwnerCache) GetSessionProviderID(context.Context, int64, string) (int64, error) {
	return 0, errors.New("cache down")
}

// newHistoryOwners returns owners with the records historyAuthorization expects.
func newHistoryOwners(t *testing.T) (*HistoryOwners, HistoryCaller) {
	t.Helper()
	owners := &HistoryOwners{Store: NewOpenAIWSStateStore(nil), TTL: func() time.Duration { return time.Hour }}
	caller := HistoryCaller{GroupID: 1, UserID: 7, KeyID: 8}
	require.NoError(t, owners.Store.BindHTTPResponseOwner(t.Context(), 1, "resp_own", 7, 8, time.Hour))
	require.NoError(t, owners.Record(t.Context(), caller, []string{"msg_own", "call_own"}))
	return owners, caller
}

// TestAuthorizeHistory checks each reference shape: owned ones pass unchanged,
// session hints and references resolved by the request are removed, and the
// others are denied.
func TestAuthorizeHistory(t *testing.T) {
	const (
		responses = protocol.ProtocolOpenAIResponses
		chat      = protocol.ProtocolOpenAIChatCompletions
		messages  = protocol.ProtocolAnthropicMessages
		state     = historyStateCode
	)
	same := func(name string, client protocol.ProtocolID, body string) historyAuthorization {
		return historyAuthorization{name: name, client: client, body: body, want: body}
	}
	for _, tc := range []historyAuthorization{
		same("no reference", responses, `{"input":"hi"}`),
		same("null fields", responses, `{"previous_response_id":null,"conversation":null,"input":[]}`),
		same("owned response", responses, `{"previous_response_id":"resp_own"}`),
		same("owned item", responses, `{"input":[{"type":"item_reference","id":"msg_own"},{"id":"msg_own"}]}`),
		same("owned call", responses, `{"input":[{"type":"item_reference","id":"call_own"},{"type":"function_call_output","call_id":"call_own","output":"x"}]}`),
		same("owned thread", messages, `{"thread":{"type":"continue","previous_message_id":"msg_own"}}`),
		same("new thread", messages, `{"thread":{"type":"create"}}`),
		same("diagnostics", messages, `{"diagnostics":{"previous_message_id":"msg_other"}}`),
		same("generated image", responses, `{"input":[{"type":"image_generation_call","id":"ig_other","result":"AAAA"}]}`),
		same("message with ID", responses, `{"input":[{"id":"msg_other","role":"user","content":"hi"}]}`),
		{name: "conversation hint", client: responses, body: `{"conversation_id":"c","input":"hi"}`, want: `{"input":"hi"}`},
		{name: "chat conversation", client: chat, body: `{"messages":[],"conversation":"c","conversation_id":"c"}`, want: `{"messages":[]}`},
		{
			name: "item in the same input", client: responses,
			body: `{"input":[{"type":"function_call","id":"fc_1","call_id":"call_1"},{"type":"item_reference","id":"fc_1"},{"type":"item_reference","id":"call_1"},{"type":"function_call_output","call_id":"call_1","output":"x"}]}`,
			want: `{"input":[{"type":"function_call","id":"fc_1","call_id":"call_1"},{"type":"function_call_output","call_id":"call_1","output":"x"}]}`,
		},
		{name: "stateless reasoning", client: responses, body: `{"store":false,"input":[{"type":"item_reference","id":"rs_other"},"hi"]}`, want: `{"store":false,"input":["hi"]}`},
		same("owned reasoning", responses, `{"input":[{"type":"reasoning","id":"msg_own","summary":[]}]}`),
		same("reasoning with ciphertext", responses, `{"input":[{"type":"reasoning","id":"rs_other","summary":[],"encrypted_content":"x"}]}`),
		{name: "reasoning by ID", client: responses, body: `{"input":[{"type":"reasoning","id":"rs_other","summary":[]},"hi"]}`, want: `{"input":["hi"]}`},
		{
			name: "reasoning with a summary", client: responses,
			body: `{"input":[{"type":"reasoning","id":"rs_other","encrypted_content":"","summary":[{"type":"summary_text","text":"s"}]}]}`,
			want: `{"input":[{"type":"reasoning","encrypted_content":"","summary":[{"type":"summary_text","text":"s"}]}]}`,
		},
		{
			name: "reasoning twice", client: responses,
			body: `{"input":[{"type":"reasoning","id":"rs_other","encrypted_content":"x"},{"type":"reasoning","id":"rs_other","summary":[]}]}`,
			want: `{"input":[{"type":"reasoning","id":"rs_other","encrypted_content":"x"}]}`,
		},

		{name: "unknown response", client: responses, body: `{"previous_response_id":"resp_other"}`, reason: "previous_response_owner_mismatch"},
		{name: "unknown response in Chat", client: chat, body: `{"previous_response_id":"resp_other"}`, reason: "previous_response_owner_mismatch", code: state},
		{name: "message as response", client: responses, body: `{"previous_response_id":"msg_own"}`, reason: "previous_response_id_looks_like_message_id"},
		{name: "conversation", client: responses, body: `{"conversation":{"id":"c"}}`, reason: "conversation_unsupported", code: state},
		{name: "conversation in Chat input", client: chat, body: `{"input":"hi","conversation":"c"}`, reason: "conversation_unsupported", code: state},
		{name: "unknown item", client: responses, body: `{"input":[{"type":"item_reference","id":"msg_other"}]}`, reason: "item_reference_owner_mismatch", code: state},
		{name: "unknown item without an array", client: responses, body: `{"input":{"type":"item_reference","id":"msg_other"}}`, reason: "item_reference_owner_mismatch", code: state},
		{name: "unknown item with empty message fields", client: responses, body: `{"input":[{"id":"msg_other","role":"","content":null}]}`, reason: "item_reference_owner_mismatch", code: state},
		{name: "stateless item", client: responses, body: `{"store":false,"input":[{"type":"item_reference","id":"msg_other"}]}`, reason: "item_reference_owner_mismatch", code: state},
		{name: "stored reasoning", client: responses, body: `{"input":[{"type":"item_reference","id":"rs_other"}]}`, reason: "item_reference_owner_mismatch", code: state},
		{name: "image by ID", client: responses, body: `{"input":[{"type":"image_generation_call","id":"ig_other","result":null}]}`, reason: "item_reference_owner_mismatch", code: state},
		{name: "call named only by its output", client: responses, body: `{"input":[{"type":"item_reference","id":"call_other"},{"type":"function_call_output","call_id":"call_other","output":"x"}]}`, reason: "item_reference_owner_mismatch", code: state},
		{name: "unknown thread", client: messages, body: `{"thread":{"type":"continue","previous_message_id":"msg_other"}}`, reason: "thread_owner_mismatch", thread: true},
		{name: "thread ID that is not a string", client: messages, body: `{"previous_message_id":{"id":"msg_own"}}`, reason: "thread_owner_mismatch", thread: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owners, caller := newHistoryOwners(t)
			forwarded, denial := owners.Authorize(t.Context(), caller, tc.client, []byte(tc.body))
			if tc.reason == "" {
				require.Nil(t, denial)
				require.JSONEq(t, tc.want, string(forwarded))
				return
			}
			require.NotNil(t, denial)
			require.Equal(t, tc.reason, denial.Reason)
			require.Equal(t, tc.code, denial.Code)
			require.Equal(t, tc.thread, denial.Thread)
			require.LessOrEqual(t, len(denial.Message), 123, "a WebSocket close reason holds 123 bytes")
		})
	}
}

// TestAuthorizeHistoryByOwner repeats an owned reference for other callers. Only
// the same user in the same group may use it, with any of their keys.
func TestAuthorizeHistoryByOwner(t *testing.T) {
	owners, caller := newHistoryOwners(t)
	body := []byte(`{"previous_response_id":"resp_own","input":[{"type":"item_reference","id":"msg_own"}]}`)
	for name, tc := range map[string]struct {
		owners *HistoryOwners
		caller HistoryCaller
		owned  bool
	}{
		"same user, other key": {owners, HistoryCaller{GroupID: 1, UserID: 7, KeyID: 9}, true},
		"other user":           {owners, HistoryCaller{GroupID: 1, UserID: 17, KeyID: 18}, false},
		"other group":          {owners, HistoryCaller{GroupID: 2, UserID: 7, KeyID: 8}, false},
		"no identity":          {owners, HistoryCaller{GroupID: 1}, false},
		"no store":             {&HistoryOwners{}, caller, false},
		"no owners":            {nil, caller, false},
	} {
		t.Run(name, func(t *testing.T) {
			_, denial := tc.owners.Authorize(t.Context(), tc.caller, protocol.ProtocolOpenAIResponses, body)
			require.Equal(t, tc.owned, denial == nil)
		})
	}
	require.NoError(t, (*HistoryOwners)(nil).Record(t.Context(), caller, []string{"msg_1"}))
}

// TestAuthorizeHistoryFailsClosed denies a reference whose lookup fails and
// reports the failure for the log only.
func TestAuthorizeHistoryFailsClosed(t *testing.T) {
	owners := &HistoryOwners{Store: NewOpenAIWSStateStore(brokenOwnerCache{})}
	_, denial := owners.Authorize(t.Context(), HistoryCaller{GroupID: 1, UserID: 7, KeyID: 8}, protocol.ProtocolOpenAIResponses, []byte(`{"input":[{"id":"msg_1"}]}`))
	require.NotNil(t, denial)
	require.ErrorContains(t, denial.Cause, "cache down")
	require.NotContains(t, denial.Message, "cache")
}

// TestAuthorizeHistoryOnConnection admits identifiers that the connection
// received and stores nothing for them, because the answer may be unstored.
func TestAuthorizeHistoryOnConnection(t *testing.T) {
	owners, caller := newHistoryOwners(t)
	body := []byte(`{"previous_response_id":"resp_conn","input":[{"type":"item_reference","id":"msg_conn"}]}`)
	onConnection := caller
	onConnection.Connection = func(id string) bool { return id == "resp_conn" || id == "msg_conn" }
	forwarded, denial := owners.Authorize(t.Context(), onConnection, protocol.ProtocolOpenAIResponses, body)
	require.Nil(t, denial)
	require.JSONEq(t, string(body), string(forwarded))

	_, denial = owners.Authorize(t.Context(), caller, protocol.ProtocolOpenAIResponses, []byte(`{"input":[{"id":"msg_conn"}]}`))
	require.NotNil(t, denial)
}

// TestHistoryItemsOfTwoUsersAreIndependent records one identifier for two users,
// which can happen when their upstreams choose the same one.
func TestHistoryItemsOfTwoUsersAreIndependent(t *testing.T) {
	owners, caller := newHistoryOwners(t)
	other := HistoryCaller{GroupID: 1, UserID: 17, KeyID: 18}
	require.NoError(t, owners.Record(t.Context(), other, []string{"msg_own"}))
	for _, c := range []HistoryCaller{caller, other} {
		_, denial := owners.Authorize(t.Context(), c, protocol.ProtocolOpenAIResponses, []byte(`{"input":[{"id":"msg_own"}]}`))
		require.Nil(t, denial)
	}
}

// TestHistoryRecordsLastWhileInUse uses an item shortly before its record would
// expire and expects the record to outlive the original deadline.
func TestHistoryRecordsLastWhileInUse(t *testing.T) {
	owners := &HistoryOwners{Store: NewOpenAIWSStateStore(nil), TTL: func() time.Duration { return time.Hour }}
	caller := HistoryCaller{GroupID: 1, UserID: 7, KeyID: 8}
	key := historyItemKey(7, "msg_1")
	require.NoError(t, owners.Store.BindHTTPResponseOwner(t.Context(), 1, key, 7, 8, time.Minute))
	forwarded, denial := owners.Authorize(t.Context(), caller, protocol.ProtocolOpenAIResponses, []byte(`{"input":[{"id":"msg_1"}]}`))
	require.Nil(t, denial)
	require.True(t, gjson.ValidBytes(forwarded))
	binding := owners.Store.responseOwners[openAIWSResponseProviderMapKey(1, key)]
	require.Greater(t, time.Until(binding.expiresAt), 50*time.Minute)

	require.NoError(t, owners.Store.RenewHTTPResponseOwner(context.Background(), 1, key, 7, 8, time.Hour))
	require.Equal(t, binding, owners.Store.responseOwners[openAIWSResponseProviderMapKey(1, key)], "a fresh record is not rewritten")
	require.NoError(t, (*OpenAIWSStateStore)(nil).RenewHTTPResponseOwner(t.Context(), 1, key, 7, 8, time.Hour))
}
