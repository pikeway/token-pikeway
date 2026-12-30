-- Add individual effort overrides without changing legacy max values or catalog defaults.
-- An empty map inherits all defaults; explicit entries override only their effort.
ALTER TABLE pricing_config_model_pricing
    ADD COLUMN IF NOT EXISTS reasoning_effort_multipliers JSONB NOT NULL DEFAULT '{}'::jsonb;

COMMENT ON COLUMN pricing_config_model_pricing.reasoning_effort_multipliers IS
    'Token factors by final fixed reasoning effort; omitted entries inherit legacy max and catalog defaults';
