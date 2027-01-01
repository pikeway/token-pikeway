package ark

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/protocol"
)

// tasks_test.go checks request validation, addresses and billable status parsing.

func TestParseTaskRequest(t *testing.T) {
	got, err := ParseTaskRequest([]byte(`{"model":" seedance ","callback_url":null,"content":[
		{"type":"text","text":"a"},{"type":"image_url","image_url":{"url":"https://example.com/a.png"}},{"type":"text","text":"b"},{"type":"later"}]}`))
	require.NoError(t, err)
	require.Equal(t, TaskRequest{Model: "seedance", Prompt: "a\nb", ImageURLs: []string{"https://example.com/a.png"}}, got)
	require.JSONEq(t, `{"prompt":"a\nb","images":[{"image_url":"https://example.com/a.png"}]}`, string(got.ModerationBody()))
	require.Nil(t, TaskRequest{Model: "seedance"}.ModerationBody())

	for name, body := range map[string]string{
		"invalid JSON":   `{"model":`,
		"array":          `[]`,
		"missing model":  `{"content":[{"type":"text","text":"a"}]}`,
		"numeric model":  `{"model":1,"content":[{"type":"text","text":"a"}]}`,
		"empty content":  `{"model":"m","content":[]}`,
		"string content": `{"model":"m","content":"a"}`,
		"callback":       `{"model":"m","content":[{"type":"text","text":"a"}],"callback_url":"https://example.com"}`,
		"repeated model": `{"model":"m","content":[{"type":"text","text":"a"}],"model":"n"}`,
		// An escaped key decodes to the same name for Ark.
		"escaped callback": `{"model":"m","content":[{"type":"text","text":"a"}],"callback_url":"https://example.com"}`,
	} {
		_, err := ParseTaskRequest([]byte(body))
		require.Error(t, err, name)
	}
}

func TestTaskURL(t *testing.T) {
	for base, want := range map[string]string{
		"https://ark.example.com":          "https://ark.example.com/api/v3/contents/generations/tasks",
		"https://ark.example.com/api/v3/":  "https://ark.example.com/api/v3/contents/generations/tasks",
		"https://relay.example.com/ark/v3": "https://relay.example.com/ark/v3/contents/generations/tasks",
	} {
		got, err := TaskURL(base, Create, "")
		require.NoError(t, err)
		require.Equal(t, want, got)
		got, err = TaskURL(base, Status, "cgt-1")
		require.NoError(t, err)
		require.Equal(t, want+"/cgt-1", got)
	}
	_, err := TaskURL("", Create, "")
	require.Error(t, err)
	for _, id := range []string{"", "..", "a/b", "a?b"} {
		_, err := TaskURL("https://ark.example.com", Delete, id)
		require.Error(t, err, id)
	}
}

func TestTaskReplies(t *testing.T) {
	require.Equal(t, "cgt-1", CreatedTaskID([]byte(`{"id":"cgt-1"}`)))
	for _, body := range []string{``, `{}`, `{"id":1}`, `{"id":"../x"}`} {
		require.Empty(t, CreatedTaskID([]byte(body)), body)
	}
	require.Equal(t, "ark:cgt-1", TaskKey(" cgt-1 "))
	require.Empty(t, TaskKey(" "))

	usage := `,"usage":{"completion_tokens":120,"total_tokens":120}}`
	done := ParseTaskStatus([]byte(`{"model":"m","status":"succeeded"` + usage))
	require.Equal(t, TaskStatus{Model: "m", State: "completed", OutputTokens: 120, UsageState: protocol.UsageValid}, done)
	for status, state := range map[string]string{"queued": "running", "running": "running", "failed": "failed", "expired": "failed", "cancelled": "canceled", "new-state": ""} {
		got := ParseTaskStatus([]byte(`{"status":"` + status + `"` + usage))
		require.Equal(t, state, got.State, status)
		require.Zero(t, got.OutputTokens, "only a finished video is billable")
	}
	for _, bad := range []string{`{"status":"succeeded"}`, `{"status":"succeeded","usage":{"completion_tokens":-5}}`, `not json`} {
		require.Zero(t, ParseTaskStatus([]byte(bad)).OutputTokens, bad)
	}
}
