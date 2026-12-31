-- Owner, provider and expiration of explicit Gemini context caches. Google keeps
-- the contents; a cache can serve only requests sent through its own provider.
CREATE TABLE IF NOT EXISTS gemini_context_caches (
    id             BIGSERIAL PRIMARY KEY,
    public_id      VARCHAR(64)  NOT NULL UNIQUE,
    api_key_id     BIGINT       NOT NULL,
    group_id       BIGINT       NOT NULL,
    provider_id    BIGINT       NOT NULL,
    upstream_name  TEXT         NOT NULL,
    model          VARCHAR(255) NOT NULL,
    upstream_model VARCHAR(255) NOT NULL,
    display_name   VARCHAR(255) NOT NULL DEFAULT '',
    total_tokens   INTEGER      NOT NULL,
    pricing        JSONB        NOT NULL DEFAULT '{}',
    change_until   TIMESTAMPTZ,
    created_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    expire_time    TIMESTAMPTZ  NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_gemini_context_caches_owner ON gemini_context_caches (api_key_id, group_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_gemini_context_caches_expire ON gemini_context_caches (expire_time);
