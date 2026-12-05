CREATE TABLE IF NOT EXISTS outbox_deliveries (
    outbox_id BIGINT NOT NULL REFERENCES outbox_events(outbox_id),
    consumer_name TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'processing', 'delivered', 'dead')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    locked_until TIMESTAMPTZ,
    delivered_at TIMESTAMPTZ,
    last_error TEXT,
    PRIMARY KEY (outbox_id, consumer_name)
);

CREATE INDEX IF NOT EXISTS outbox_deliveries_ready_idx
    ON outbox_deliveries (consumer_name, next_attempt_at, outbox_id)
    WHERE status IN ('pending', 'processing');

INSERT INTO outbox_deliveries(outbox_id, consumer_name)
SELECT outbox_id, 'blockchain_batcher'
FROM outbox_events
WHERE event_type = 'item_version.created'
ON CONFLICT (outbox_id, consumer_name) DO NOTHING;
