-- Application-stage HTTP dispatch diagnostics share conversation retention.
-- NULL distinguishes historical records from an enabled capture with no dispatch.
ALTER TABLE pikeway_conversation_requests
    ADD COLUMN IF NOT EXISTS outbound_attempts JSONB;
