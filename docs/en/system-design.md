# Current wallet architecture

Wallet sign-in and producer-paid publication supersede the original backend batch-publisher design below. See [current configuration](blockchain-config.md) for the implemented flow and authorized legacy-account reset. No backend signing wallet is used.

# Trust-it — system design

This document combines the detailed system requirements and the implementation overview. SLOs and recovery objectives below are targets; the development Docker deployment does not itself guarantee them. Operational instructions are in [Getting started](getting-started.md), [Database](database.md), [Observability](observability.md), and [Blockchain configuration](blockchain-config.md).

## 1. Purpose and scope

Trust-it stores product information and logistics history. A user scans a QR code to open a public product card. A producer creates the original product data; supply-chain participants such as distributors append history events.

### Included in the first version

- Product creation and a public URL suitable for QR encoding.
- Appending logistics events and reading the card by its public ID.
- Batch anchoring of immutable producer data in an EVM blockchain and cryptographic verification.
- Anonymous view collection and ClickHouse analytics. Business metrics and retention remain separate decisions.

### Outside the scope

- End-user registration/login and an administration panel.
- Label design, printing and physical QR attachment; the API supplies a URL and PNG.
- Product images and SKU/name search.
- Updating or deleting published producer data. Corrections require a new immutable version; a version-creation API beyond version 1 is a future extension.

Reads are public and anonymous. Producer/distributor authentication and authorization are outside the current implementation, so write endpoints accept arbitrary callers. Producer and actor identifiers are self-declared.

## 2. Actors and main scenarios

1. **Producer creates a product.** Validate input, assign a random `item_id`, persist immutable producer version 1, and enqueue blockchain work. Return a public URL. Product, version, outbox event and idempotency response commit atomically.
2. **Batch worker anchors products.** Combine up to 1000 versions into a Merkle tree and publish the root to an EVM contract. Persist membership and proofs. Publish partial batches on a timer so low traffic does not wait for a full batch.
3. **Distributor appends history.** Store one append-only event containing occurrence time, server receipt time, type, payload and claimed actor. Commit history, outbox and idempotency result in one transaction. History is excluded from the producer commitment.
4. **User scans QR.** Load producer data and history, recompute the leaf, and check its proof against a confirmed root. History is returned separately and does not affect verification.
5. **Analytics.** Successful card reads enqueue events in a bounded asynchronous API buffer. A background writer persists them to the PostgreSQL outbox; a ClickHouse consumer delivers them. The card request does not wait for analytics delivery. Collect only event ID, product ID and UTC view time, without IP or user ID.

## 3. QR code and public identifier

A QR encodes `https://<domain>/i/<item_id>` in deployed environments. Local development uses the configured `PUBLIC_BASE_URL` over HTTP.

- Use a random, cryptographically generated opaque ID, represented as UUIDv4. UUIDv4 has 122 random bits after its fixed version/variant bits; the earlier requirement of at least 128 bits of entropy would require another identifier format. IDs are neither sequential nor derived from SKU, and do not authorize access.
- ID encryption is unnecessary for a public identifier and cannot prove physical authenticity or prevent QR copying. A compact random lookup token could be introduced later without changing the trust model.
- `GET /api/v1/items/{item_id}/qr` generates a 256×256 PNG on demand. Images are not persisted.
- Blockchain confirmation establishes integrity relative to committed producer data. It does not establish the truth of claims or the authenticity of a physical package.

## 4. Integrity verification requirements

Verification establishes that the current producer version hashes to a Merkle leaf whose root is committed in the contract and meets the configured confirmation policy.

### Committed fields

Commit `item_id`, `producer_id`, `sku`, `name`, `description`, `attributes`, schema/canonicalization versions and the product version number. The exact field set belongs to the versioned protocol. Exclude history, views, QR URLs, technical statuses and mutable metadata.

Producer versions remain immutable. Corrections require another version and commitment; retain previous versions and proofs. API verification identifies the version being checked.

### Canonicalization and hashing

- Use UTF-8 with explicit field ordering, number representation, null/absent-field rules and string/JSON encoding rules.
- Use EVM-compatible Keccak-256, with domain separation: `leaf = keccak256(0x00 || canonical_item_bytes)` and `parent = keccak256(0x01 || left_hash || right_hash)`.
- Persist exact canonical bytes so serializer changes cannot alter the verification material of old records.
- Publish a versioned protocol and vectors for independent implementations. Current v1 uses Go `encoding/json`, without Unicode normalization; see [protocol v1](blockchain-protocol.md) and [vectors](merkle-vectors.json). It is not RFC 8785 canonical JSON.

### Batching and the EVM contract

- Maximum batch size: 1000 leaves. Publish a partial batch within the configured maximum wait; the overall verification freshness target is five minutes. Current polling interval defaults to five seconds.
- Sort leaves deterministically by product UUID and integer version. Duplicate the last node at every odd tree level; a single leaf is its own root. Proofs record sibling hashes and directions.
- The contract accepts a unique batch ID, root and leaf count and emits `BatchCommitted`. Protocol version, timestamps and transaction metadata are maintained off-chain. Never send full cards, history or personal data to the contract.
- Persist leaf, product/version, batch ID, proof, chain ID, contract address, transaction hash and confirmation state. Clients can retrieve proof metadata for independent checking.
- The architectural goal permits checking locally indexed roots without RPC on every scan. The current implementation additionally checks the live RPC chain ID and root before a positive API result. Account for this dependency when measuring read latency.

### Public verification result

The public result is exactly `confirmed` or `unconfirmed`.

- Return `confirmed` only when the producer fields agree with canonical bytes, recomputed leaf and proof agree with the root, and chain confirmation requirements are met.
- Return `unconfirmed` for changed data, absent/invalid proof, publication or confirmation still pending, unknown root, stale index state or unavailable verification. Include a technical reason without treating unverified data as valid.
- Creation returns `unconfirmed`; it may expose internal progress separately. Do not claim confirmation before finality policy is met.
- Development uses two confirmations, not irreversible consensus finality. Recheck canonical block hashes and roots after reorgs and revoke local confirmation when necessary.

## 5. Functional requirements

- Create products with unique random IDs; replaying the same idempotent request must not create duplicates.
- Append history without overwriting previous events.
- Read public producer data, history and verification status.
- Generate a QR PNG by product ID linking to the public card.
- Return Merkle proofs and root metadata for independent verification.
- Publish view analytics asynchronously without waiting for ClickHouse.
- Provide idempotent `POST /api/v1/items/{item_id}/history`.

## 6. Nonfunctional requirements and load

### Baseline load

- 10,000 new products/day.
- Approximately 2000 history events/day, initially assuming one event for 20% of new products. Multiple events per product require revised sizing.
- 1,000,000 views/day.
- No peaks are assumed in the initial model; plan for 10× growth.
- Over 86,400 seconds/day: approximately 0.12 create RPS, 0.023 history RPS and 11.6 read RPS. At 10×: 1.2, 0.23 and 116 RPS. Determine burst, peak and retry headroom from measurements.
- Full 1000-item batches would yield about ten batches/day. The maximum wait may produce substantially more partial batches and transactions.

### Availability and latency targets

- Card reads: 99.9% availability per calendar month, daily p99 latency ≤1 second.
- Product creation: 99% monthly availability.
- History writes: provisional 99% monthly SLO.
- Availability SLI counts valid requests ending in success or expected business outcomes such as 404. Client errors do not count as downtime; timeouts, 5xx and dependency failures do. Report rate limiting separately and decide whether it affects the SLI.
- For a 30-day month, 99.9% permits about 43.2 minutes of errors; 99% permits 7 hours 12 minutes.

### Consistency and freshness

- Newly appended history should appear within seconds.
- Blockchain verification may lag creation by at most five minutes as a target. Before batching and confirmation, return `unconfirmed`.
- Chain publication is asynchronous and needs retries, oldest-unpublished-age monitoring, finality/reorg tracking and error recovery.

### Durability and recovery

- Target RPO=0 for acknowledged product creations and history writes. This requires a resilient synchronous durability configuration and verified backups; an asynchronous replica alone is insufficient.
- Target system RTO ≤15 minutes.
- Views and derived analytics may be lost; define analytics RPO alongside business metrics and retention.

### Geography and data handling

- Primary data and backups are intended to reside in Russia. Users may connect from any region; this does not require writes in multiple regions.
- Cards contain no end-user personal data. Collect minimal analytics and no IP or user ID by default. If personal data is introduced, separately establish processing grounds, retention, localization and deletion/anonymization requirements under applicable Russian law.

## 7. Storage sizing

- Do not persist QR images; retain the ID and assemble the URL or store it if required.
- At 64 KiB/card, 10,000 cards/day produce about 625 MiB/day or 228 GiB/year for one raw copy, before indexes, WAL, replicas and backups. At 10× growth: approximately 2.2 TiB/year. Stored canonical bytes introduce another substantial copy alongside structured fields.
- At 2000 history events/day and 1 KiB/event: approximately 713 MiB/year before overhead. This corrects the earlier 71 MiB estimate.
- At one million views/day and an illustrative 200 bytes/view: about 73 GB/year before compression. Confirm actual schema, compression, aggregates and retention.
- Merkle proofs and batch metadata are comparatively small but depend on tree depth and encoding.
- Include JSON/row overhead, indexes, outbox and idempotency retention, WAL, replication, backup retention and restore workspace. Measure actual relation/index sizes and compressed analytics storage; no exact production disk budget is established yet.

## 8. PostgreSQL schema

PostgreSQL is the transactional source of truth. Separate immutable producer versions, append-only history and mutable chain metadata. History is stored as individual rows rather than one JSON array and is excluded from the commitment. Timestamps are UTC. [Migrations](../../cmd/api/migrations) define the executable schema.

### `items` — product identity

One row selects the current version.

| Field | PostgreSQL type | Constraints and purpose |
| --- | --- | --- |
| `item_id` | `UUID` | Primary key; random public ID |
| `current_version` | `INTEGER` | NOT NULL; positive current version |
| `created_at` | `TIMESTAMPTZ` | NOT NULL; creation time |

### `item_versions` — immutable producer data

Insert new versions; do not update or delete existing producer rows.

| Field | PostgreSQL type | Constraints and purpose |
| --- | --- | --- |
| `item_id` | `UUID` | Part of primary key; FK to `items.item_id` |
| `version` | `INTEGER` | Part of primary key; positive, starts at 1 |
| `producer_id` | `TEXT` | NOT NULL; claimed producer |
| `sku` | `TEXT` | Nullable; not indexed in v1 |
| `name` | `TEXT` | NOT NULL |
| `description` | `TEXT` | NOT NULL; defaults to empty text |
| `attributes` | `JSONB` | NOT NULL; defaults to `{}` |
| `schema_version` | `INTEGER` | NOT NULL; producer schema version |
| `canonicalization_version` | `INTEGER` | NOT NULL; encoding version |
| `canonical_bytes` | `BYTEA` | NOT NULL; exact hashing material |
| `canonical_hash` | `BYTEA` | NOT NULL; 32-byte domain-separated Keccak leaf |
| `created_at` | `TIMESTAMPTZ` | NOT NULL; version receipt time |
| `created_by` | `TEXT` | Nullable claimed source, not verified identity |
| `blockchain_status` | `TEXT` | NOT NULL; `pending`, `confirmed`, `failed` |
| `blockchain_batch_id` | `UUID` | Nullable FK to `blockchain_batches` |
| `confirmed_at` | `TIMESTAMPTZ` | Nullable local confirmation time |

Primary key: (`item_id`, `version`); index: (`blockchain_status`, `created_at`). Current worker leaves legacy chain columns in this immutable row unchanged and uses `item_batch_proofs` plus `blockchain_batches` for live status. Verification can return canonical bytes alongside fields and algorithm metadata.

### `item_history_events` — append-only history

Ordinary application operations cannot update or delete events. With authentication absent, `actor_id` is a claim.

| Field | PostgreSQL type | Constraints and purpose |
| --- | --- | --- |
| `event_id` | `UUID` | Primary key; client event identity when provided |
| `item_id` | `UUID` | NOT NULL; FK to `items` |
| `event_type` | `TEXT` | NOT NULL; e.g. warehouse arrival/departure |
| `occurred_at` | `TIMESTAMPTZ` | NOT NULL; claimed occurrence time |
| `recorded_at` | `TIMESTAMPTZ` | NOT NULL DEFAULT `now()`; server receipt time |
| `actor_id` | `TEXT` | Nullable claimed author |
| `payload` | `JSONB` | NOT NULL DEFAULT `{}` |

Index: (`item_id`, `occurred_at`, `event_id`).

### `blockchain_batches` — Merkle roots and publication state

| Field | PostgreSQL type | Constraints and purpose |
| --- | --- | --- |
| `batch_id` | `UUID` | Primary key; unique batch |
| `batch_root` | `BYTEA` | NOT NULL; 32-byte root |
| `item_count` | `INTEGER` | NOT NULL; 1–1000 |
| `protocol_version` | `INTEGER` | NOT NULL; format/algorithm version |
| `created_at` | `TIMESTAMPTZ` | NOT NULL; batch creation |
| `submitted_at` | `TIMESTAMPTZ` | Nullable transaction submission time |
| `chain_id` | `BIGINT` | Nullable until configured |
| `contract_address` | `BYTEA` | Nullable; 20 bytes |
| `transaction_hash` | `BYTEA` | Nullable; 32 bytes |
| `block_number` | `BIGINT` | Nullable until included |
| `finality_status` | `TEXT` | NOT NULL; `pending`, `confirmed`, `failed`, `reorged` |
| `finalized_at` | `TIMESTAMPTZ` | Nullable confirmation-policy completion time |
| `last_error` | `TEXT` | Nullable diagnostics |
| `signed_transaction` | `BYTEA` | Nullable signed transaction persisted before broadcast |
| `checked_at` | `TIMESTAMPTZ` | Nullable last receipt/root check time |

Index: (`finality_status`, `created_at`).

### `item_batch_proofs` — version inclusion proofs

| Field | PostgreSQL type | Constraints and purpose |
| --- | --- | --- |
| `item_id` | `UUID` | Part of primary key/composite FK to `item_versions` |
| `version` | `INTEGER` | Part of primary key/composite FK to `item_versions` |
| `batch_id` | `UUID` | NOT NULL; FK to `blockchain_batches` |
| `leaf_index` | `INTEGER` | NOT NULL; leaf position |
| `leaf_hash` | `BYTEA` | NOT NULL; 32 bytes |
| `merkle_proof` | `JSONB` | NOT NULL; sibling hashes and directions |
| `created_at` | `TIMESTAMPTZ` | NOT NULL |

Primary key: (`item_id`, `version`); unique (`batch_id`, `leaf_index`); index (`batch_id`).

### `outbox_events` — transactional event source

Insert events in the same transaction as product/history changes so forwarding can safely retry.

| Field | PostgreSQL type | Constraints and purpose |
| --- | --- | --- |
| `outbox_id` | `BIGINT GENERATED ALWAYS AS IDENTITY` | Primary key; processing order |
| `event_id` | `UUID` | NOT NULL UNIQUE; idempotent event identity |
| `aggregate_type` | `TEXT` | NOT NULL; e.g. `item_version`, `history_event`, `view` |
| `aggregate_id` | `TEXT` | NOT NULL; entity ID |
| `event_type` | `TEXT` | NOT NULL; message type |
| `payload` | `JSONB` | NOT NULL; minimal consumer payload |
| `created_at` | `TIMESTAMPTZ` | NOT NULL DEFAULT `now()` |
| `published_at` | `TIMESTAMPTZ` | Nullable legacy publication marker |
| `attempts` | `INTEGER` | NOT NULL DEFAULT 0 |
| `last_error` | `TEXT` | Nullable diagnostics |

Partial index on `outbox_id` where `published_at IS NULL`. Consumer delivery state is authoritative in `outbox_deliveries`; the shared publication marker does not acknowledge all consumers. Cleanup/archive policy remains an operational decision. No external broker is used currently.

### `outbox_deliveries` — PostgreSQL-backed delivery queue

| Field | PostgreSQL type | Constraints and purpose |
| --- | --- | --- |
| `outbox_id` | `BIGINT` | Part of primary key; FK to `outbox_events` |
| `consumer_name` | `TEXT` | Part of primary key; e.g. `clickhouse`, `blockchain_batcher` |
| `status` | `TEXT` | NOT NULL; `pending`, `processing`, `delivered`, `dead` |
| `attempts` | `INTEGER` | NOT NULL DEFAULT 0 |
| `next_attempt_at` | `TIMESTAMPTZ` | NOT NULL DEFAULT `now()` |
| `locked_until` | `TIMESTAMPTZ` | Nullable processing lease |
| `delivered_at` | `TIMESTAMPTZ` | Nullable completion time |
| `last_error` | `TEXT` | Nullable retry/dead-letter diagnostics |

Primary key: (`outbox_id`, `consumer_name`); partial index for pending/processing work. Each consumer has independent delivery state. ClickHouse claims ready tasks using `FOR UPDATE SKIP LOCKED`, recovers expired leases, backs off and marks deliveries dead after ten attempts. The blockchain worker instead serializes work with a session advisory lock, selects versions missing proofs and tracks transaction retries in `blockchain_batches`; it marks matching deliveries delivered on confirmation.

### `idempotency_keys`

Primary key `idempotency_key TEXT`; `request_hash BYTEA` (32 bytes), `response_body JSONB`, and `created_at TIMESTAMPTZ`. Store the request digest and original response atomically with the write.

### Indexes and integrity

- Read paths use product PK, (`item_id`, `version`), product/time history, pending batch state and ready outbox deliveries.
- SKU is neither unique nor indexed without a search/uniqueness requirement.
- Producer versions and history must reject UPDATE/DELETE. Current triggers enforce this; separate least-privilege application/migration roles remain deployment work.
- Avoid cascading product deletion; retain published versions and proofs for audit.

## 9. Stores and components

1. **Application/API gateway:** public reads, validation and request limits. Production TLS and write authentication require deployment/additional implementation.
2. **PostgreSQL:** ACID source of truth, with replication/backups selected for RPO/RTO. Read replicas and cache are optional. A high read/write ratio alone does not justify Cassandra at this load.
3. **Transactional outbox and queue:** atomic business/event writes, per-consumer state, leases, retries and dead-letter diagnostics.
4. **Batch worker:** computes leaves/proofs, forms batches, submits roots and retains proofs.
5. **EVM contract:** unique batch IDs, roots and public reads, with publication events. Full product data stays off-chain.
6. **Blockchain indexer:** current worker polls receipts, canonical block hashes, roots and confirmation depth; it is not a separate event-log indexing service.
7. **ClickHouse:** asynchronous view analytics, never the product-card source. `trustit.views(event_id,item_id,viewed_at)` uses ReplacingMergeTree to deduplicate during merges. Duplicates may remain visible beforehand; use `FINAL` when exact deduplication is required.
8. **Tabix:** Docker SQL UI connected to the browser-reachable ClickHouse host port, using development credentials supplied through environment settings.
9. **Optional cache:** invalidate producer data by version and account for verification freshness. No cache service is included currently.

Select hosting, replication, cache and any future broker based on Russian data-location requirements, RPO/RTO, cost and operational support.

## 10. API contract

Use HTTPS in deployment; local Compose uses HTTP. Responses are versioned JSON except the PNG QR endpoint and Prometheus metrics. Errors use `{ "code": "...", "message": "...", "request_id": "..." }`. Writes are idempotent and currently unauthenticated. [OpenAPI](../../openapi.yaml) is the executable endpoint reference; [User flow](user-flow.md) provides examples. Rate limiting/429 is a design requirement, not implemented behavior.

### Create a product

`POST /api/v1/items`, with `Idempotency-Key: <opaque key>` and producer fields. The server assigns UUID, dates, version and hash; the producer identity remains client-supplied.

`201 Created`: product ID, public URL, version, creation time and `unconfirmed` verification. Invalid data returns 400; the same key with different data returns 409; persistence failures return 503.

### Read a card

`GET /api/v1/items/{item_id}` and public alias `GET /i/{item_id}` return producer version, history and `{result: confirmed|unconfirmed, reason}` under `item.verification`. Detailed proof metadata is available from the verification endpoint.

Return 400 for invalid UUID, 404 for unknown products and 503 when the card cannot be loaded. If cryptographic verification is unavailable while the card is readable, return the card with `unconfirmed`.

### Generate a QR image

`GET /api/v1/items/{item_id}/qr`: 200, `Content-Type: image/png`, 256×256 PNG encoding the public card URL. Return 400 for invalid UUID and 404 for unknown products. Generate on demand without image storage.

### Append history

`POST /api/v1/items/{item_id}/history`: require `event_type`, `occurred_at`, optional `event_id`, `payload`, claimed `actor_id`. Supply either `Idempotency-Key` or `event_id`; the header takes precedence when both are present. Server `recorded_at` is authoritative receipt time; the actor identity and occurrence time are claims.

Return 201 with event identity/receipt time and replay the saved 201 for the same key/body. Return 400, 404, 409 for key/event identity conflicts, or 503 for persistence failure.

### Independent verification

`GET /api/v1/items/{item_id}/verification`: return `confirmed|unconfirmed`, reason and available metadata including version, canonical bytes, leaf, proof, batch root/ID, chain ID, contract address, transaction hash and last check time. An unbatched record returns the minimal unconfirmed response. Clients can recompute the proof and query the contract independently.

### System endpoints

`GET /` redirects to `SWAGGER_URL`. `GET /healthz` returns 204 for PostgreSQL availability or 503. `GET /metrics` exposes Prometheus text metrics. Swagger runs as a separate Docker service.

## 11. Reliability, security and monitoring

- `/metrics` exposes request counts and latency histograms by method/template, persistence-unavailable responses, PostgreSQL collection health, pending/processing and dead deliveries, oldest pending age and dropped view events. Use route templates rather than individual product IDs. Counters reset on restart. The persistence counter measures HTTP 503 responses, not every SQL error.
- `/healthz` checks API/database availability. Prometheus/Grafana and alert delivery are external to local Compose. Queue gauges must be interpreted with PostgreSQL collection health.
- [Backup script](../../backend/scripts/backup-postgres.sh) creates a custom-format dump. [Restore verification](../../backend/scripts/verify-postgres-backup.sh) restores to a temporary database, checks key tables and removes it. Operators must configure scheduling and protected external storage.
- Local volumes and logical backups do not guarantee RPO=0/RTO≤15 minutes. Establish synchronous replication/WAL durability, failover, offsite backups, monitoring, runbooks and regular recovery exercises.
- Use idempotent writes/consumers, transactional events, retry diagnostics and dead letters. Configure alerts for failed publication and ingestion delays.
- Additional production monitoring should cover oldest unpublished product, EVM confirmation lag and verification failures; these specific chain metrics/alerts are not yet exported.
- Use unpredictable IDs, rate limiting and enumeration monitoring. Public card data is not secret; rate limiting remains future work.
- Configure TLS, disk/backup encryption and access control for signing keys and integration secrets. Never store signing keys in source or the main database. Backend settings use ignored root `.env`; private keys stay in MetaMask.
- Bound card/payload sizes and validate versioned schemas. Current POST bodies are limited to 1 MiB.

## 12. Decisions, open parameters and implementation status

### Current blockchain configuration

Autheo Testnet, chain ID 21270, registry `0x2821D3458429E7f3749E7d35B35046535c04841F`. The `blockchain` Compose profile runs the Python/web3 publication and receipt-indexing worker. The signing wallet pays gas and must be an authorized publisher. See [deployment and configuration](blockchain-config.md) for the deployment record and commands.

MetaMask signs and submits producer-paid transactions. The worker only discovers publication events, checks receipts/canonical block hashes/roots and revisits confirmed batches. Defaults are two confirmations and a five-second interval. Chain metadata updates are separate from immutable producer rows. The API requires index state no older than 30 seconds, matching producer fields/canonical bytes/leaf/proof/root and a live RPC chain/root check. Verification failures return `unconfirmed`.

The complete path was exercised in Autheo Testnet on 2026-11-24: batch `6ead272e-2559-4f6e-86c5-21a5e08c4100`, transaction `0xef644d3a72700611b11b78b0a310b78c7bd11b35425b84aebbccd5941839f585`, block 1232235; verification/card returned confirmed and the outbox delivery became delivered. This historical check does not guarantee future network availability or production SLOs.

### Remaining operational decisions

1. Production network/RPC, publisher/admin key protection, gas funding, confirmation policy and reorg recovery exercises.
2. Confirm batching interval and gas budget against the five-minute end-to-end freshness target.
3. Review v1 serialization interoperability and expand independent canonicalization/proof vectors before protocol changes.
4. Confirm that the 20% history assumption means approximately 2000 events/day; revise if products have multiple events.
5. Confirm the provisional history-write SLO of 99% monthly.
6. Implement producer/distributor authentication, authorization and credential revocation in a future scope.
7. Define analytics metrics, retention, acceptable loss and ingestion lag; define outbox/idempotency cleanup.
8. Establish production monitoring, database roles, backup schedules, restore drills and a tested replication/failover configuration.

Development scripts and metrics provide an operational starting point; production resilience and recovery require an explicit deployment plan.
