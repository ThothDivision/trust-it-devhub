ALTER TABLE blockchain_batches ADD COLUMN IF NOT EXISTS signed_transaction BYTEA;
ALTER TABLE blockchain_batches ADD COLUMN IF NOT EXISTS checked_at TIMESTAMPTZ;
