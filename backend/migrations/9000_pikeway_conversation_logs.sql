-- Pikeway: request and reply log for administrators. Empty unless switched on.
-- Numbered from 9000 so upstream's own sequence never collides with it.

CREATE TABLE IF NOT EXISTS pikeway_conversation_requests (
    id               BIGSERIAL PRIMARY KEY,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    user_id          BIGINT NOT NULL DEFAULT 0,
    api_key_id       BIGINT NOT NULL DEFAULT 0,
    group_id         BIGINT NOT NULL DEFAULT 0,
    provider_id      BIGINT NOT NULL DEFAULT 0,
    request_id TEXT NOT NULL DEFAULT '',
    conversation_key TEXT NOT NULL DEFAULT '',
    protocol         TEXT NOT NULL DEFAULT '',
    path             TEXT NOT NULL DEFAULT '',
    model            TEXT NOT NULL DEFAULT '',
    ip_address       TEXT NOT NULL DEFAULT '',
    user_agent       TEXT NOT NULL DEFAULT '',
    status_code      INT NOT NULL DEFAULT 0,
    duration_ms      BIGINT NOT NULL DEFAULT 0,
    message_count    INT NOT NULL DEFAULT 0,
    preview          TEXT NOT NULL DEFAULT '',
    -- Request body without its large fields; those are in pikeway_conversation_blobs
    -- and "parts" lists their hashes. TEXT, not JSONB: JSONB rejects \u0000.
    envelope         TEXT NOT NULL DEFAULT '',
    parts            TEXT NOT NULL DEFAULT '',
    response         TEXT NOT NULL DEFAULT '',
    request_headers  TEXT NOT NULL DEFAULT '' -- JSON, credentials masked
);

CREATE INDEX IF NOT EXISTS idx_pikeway_conv_created ON pikeway_conversation_requests (created_at);
CREATE INDEX IF NOT EXISTS idx_pikeway_conv_key ON pikeway_conversation_requests (conversation_key, id);
CREATE INDEX IF NOT EXISTS idx_pikeway_conv_user ON pikeway_conversation_requests (user_id, id);
CREATE INDEX IF NOT EXISTS idx_pikeway_conv_provider ON pikeway_conversation_requests (provider_id, id);

-- One row per distinct message / system prompt / tool list. Every turn of a
-- conversation resends the whole history, so this keeps the log small.
CREATE TABLE IF NOT EXISTS pikeway_conversation_blobs (
    hash             TEXT PRIMARY KEY,
    body             TEXT NOT NULL,
    first_request_id BIGINT NOT NULL,
    last_used        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_pikeway_conv_blobs_last_used ON pikeway_conversation_blobs (last_used);
