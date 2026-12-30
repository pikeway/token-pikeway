ALTER TABLE content_moderation_logs
    ADD COLUMN IF NOT EXISTS pikeway_engine_meta jsonb;

COMMENT ON COLUMN content_moderation_logs.pikeway_engine_meta IS
    'Independent audit engine, returned model, instruction version and unaudited image count; NULL for legacy or local decisions';
