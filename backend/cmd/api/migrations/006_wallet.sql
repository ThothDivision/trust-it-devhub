ALTER TABLE users ADD COLUMN wallet_address TEXT UNIQUE;
CREATE TABLE wallet_challenges (
 token_hash TEXT PRIMARY KEY,
 address TEXT NOT NULL,
 role TEXT NOT NULL CHECK(role IN ('producer','merchant')),
 message TEXT NOT NULL,
 expires_at TIMESTAMPTZ NOT NULL
);
ALTER TABLE blockchain_batches ADD COLUMN publisher_address BYTEA;
ALTER TABLE blockchain_batches ADD COLUMN registry_key BYTEA;
