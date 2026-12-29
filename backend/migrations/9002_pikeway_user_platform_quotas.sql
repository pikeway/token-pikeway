-- 9002_pikeway_user_platform_quotas.sql is a Pikeway addition: how much one user
-- may spend per provider platform. NULL means no limit, 0 blocks the platform.
CREATE TABLE IF NOT EXISTS pikeway_user_platform_quotas (
    user_id           BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    platform          VARCHAR(32) NOT NULL,
    daily_limit_usd   DECIMAL(20,10) CHECK (daily_limit_usd >= 0),
    weekly_limit_usd  DECIMAL(20,10) CHECK (weekly_limit_usd >= 0),
    monthly_limit_usd DECIMAL(20,10) CHECK (monthly_limit_usd >= 0),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, platform)
);
