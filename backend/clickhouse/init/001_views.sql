CREATE TABLE IF NOT EXISTS trustit.views
(
    event_id UUID,
    item_id UUID,
    viewed_at DateTime64(3, 'UTC')
)
ENGINE = ReplacingMergeTree
ORDER BY event_id;
