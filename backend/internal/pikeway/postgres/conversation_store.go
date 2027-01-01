package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lib/pq"

	"github.com/TokenFlux/TokenRouter/internal/pikeway"
)

// conversation_store.go keeps the conversation log in PostgreSQL. A message is
// stored once in pikeway_conversation_blobs; requests refer to it by hash.

const (
	conversationDeleteBatch = 1000
	// A blob's last_used is refreshed at most once a day, so it may lag behind
	// the newest request that needs it by that much, plus clock differences.
	conversationBlobMargin = 25 * time.Hour
)

// ConversationStore implements pikeway.ConversationStore.
type ConversationStore struct{ db *sql.DB }

// NewConversationStore keeps the log in db.
func NewConversationStore(db *sql.DB) *ConversationStore { return &ConversationStore{db: db} }

// Save writes one entry and the messages it is the first to contain.
func (s *ConversationStore) Save(ctx context.Context, e *pikeway.ConversationEntry) error {
	req := pikeway.SplitConversationRequest(e.Request)
	key := ""
	if req.Key != "" {
		key = fmt.Sprintf("%d-%s", e.APIKeyID, req.Key)
	}
	parts, err := json.Marshal(req.Parts)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO pikeway_conversation_requests
		(created_at,user_id,api_key_id,group_id,provider_id,request_id,conversation_key,protocol,path,model,
		 ip_address,user_agent,status_code,duration_ms,message_count,preview,envelope,parts,response,request_headers,outbound_attempts)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21) RETURNING id`,
		e.At, e.UserID, e.APIKeyID, e.GroupID, e.ProviderID, pikeway.ConversationText([]byte(e.RequestID)), key, e.Protocol,
		pikeway.ConversationText([]byte(e.Path)), pikeway.ConversationText([]byte(e.Model)), e.IP, pikeway.ConversationText([]byte(e.UserAgent)),
		e.Status, e.Duration.Milliseconds(), len(req.Parts.Items), req.Preview, req.Envelope, string(parts),
		pikeway.ReadableConversationResponse(e.Response), e.RequestHeaders, nullableOutboundAttempts(e.OutboundAttempts)).Scan(&id)
	if err != nil {
		return fmt.Errorf("insert request: %w", err)
	}

	// Most blobs are already stored: every turn resends the history. Ask first
	// instead of shipping them again.
	hashes := make([]string, 0, len(req.Blobs))
	for h := range req.Blobs {
		hashes = append(hashes, h)
	}
	fresh := map[string]bool{}
	rows, err := tx.QueryContext(ctx, `SELECT hash FROM pikeway_conversation_blobs
		WHERE hash = ANY($1) AND last_used > NOW() - INTERVAL '1 day'`, pq.Array(hashes))
	if err != nil {
		return fmt.Errorf("look up blobs: %w", err)
	}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			_ = rows.Close()
			return err
		}
		fresh[h] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_ = rows.Close()
	for h, body := range req.Blobs {
		if fresh[h] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO pikeway_conversation_blobs AS b (hash, body, first_request_id)
			VALUES ($1,$2,$3) ON CONFLICT (hash) DO UPDATE SET last_used = NOW(),
			first_request_id = CASE WHEN EXISTS (SELECT 1 FROM pikeway_conversation_requests r WHERE r.id = b.first_request_id)
				THEN b.first_request_id ELSE EXCLUDED.first_request_id END`, h, body, id); err != nil {
			return fmt.Errorf("insert blob: %w", err)
		}
	}
	return tx.Commit()
}

// Usage reports the stored (compressed) size without reading the texts.
func (s *ConversationStore) Usage(ctx context.Context) (pikeway.ConversationUsage, error) {
	var u pikeway.ConversationUsage
	var oldest sql.NullTime
	err := s.db.QueryRowContext(ctx, `SELECT r.n, r.bytes + b.bytes, r.oldest FROM
		(SELECT COUNT(*) AS n, MIN(created_at) AS oldest, COALESCE(SUM(300 + pg_column_size(envelope) + pg_column_size(parts)
			+ pg_column_size(response) + pg_column_size(request_headers) + COALESCE(pg_column_size(outbound_attempts), 0)), 0)::bigint AS bytes FROM pikeway_conversation_requests) r,
		(SELECT COALESCE(SUM(100 + pg_column_size(body)), 0)::bigint AS bytes FROM pikeway_conversation_blobs) b`).
		Scan(&u.Requests, &u.Bytes, &oldest)
	if oldest.Valid {
		u.Oldest = &oldest.Time
	}
	return u, err
}

// DeleteBefore removes requests older than cutoff, then the messages that no
// remaining request can refer to. It works in batches to keep locks short.
func (s *ConversationStore) DeleteBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	requests, err := s.deleteBatches(ctx, `DELETE FROM pikeway_conversation_requests WHERE id IN
		(SELECT id FROM pikeway_conversation_requests WHERE created_at < $1 ORDER BY created_at LIMIT $2)`, cutoff)
	if err != nil {
		return requests, fmt.Errorf("delete requests: %w", err)
	}
	if _, err := s.deleteBatches(ctx, `DELETE FROM pikeway_conversation_blobs WHERE last_used < $1 AND hash IN
		(SELECT hash FROM pikeway_conversation_blobs WHERE last_used < $1 LIMIT $2)`, cutoff.Add(-conversationBlobMargin)); err != nil {
		return requests, fmt.Errorf("delete blobs: %w", err)
	}
	return requests, nil
}

func (s *ConversationStore) deleteBatches(ctx context.Context, query string, cutoff time.Time) (int64, error) {
	var total int64
	for {
		res, err := s.db.ExecContext(ctx, query, cutoff, conversationDeleteBatch)
		if err != nil {
			return total, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += n
		if n < conversationDeleteBatch {
			return total, nil
		}
	}
}

const conversationRowSelect = `SELECT r.id, r.created_at, r.user_id, COALESCE(u.email,''), r.api_key_id, COALESCE(k.name,''),
	r.provider_id, COALESCE(p.name,''), r.request_id, r.conversation_key, r.protocol, r.path, r.model, r.ip_address,
	r.user_agent, r.status_code, r.duration_ms, r.message_count, r.preview`

const conversationRowJoins = ` LEFT JOIN users u ON u.id = r.user_id LEFT JOIN api_keys k ON k.id = r.api_key_id
	LEFT JOIN providers p ON p.id = r.provider_id`

func conversationRowDest(r *pikeway.ConversationRow) []any {
	return []any{
		&r.ID, &r.CreatedAt, &r.UserID, &r.UserEmail, &r.APIKeyID, &r.APIKeyName, &r.ProviderID, &r.ProviderName,
		&r.RequestID, &r.Conversation, &r.Protocol, &r.Path, &r.Model, &r.IP, &r.UserAgent, &r.Status, &r.DurationMS,
		&r.MessageCount, &r.Preview,
	}
}

// List returns matching entries, newest first.
func (s *ConversationStore) List(ctx context.Context, f pikeway.ConversationFilter) ([]pikeway.ConversationRow, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	var where []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if f.UserID > 0 {
		where = append(where, "r.user_id = "+arg(f.UserID))
	}
	if f.ProviderID > 0 {
		where = append(where, "r.provider_id = "+arg(f.ProviderID))
	}
	if f.Conversation != "" {
		where = append(where, "r.conversation_key = "+arg(f.Conversation))
	}
	if !f.From.IsZero() {
		where = append(where, "r.created_at >= "+arg(f.From))
	}
	if !f.To.IsZero() {
		where = append(where, "r.created_at < "+arg(f.To))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		// A blob names the request that first contained it. The text is stored
		// as JSON, so escape the needle the same way.
		needle := strings.TrimSuffix(strings.TrimPrefix(pikeway.ConversationJSON(q), `"`), `"`)
		p := arg("%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(needle) + "%")
		where = append(where, "(r.id IN (SELECT first_request_id FROM pikeway_conversation_blobs WHERE body ILIKE "+p+") OR r.response ILIKE "+p+")")
	}
	if f.LatestOnly {
		where = append(where, `(r.conversation_key = '' OR NOT EXISTS (SELECT 1 FROM pikeway_conversation_requests n
			WHERE n.conversation_key = r.conversation_key AND n.id > r.id))`)
	}
	if f.BeforeID > 0 {
		where = append(where, "r.id < "+arg(f.BeforeID))
	}
	q := conversationRowSelect + " FROM pikeway_conversation_requests r" + conversationRowJoins
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY r.id DESC LIMIT " + arg(f.Limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []pikeway.ConversationRow{}
	for rows.Next() {
		var r pikeway.ConversationRow
		if err := rows.Scan(conversationRowDest(&r)...); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Get returns one entry in full, or ErrConversationNotFound.
func (s *ConversationStore) Get(ctx context.Context, id int64) (*pikeway.ConversationDetail, error) {
	var d pikeway.ConversationDetail
	var envelope, partsRaw, headers string
	var outbound []byte
	dest := append(conversationRowDest(&d.ConversationRow), &envelope, &partsRaw, &d.Response, &headers, &outbound)
	err := s.db.QueryRowContext(ctx, conversationRowSelect+", r.envelope, r.parts, r.response, r.request_headers, r.outbound_attempts FROM pikeway_conversation_requests r"+
		conversationRowJoins+" WHERE r.id = $1", id).Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, pikeway.ErrConversationNotFound
	}
	if err != nil {
		return nil, err
	}
	if headers != "" {
		d.RequestHeaders = json.RawMessage(headers)
	}
	d.OutboundAttempts = json.RawMessage(outbound)
	var parts pikeway.ConversationParts
	if err := json.Unmarshal([]byte(partsRaw), &parts); err != nil {
		return nil, err
	}
	hashes := append([]string{}, parts.Items...)
	for _, h := range parts.Fields {
		hashes = append(hashes, h)
	}
	blobs := map[string]json.RawMessage{}
	rows, err := s.db.QueryContext(ctx, `SELECT hash, body FROM pikeway_conversation_blobs WHERE hash = ANY($1)`, pq.Array(hashes))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var h, body string
		if err := rows.Scan(&h, &body); err != nil {
			return nil, err
		}
		blobs[h] = json.RawMessage(body)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	request := map[string]json.RawMessage{}
	if json.Unmarshal([]byte(envelope), &request) != nil || request == nil {
		// Not a JSON object: stored as received.
		d.Request, err = json.Marshal(envelope)
		return &d, err
	}
	for field, h := range parts.Fields {
		request[field] = blobs[h]
	}
	if parts.List != "" {
		items := make([]json.RawMessage, len(parts.Items))
		for i, h := range parts.Items {
			items[i] = blobs[h]
		}
		if request[parts.List], err = json.Marshal(items); err != nil {
			return nil, err
		}
	}
	d.Request, err = json.Marshal(request)
	return &d, err
}
