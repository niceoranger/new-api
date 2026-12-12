#!/usr/bin/env bash
# Daily PostgreSQL logical backup for Docker Compose deployments.
#
# Usage:
#   ./bin/backup-pg.sh
#   BACKUP_DIR=/var/backups/new-api RETENTION_DAYS=30 ./bin/backup-pg.sh
#
# Restore example:
#   docker compose exec -T postgres pg_restore -U root -d new-api --clean --if-exists < backup.dump

set -euo pipefail
umask 077

BACKUP_DIR="${BACKUP_DIR:-./backups/postgres}"
RETENTION_DAYS="${RETENTION_DAYS:-14}"
PG_SERVICE="${PG_SERVICE:-postgres}"
PG_USER="${PG_USER:-root}"
PG_DB="${PG_DB:-new-api}"

mkdir -p "$BACKUP_DIR"

STAMP="$(date +%Y%m%d-%H%M%S)"
TMP_FILE="${BACKUP_DIR}/${PG_DB}-${STAMP}.dump.tmp"
OUT_FILE="${BACKUP_DIR}/${PG_DB}-${STAMP}.dump"

cleanup() {
  rm -f "$TMP_FILE"
}
trap cleanup EXIT

docker compose exec -T "$PG_SERVICE" pg_dump -U "$PG_USER" -Fc --no-owner "$PG_DB" > "$TMP_FILE"
mv "$TMP_FILE" "$OUT_FILE"

if [ "$RETENTION_DAYS" -gt 0 ]; then
  find "$BACKUP_DIR" -type f -name "${PG_DB}-*.dump" -mtime "+${RETENTION_DAYS}" -delete
fi

echo "Backup written: ${OUT_FILE}"
