-- Mark usage rows whose cache creation tokens were estimated by the gateway, for
-- upstreams that charge cache writes without reporting a count. A constant
-- default changes metadata only. The timeout keeps a waiting ALTER from blocking
-- usage writes behind a long transaction.
SET LOCAL lock_timeout = '5s';

ALTER TABLE usage_logs
    ADD COLUMN IF NOT EXISTS cache_write_estimated BOOLEAN NOT NULL DEFAULT FALSE;
