# Trust-it

[Service overview (PDF)](docs/en/Original%20Goods%20%26%20Information%20Protection%20Service.pdf)

A Go API for public product cards, append-only logistics history and asynchronous view analytics. All development services run through Docker Compose.

## Repository layout

| Folder | What it is |
| --- | --- |
| [`backend`](backend/) | The Go API, analytics worker, PostgreSQL migrations, ClickHouse setup, Compose file, Dockerfile, OpenAPI spec, blockchain contract and worker. **Run every `docker compose`, `go` and `scripts/` command from here.** |
| [`frontend`](frontend/README.md) | The React app (source). `npm run build:site --prefix frontend` writes the static site into `site/`. |
| [`site`](site/) | The built frontend, committed and served by Shadw and Vercel (see [Deploying the frontend](#deploying-the-frontend-shadw-and-vercel)). |
| [`docs`](docs/en/README.md) | Documentation. |

The repository root holds only what a static host needs (`index.html`, `vercel.json`, `fluid.json`, `.vercelignore`, `site/`), so Shadw deploys it as a static site rather than as a container stack.

See [docs/en](docs/en/README.md) for detailed documentation, including [blockchain deployment and contract checks](docs/en/blockchain-config.md).

## Getting started

```sh
cd backend
cp .env.example .env
# Change local passwords in .env as needed.
docker compose up --build -d
```

Services include the API, PostgreSQL, ClickHouse, analytics worker, Swagger UI and Tabix. The API applies PostgreSQL migrations at startup. A ClickHouse initialization script creates the analytics table, which the worker also checks. PostgreSQL and ClickHouse use separate persistent Docker volumes.

### Local URLs

| Service | Address | Purpose |
| --- | --- | --- |
| API | [http://localhost:8080](http://localhost:8080) | Root redirects to Swagger UI |
| Swagger UI | [http://localhost:8082](http://localhost:8082) | Interactive documentation for all implemented endpoints |
| Tabix | [http://localhost:8083](http://localhost:8083) | SQL interface automatically configured for ClickHouse |
| ClickHouse HTTP | [http://localhost:8123](http://localhost:8123) | Database HTTP interface used by the worker and Tabix |
| PostgreSQL | `localhost:5432` | Transactional API database and outbox queue |

Prometheus metrics are available at [http://localhost:8080/metrics](http://localhost:8080/metrics). This endpoint is intended for local or trusted monitoring access.

Configure ports with `HTTP_PORT`, `SWAGGER_PORT`, `TABIX_PORT`, `CLICKHOUSE_HTTP_PORT` and `POSTGRES_PORT`. The native ClickHouse TCP port is available only inside the Docker network. When changing `SWAGGER_PORT`, update `SWAGGER_URL` too. When changing `CLICKHOUSE_HTTP_PORT`, update `TABIX_CH_HOST` to a browser-reachable address such as `localhost:8124`.

With `.env.example`, Tabix connects to ClickHouse at `localhost:8123` using `trustit` / `change-me-clickhouse`. Without `.env`, the default ClickHouse credentials are `trustit` / `trustit-dev`. Tabix and ClickHouse HTTP bind only to loopback (`127.0.0.1`). Change development passwords before deployment to a shared or production network. ClickHouse HTTP is exposed to the host so the Tabix browser client can connect directly.

## API v1

Application endpoints return JSON except the QR endpoint, which returns PNG. Use HTTPS in deployed environments. POST bodies are limited to 1 MiB.

### Create a product

`POST /api/v1/items`

Headers: `Content-Type: application/json` and a required `Idempotency-Key` (1–200 bytes).

```json
{
  "producer_id": "producer-123",
  "sku": "SKU-42",
  "name": "Sample product",
  "description": "Product description",
  "attributes": {"color": "blue", "weight_g": 250}
}
```

The server assigns a UUIDv4 and version 1. Product creation, version creation, the outbox event, blockchain delivery and idempotency record commit in one transaction. Reusing a key with the same body returns the saved response; a different body returns `409 Conflict`.

### Read a card and record a view

- `GET /api/v1/items/{item_id}` — JSON API.
- `GET /i/{item_id}` — public URL encoded in the QR image.

A successful read adds a view event to a bounded API buffer. The card request does not wait for the PostgreSQL outbox writer or ClickHouse. Events contain only event ID, product ID and UTC view time, without IP addresses or user identifiers. Buffer overflow or process restart can lose views before persistence, as permitted for analytics data.

The response contains an `item` object and a `history` array. A new version remains `unconfirmed` until publication and the configured number of confirmations. Errors use `{ "code": "...", "message": "...", "request_id": "..." }`.

### Get a QR code

`GET /api/v1/items/{item_id}/qr`

Returns a 256×256 PNG (`Content-Type: image/png`) linking to `PUBLIC_BASE_URL/i/{item_id}`. The image is generated on demand and is not stored. Invalid UUIDs return `400`; unknown products return `404`.

### Append a history event

`POST /api/v1/items/{item_id}/history`

Use `Content-Type: application/json`. Supply an `Idempotency-Key` header or an `event_id` in the body. When both are present, the header determines the request key.

```json
{
  "event_type": "warehouse_departure",
  "occurred_at": "2026-11-19T12:00:00Z",
  "actor_id": "distributor-17",
  "payload": {"warehouse": "msk-1"}
}
```

`event_type` and `occurred_at` are required; `payload` defaults to `{}`. The event and its `history_event.created` outbox record commit atomically. Ordinary operations cannot update or delete the event. Repeating the same key/body returns the original `201`; a conflicting key or reused `event_id` with a different request returns `409`. `actor_id` is a claimed value, not a verified identity.

`GET /healthz` returns `204` when PostgreSQL is available and `503` otherwise. `GET /` redirects to Swagger UI.

### Verify a product

`GET /api/v1/items/{item_id}/verification`

Returns the verification result and available proof metadata. A positive result requires matching producer data, leaf and Merkle proof, fresh index state and a live RPC root check. Unavailable verification returns `unconfirmed`.

## Outbox and analytics

PostgreSQL `outbox_events` is the transactional event source. `outbox_deliveries` provides a durable PostgreSQL delivery queue with independent consumer records, leases, retries and a `dead` status. Multiple consumers can process an event without acknowledging it prematurely for other consumers.

View events are persisted asynchronously with a `clickhouse` delivery. The analytics worker polls the queue, inserts events into `trustit.views` over HTTP using `JSONEachRow`, and acknowledges delivery only after a successful ClickHouse response. Failures retry with backoff for up to ten attempts, after which the delivery remains `dead` for diagnosis. Repeated delivery may create duplicate rows; `ReplacingMergeTree` deduplicates by `event_id` during part merges. Business metrics and retention are not finalized.

`item_version.created` events create a `blockchain_batcher` delivery handled by the worker in the `blockchain` profile. History events remain in the outbox for future consumers.

ClickHouse enables CORS for direct Tabix connections. ClickHouse credentials are passed to the local Tabix browser client, so use these settings only in local or protected networks and configure environment-specific passwords.

## PostgreSQL backups

Create a custom-format dump in `backups/`, which is excluded from Git:

```sh
cd backend
scripts/backup-postgres.sh
# Or specify an output path.
scripts/backup-postgres.sh /secure-backups/trustit.dump
```

Restore verification loads the dump into a separate temporary database in the PostgreSQL container, checks key tables and removes the temporary database:

```sh
scripts/verify-postgres-backup.sh backups/trustit-YYYYMMDDTHHMMSSZ.dump
```

Schedule backups on the host and regularly check restoration. The scripts do not configure scheduling, replication or resilient backup storage. Target RPO=0 and RTO≤15 minutes require a separate production configuration. See [storage sizing](docs/en/system-design.md#7-storage-sizing) for data-growth estimates and overhead considerations, including indexes, WAL, replicas and backups.

## Swagger and OpenAPI

Swagger UI runs as a Compose container at [http://localhost:8082](http://localhost:8082). The specification is [openapi.yaml](backend/openapi.yaml).

## Blockchain

Producers sign in through MetaMask, save products manually or import JSON, and select up to 1000 products under **Publish products** for one wallet transaction and one network fee. Saving a product does not open MetaMask. No service wallet or backend private key is used. Deploy wallet registry v2 and configure its address; the worker under the `blockchain` profile only observes confirmations. See [wallet setup](docs/en/blockchain-config.md).

```sh
cd backend
docker compose --profile blockchain up --build -d
```

See [protocol v1](docs/en/blockchain-protocol.md) and the [blockchain guide](docs/en/blockchain-config.md) for network configuration, deployment and contract checks.

## Current limitations

- Product creation and publication require an authenticated producer; publication is restricted to the product owner. History writes require a merchant.
- Publication requires wallet registry v2 and a funded producer wallet connected through the MetaMask browser extension. Legacy accounts are removed by the authorized migration 007; products remain.
- Views may be lost before PostgreSQL outbox persistence; analytics delivery does not block the API response.
- ClickHouse uses development credentials by default. Configure a password in `.env` before shared or production deployment. Tabix is accessible only through loopback.


## Deploying the frontend (Shadw and Vercel)

The repo is deploy-ready as a static site, in the same shape as the other Prometheus sites (for example LearnDart): a root [`fluid.json`](fluid.json) that tells Shadw to serve `site/` as static files, a [`.vercelignore`](.vercelignore) that keeps `backend/`, `frontend/` and `docs/` out of the deploy, a root [`vercel.json`](vercel.json) (`framework: null`, no install or build step, `outputDirectory: "site"`, `cleanUrls`, `fluid`), a second [`site/vercel.json`](site/vercel.json) with `outputDirectory: "."` for a project whose root directory is `site`, a root [`index.html`](index.html) that redirects to `site/`, and a favicon with a dark variant. The built app is committed in [`site/`](site/); the React source stays in [`frontend/`](frontend/). Live address: https://trust-it.shadw.app/.

```sh
npm ci --prefix frontend
npm run build:site --prefix frontend   # writes site/ (index.html, 404.html, favicon.svg, vercel.json, assets/)
```

Rebuild and commit `site/` after any change under `frontend/`. `backend/compose.yaml` still builds the frontend image from `frontend/` with `npm run build` into `dist/`, unchanged.

- **Without the root `Dockerfile` the deploy would be static only.** The Go API, PostgreSQL, ClickHouse and the workers need a host that runs containers (see the DevHub section above). On a static host the app opens and says the API is not reachable instead of failing with a parse error. To point a static build at a separate API, build with `VITE_API_BASE=https://api.example.com npm run build:site --prefix frontend`; that API must then allow the site's origin and credentials (CORS and a cross-site session cookie), which this repo does not configure.
- **Routes inside the app** (`/i/<id>`, `/publications`, `/products`) work on a static host: Vercel rewrites them to `index.html` (see `vercel.json`), and Shadw, which has no rewrites, serves `site/404.html`, a copy of `index.html`, for any unknown path.
- Assets are referenced relatively, so `site/index.html` also works from a subfolder. For the app's own deep routes, a one-line script in `index.html` resolves assets from the site root.

## Deploying on DevHub (API, pages and database in one container)

The root [`Dockerfile`](Dockerfile) builds the Go API from `backend/` and packs the built app from `site/` next to it. With `STATIC_DIR` set (the image sets it), the API serves the pages and `/api` from one origin, so no CORS, no proxy and no second service. [`fluid.json`](fluid.json) pins the container port (8080; the API also honours `PORT`).

1. Create a PostgreSQL database for the project in DevHub (it injects `DATABASE_URL`). The API applies its migrations at start and `GET /healthz` returns 204 once the database answers.
2. Set these environment variables on the project (the address is the project's live URL, with no trailing slash): `FRONTEND_URL`, `PUBLIC_BASE_URL`, and optionally `ADMIN_WALLETS`, `AUTHEO_RPC_URL`, `AUTHEO_CHAIN_ID` (21270) and `AUTHEO_CONTRACT_ADDRESS`. `FRONTEND_URL` must equal the browser's origin, because sign-in checks the `Origin` header against it.
3. Deploy from `main`.

ClickHouse and the analytics and blockchain workers are optional and are not part of this deploy: views are kept in the PostgreSQL outbox until a consumer runs. Rebuild and commit `site/` after any change under `frontend/`.

## React frontend

The English React interface is in [`frontend`](frontend/README.md). Start it with `cd backend && docker compose up -d --build api frontend` and open http://localhost:5173. Sign in through MetaMask. Set `PUBLIC_BASE_URL=http://localhost:5173` for QR codes to open product passports. See [wallet configuration](docs/en/blockchain-config.md) before publishing products.

Product creation now requires a producer session; history writes require a merchant session. The server derives `producer_id` from the authenticated account. Public reads remain available without a session. Administrator metrics are available only to admins. Blockchain confirmations remain asynchronous and are shown separately from database persistence.
