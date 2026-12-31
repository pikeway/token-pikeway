-- Record where the session identifier of a request came from, whether the client
-- declared it, and why its provider was chosen. Adding a nullable column without
-- a default changes metadata only. The timeout keeps a waiting ALTER from
-- blocking usage writes behind a long transaction.
SET LOCAL lock_timeout = '5s';

ALTER TABLE usage_logs
    ADD COLUMN IF NOT EXISTS session_resolution JSONB;
