#!/bin/sh
set -eu

backup_file=${1:?Usage: scripts/verify-postgres-backup.sh <backup.dump>}
if [ ! -s "$backup_file" ]; then
	printf 'Backup file does not exist or is empty: %s\n' "$backup_file" >&2
	exit 1
fi

restore_db="trustit_restore_check_$(date -u +%Y%m%d%H%M%S)_$$"
cleanup() {
	docker compose exec -T postgres sh -c 'dropdb --if-exists --username="$POSTGRES_USER" "$1"' sh "$restore_db" >/dev/null 2>&1 || true
}
trap cleanup EXIT INT TERM

docker compose exec -T postgres sh -c 'createdb --username="$POSTGRES_USER" --owner="$POSTGRES_USER" "$1"' sh "$restore_db"
docker compose exec -T postgres sh -c 'pg_restore --exit-on-error --no-owner --username="$POSTGRES_USER" --dbname="$1"' sh "$restore_db" < "$backup_file"
table_count=$(docker compose exec -T postgres sh -c 'psql --tuples-only --no-align --username="$POSTGRES_USER" --dbname="$1" -c "SELECT count(*) FROM information_schema.tables WHERE table_schema = '\''public'\'' AND table_name IN ('\''items'\'', '\''item_versions'\'', '\''outbox_events'\'')"' sh "$restore_db" | tr -d '\r')
if [ "$table_count" -ne 3 ]; then
	printf 'Restore completed but expected tables are missing (found %s of 3).\n' "$table_count" >&2
	exit 1
fi
printf 'Backup restored and verified in temporary database %s.\n' "$restore_db"
