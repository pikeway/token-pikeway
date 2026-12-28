//go:build integration

package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
	"github.com/TokenFlux/TokenRouter/internal/testutil/postgrescontainer"
)

// TestConversationStore saves three requests of two conversations and checks
// deduplication, reassembly, every filter and the cleanup.
func TestConversationStore(t *testing.T) {
	db := postgrescontainer.New(t)
	ctx, s := t.Context(), NewConversationStore(db)
	var userID, providerID int64
	require.NoError(t, db.QueryRow(`INSERT INTO users (email, password_hash) VALUES ('u@example.com', 'x') RETURNING id`).Scan(&userID))
	require.NoError(t, db.QueryRow(`INSERT INTO providers (name, platform, type) VALUES ('acc', 'anthropic', 'oauth') RETURNING id`).Scan(&providerID))

	const headers = `{"X-Custom":["first","second"]}`
	now := time.Now()
	save := func(at time.Time, body, reply string) int64 {
		require.NoError(t, s.Save(ctx, &pikeway.ConversationEntry{At: at, UserID: userID, APIKeyID: 1, ProviderID: providerID, Model: "m",
			Status: 200, RequestID: "r", Request: []byte(body), Response: []byte(reply), RequestHeaders: headers}))
		var id int64
		require.NoError(t, db.QueryRow(`SELECT max(id) FROM pikeway_conversation_requests`).Scan(&id))
		return id
	}
	blobs := func() (n int) {
		require.NoError(t, db.QueryRow(`SELECT count(*) FROM pikeway_conversation_blobs`).Scan(&n))
		return n
	}
	m1, m2 := `{"role":"user","content":"100% \"find\" C:\\dir \u0000 me"}`, `{"role":"assistant","content":"ok"}`
	id1 := save(now.Add(-72*time.Hour), `{"model":"m","system":"s","messages":[`+m1+`]}`, "first reply")
	id2 := save(now, `{"model":"m","system":"s","messages":[`+m1+`,`+m2+`,{"role":"user","content":"more"}]}`, "second\x00 reply")
	id3 := save(now, `{"messages":[{"role":"user","content":"other"}]}`, "")
	require.Equal(t, 5, blobs()) // system, m1, m2, more, other

	d, err := s.Get(ctx, id2)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"m","system":"s","messages":[{"role":"user","content":"100% \"find\" C:\\dir \u0000 me"},`+m2+`,{"role":"user","content":"more"}]}`, string(d.Request))
	require.Equal(t, "second reply", d.Response)
	require.JSONEq(t, headers, string(d.RequestHeaders))
	require.Equal(t, []string{"acc", "u@example.com", "more", "r"}, []string{d.ProviderName, d.UserEmail, d.Preview, d.RequestID})
	_, err = s.Get(ctx, 999)
	require.ErrorIs(t, err, pikeway.ErrConversationNotFound)

	ids := func(f pikeway.ConversationFilter) []int64 {
		rows, err := s.List(ctx, f)
		require.NoError(t, err)
		out := []int64{}
		for _, r := range rows {
			out = append(out, r.ID)
		}
		return out
	}
	require.Equal(t, []int64{id3, id2}, ids(pikeway.ConversationFilter{UserID: userID, ProviderID: providerID, From: now.Add(-time.Hour), To: now.Add(time.Hour)}))
	require.Equal(t, []int64{id3, id2}, ids(pikeway.ConversationFilter{LatestOnly: true}))
	require.Equal(t, []int64{id2, id1}, ids(pikeway.ConversationFilter{Conversation: d.Conversation}))
	require.Equal(t, []int64{id1}, ids(pikeway.ConversationFilter{Query: `100% "FIND" C:\dir`}))
	require.Empty(t, ids(pikeway.ConversationFilter{Query: `100_`}))
	require.Equal(t, []int64{id2}, ids(pikeway.ConversationFilter{Query: "second"}))
	require.Equal(t, []int64{id2}, ids(pikeway.ConversationFilter{BeforeID: id3, Limit: 1}))
	require.Empty(t, ids(pikeway.ConversationFilter{ProviderID: providerID + 1}))

	before, err := s.Usage(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(3), before.Requests)
	require.WithinDuration(t, now.Add(-72*time.Hour), *before.Oldest, time.Second)

	// Deleting the first request keeps the messages the second one still needs.
	_, err = db.Exec(`UPDATE pikeway_conversation_blobs SET last_used = NOW() - INTERVAL '3 days' WHERE body LIKE '%other%'`)
	require.NoError(t, err)
	n, err := s.DeleteBefore(ctx, now.Add(-24*time.Hour))
	require.NoError(t, err)
	require.Equal(t, int64(1), n)
	require.Equal(t, 4, blobs())
	d, err = s.Get(ctx, id2)
	require.NoError(t, err)
	require.NotContains(t, string(d.Request), "null")
	after, err := s.Usage(ctx)
	require.NoError(t, err)
	require.Less(t, after.Bytes, before.Bytes)

	// A message whose first request is gone is found through the next one.
	_, err = db.Exec(`UPDATE pikeway_conversation_blobs SET last_used = NOW() - INTERVAL '2 days'`)
	require.NoError(t, err)
	id4 := save(now, `{"messages":[`+m1+`]}`, "")
	require.Equal(t, []int64{id4}, ids(pikeway.ConversationFilter{Query: "find"}))
}
