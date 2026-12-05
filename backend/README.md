# Trust-it backend

The Go API, analytics worker, PostgreSQL migrations, ClickHouse setup, blockchain contract and worker, the OpenAPI spec and the Docker Compose stack. Run every `docker compose`, `go` and `scripts/` command from this folder. See the [repository README](../README.md) for getting started and the [documentation](../docs/en/README.md).

This folder is not part of the static deploy: Shadw and Vercel serve `../site` (the built frontend) and ignore `backend/` (see `../fluid.json` and `../.vercelignore`).
