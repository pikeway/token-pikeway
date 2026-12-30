ALTER TABLE content_moderation_cyber_warnings
    ADD COLUMN IF NOT EXISTS risk_log_only BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN content_moderation_cyber_warnings.risk_log_only IS
    'Site policy exception at recording time; permanently excluded from automatic penalties';
