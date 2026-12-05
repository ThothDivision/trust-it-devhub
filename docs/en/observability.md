# Observability

`GET /healthz` returns 204 when PostgreSQL responds and 503 otherwise. Scrape `http://localhost:8080/metrics` using an external Prometheus installation; the application Compose does not include a monitoring server or alert manager.

Metrics include request counts by method, route template and response status; duration buckets/count/sum; PostgreSQL reachability; persistence-unavailable responses; pending/processing and dead deliveries; oldest pending delivery age; dropped view events. Counters reset on process restart. The persistence-unavailable counter counts HTTP 503 responses, not every internal SQL error. When collection fails, queue gauges are zero: interpret them together with `trustit_postgres_up`.

The global queue includes future blockchain deliveries, so it can grow while chain processing is not implemented. Configure alerts accordingly. Investigate dead deliveries in PostgreSQL and worker logs; do not delete source events to hide delivery errors.

```sh
cd backend
docker compose ps
docker compose logs --tail=100 api analytics-worker postgres clickhouse
curl -i http://localhost:8080/healthz
curl http://localhost:8080/metrics
```

Nginx `start worker process` messages indicate startup, not a hang. Use detached Compose mode (`up -d`) to regain the shell. Check published ports and service logs if Swagger cannot be opened.
