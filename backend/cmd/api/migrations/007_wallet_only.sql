-- Authorized reset of legacy accounts. Immutable product/history records remain.
DELETE FROM user_sessions WHERE user_id IN (SELECT user_id FROM users WHERE wallet_address IS NULL);
DELETE FROM users WHERE wallet_address IS NULL;
DELETE FROM oauth_flows;
ALTER TABLE users ALTER COLUMN wallet_address SET NOT NULL;
ALTER TABLE blockchain_batches ADD COLUMN scan_from_block BIGINT NOT NULL DEFAULT 0;
ALTER TABLE blockchain_batches ADD COLUMN scan_next_block BIGINT NOT NULL DEFAULT 0;
