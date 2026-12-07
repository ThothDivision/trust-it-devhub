CREATE TABLE IF NOT EXISTS items (
    item_id UUID PRIMARY KEY,
    current_version INTEGER NOT NULL CHECK (current_version > 0),
    created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS blockchain_batches (
    batch_id UUID PRIMARY KEY,
    batch_root BYTEA NOT NULL CHECK (octet_length(batch_root) = 32),
    item_count INTEGER NOT NULL CHECK (item_count BETWEEN 1 AND 1000),
    protocol_version INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    submitted_at TIMESTAMPTZ,
    chain_id BIGINT,
    contract_address BYTEA CHECK (contract_address IS NULL OR octet_length(contract_address) = 20),
    transaction_hash BYTEA CHECK (transaction_hash IS NULL OR octet_length(transaction_hash) = 32),
    block_number BIGINT,
    finality_status TEXT NOT NULL CHECK (finality_status IN ('pending', 'confirmed', 'failed', 'reorged')),
    finalized_at TIMESTAMPTZ,
    last_error TEXT
);
CREATE INDEX IF NOT EXISTS blockchain_batches_status_created_idx ON blockchain_batches (finality_status, created_at);

CREATE TABLE IF NOT EXISTS item_versions (
    item_id UUID NOT NULL REFERENCES items(item_id),
    version INTEGER NOT NULL CHECK (version > 0),
    producer_id TEXT NOT NULL,
    sku TEXT,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    attributes JSONB NOT NULL DEFAULT '{}'::jsonb,
    schema_version INTEGER NOT NULL,
    canonicalization_version INTEGER NOT NULL,
    canonical_bytes BYTEA NOT NULL,
    canonical_hash BYTEA NOT NULL CHECK (octet_length(canonical_hash) = 32),
    created_at TIMESTAMPTZ NOT NULL,
    created_by TEXT,
    blockchain_status TEXT NOT NULL DEFAULT 'pending' CHECK (blockchain_status IN ('pending', 'confirmed', 'failed')),
    blockchain_batch_id UUID REFERENCES blockchain_batches(batch_id),
    confirmed_at TIMESTAMPTZ,
    PRIMARY KEY (item_id, version)
);
CREATE INDEX IF NOT EXISTS item_versions_blockchain_status_created_idx ON item_versions (blockchain_status, created_at);

CREATE TABLE IF NOT EXISTS item_history_events (
    event_id UUID PRIMARY KEY,
    item_id UUID NOT NULL REFERENCES items(item_id),
    event_type TEXT NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL,
    recorded_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    actor_id TEXT,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX IF NOT EXISTS item_history_item_occurred_idx ON item_history_events (item_id, occurred_at, event_id);

CREATE TABLE IF NOT EXISTS item_batch_proofs (
    item_id UUID NOT NULL,
    version INTEGER NOT NULL,
    batch_id UUID NOT NULL REFERENCES blockchain_batches(batch_id),
    leaf_index INTEGER NOT NULL,
    leaf_hash BYTEA NOT NULL CHECK (octet_length(leaf_hash) = 32),
    merkle_proof JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (item_id, version),
    UNIQUE (batch_id, leaf_index),
    FOREIGN KEY (item_id, version) REFERENCES item_versions(item_id, version)
);
CREATE INDEX IF NOT EXISTS item_batch_proofs_batch_idx ON item_batch_proofs (batch_id);

CREATE TABLE IF NOT EXISTS outbox_events (
    outbox_id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    event_id UUID NOT NULL UNIQUE,
    aggregate_type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL,
    event_type TEXT NOT NULL,
    payload JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at TIMESTAMPTZ,
    attempts INTEGER NOT NULL DEFAULT 0,
    last_error TEXT
);
CREATE INDEX IF NOT EXISTS outbox_unpublished_idx ON outbox_events (outbox_id) WHERE published_at IS NULL;

CREATE TABLE IF NOT EXISTS idempotency_keys (
    idempotency_key TEXT PRIMARY KEY,
    request_hash BYTEA NOT NULL CHECK (octet_length(request_hash) = 32),
    response_body JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE OR REPLACE FUNCTION reject_append_only_mutation() RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION '% rows are append-only', TG_TABLE_NAME;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS item_versions_append_only ON item_versions;
CREATE TRIGGER item_versions_append_only BEFORE UPDATE OR DELETE ON item_versions
    FOR EACH ROW EXECUTE FUNCTION reject_append_only_mutation();
DROP TRIGGER IF EXISTS item_history_events_append_only ON item_history_events;
CREATE TRIGGER item_history_events_append_only BEFORE UPDATE OR DELETE ON item_history_events
    FOR EACH ROW EXECUTE FUNCTION reject_append_only_mutation();
