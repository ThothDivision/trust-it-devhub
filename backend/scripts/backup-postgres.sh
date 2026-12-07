#!/bin/sh
set -eu

backup_file=${1:-"backups/trustit-$(date -u +%Y%m%dT%H%M%SZ).dump"}
mkdir -p "$(dirname "$backup_file")"
docker compose exec -T postgres sh -c 'pg_dump --format=custom --no-owner --username="$POSTGRES_USER" --dbname="$POSTGRES_DB"' > "$backup_file"
if [ ! -s "$backup_file" ]; then
	printf 'Backup file is empty: %s\n' "$backup_file" >&2
	exit 1
fi
printf 'PostgreSQL backup created: %s\n' "$backup_file"
