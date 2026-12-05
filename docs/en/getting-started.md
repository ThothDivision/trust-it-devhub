# Getting started

From the `backend` folder of the repository, with Docker and Docker Compose installed:

```sh
cd backend
cp .env.example .env
# Set local passwords before the first initialization.
docker compose up --build -d
docker compose ps
```

Existing PostgreSQL volumes retain their initialized credentials; changing the environment file does not change an existing database password.

| Service | Default address |
| --- | --- |
| API (redirects to Swagger) | http://localhost:8080/ |
| Health | http://localhost:8080/healthz |
| Prometheus metrics | http://localhost:8080/metrics |
| Swagger UI | http://localhost:8082/ |
| Tabix | http://localhost:8083/ |
| ClickHouse HTTP | http://localhost:8123/ |
| PostgreSQL | localhost:5432 |

Tabix receives the ClickHouse connection settings from Compose. With `.env.example`, credentials are `trustit` / `change-me-clickhouse`. Its connection address must be reachable from your browser. Change `TABIX_CH_HOST` when changing the ClickHouse HTTP port. Tabix and ClickHouse HTTP bind to loopback.

```sh
docker compose logs --tail=100 api analytics-worker clickhouse swagger-ui
docker compose down
```

`down` preserves database volumes. The separate [blockchain deployer](blockchain-config.md) has its own Compose project; starting the application does not deploy a contract.
