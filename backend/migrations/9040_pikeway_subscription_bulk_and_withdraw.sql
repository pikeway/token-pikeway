-- Pikeway: durable per-item subscription commands and offline payout receipts.
CREATE TABLE pikeway_subscription_commands (
    operation_id text PRIMARY KEY,
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT NOW()
);
CREATE TABLE pikeway_subscription_command_items (
    operation_id text NOT NULL REFERENCES pikeway_subscription_commands(operation_id),
    subscription_id bigint NOT NULL,
    result jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT NOW(),
    PRIMARY KEY (operation_id, subscription_id)
);
ALTER TABLE user_affiliate_ledger ADD COLUMN IF NOT EXISTS operation_id text;
ALTER TABLE user_affiliate_ledger ADD COLUMN pikeway_actor_id bigint;
CREATE UNIQUE INDEX pikeway_affiliate_ledger_operation_id
    ON user_affiliate_ledger(operation_id) WHERE operation_id IS NOT NULL;
