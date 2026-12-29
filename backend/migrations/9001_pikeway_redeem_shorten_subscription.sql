-- 9001_pikeway_redeem_shorten_subscription.sql is a Pikeway addition: a negative
-- day count on a subscription code takes days away instead of granting them.
ALTER TABLE redeem_codes DROP CONSTRAINT IF EXISTS redeem_codes_validity_days_check;
ALTER TABLE redeem_codes ADD CONSTRAINT redeem_codes_validity_days_check
    CHECK (validity_days IS NULL OR (type = 'subscription' AND validity_days <> 0 AND validity_days BETWEEN -36500 AND 36500));
