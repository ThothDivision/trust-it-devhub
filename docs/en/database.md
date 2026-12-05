# Database and recovery

PostgreSQL migrations under `backend/cmd/api/migrations` run at API startup and are tracked in `schema_migrations`. PostgreSQL and ClickHouse have separate persistent Docker volumes.

- `items` selects the current producer version.
- `item_versions` stores producer fields, canonical bytes and hashes. Triggers reject updates/deletes.
- `item_history_events` stores append-only events with occurrence and receipt timestamps.
- `idempotency_keys` stores request hashes and saved responses.
- `outbox_events` stores transactional events; `outbox_deliveries` stores independent consumer state, leases, retries and errors.
- `blockchain_batches` and `item_batch_proofs` reserve storage for the future chain integration.
- ClickHouse `trustit.views` stores `event_id`, `item_id`, `viewed_at`.

Run from the repository root:

```sh
scripts/backup-postgres.sh backups/trustit.dump
scripts/verify-postgres-backup.sh backups/trustit.dump
```

The first command writes a custom-format `pg_dump`. The second restores it into a temporary database in the PostgreSQL container, checks key tables and removes the temporary database. It does not overwrite the application database. Allow sufficient disk space and run restore checks regularly. Schedule backups on the host and copy them to protected external storage. `backups/` is ignored by Git.

RPO=0 and RTO≤15 minutes are production targets requiring an explicit replication, WAL, failover and recovery configuration plus recovery exercises. Local volumes and periodic logical dumps do not meet those targets by themselves. These scripts do not back up ClickHouse.

Storage sizing must include structured fields plus stored canonical bytes, JSON overhead, history, outbox/idempotency retention, indexes, WAL, replicas and backups. At 10,000 cards/day and 64 KiB/card, one raw copy is about 228 GiB/year; canonical bytes introduce another substantial copy. At 2,000 history events/day and 1 KiB/event, history alone is about 713 MiB/year. Measure actual relation/index sizes with `pg_total_relation_size` and reserve capacity for WAL and restore work. Retention and measured compression ratios remain deployment decisions.
