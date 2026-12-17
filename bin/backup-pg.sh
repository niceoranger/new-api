#!/usr/bin/env bash
# Daily PostgreSQL logical backup for Docker Compose deployments.
#
# Usage:
#   ./bin/backup-pg.sh
#   BACKUP_DIR=/var/backups/new-api RETENTION_DAYS=30 ./bin/backup-pg.sh
#   BACKUP_ENCRYPTION_PASSPHRASE="..." ./bin/backup-pg.sh   # AES-256-CBC encrypted .dump.enc
#
# IMPORTANT:
#   Encrypted DB columns (payment keys, channel keys, 2FA secrets, OAuth secrets)
#   depend on CRYPTO_SECRET from .env. Back up .env separately in a secure vault!
#
# Restore examples:
#   Plain:     docker compose exec -T postgres pg_restore -U root -d new-api --clean --if-exists < backup.dump
#   Encrypted: openssl enc -d -aes-256-cbc -pbkdf2 -iter 600000 -pass env:BACKUP_ENCRYPTION_PASSPHRASE -in backup.dump.enc | \
#              docker compose exec -T postgres pg_restore -U root -d new-api --clean --if-exists

set -euo pipefail
umask 077

BACKUP_DIR="${BACKUP_DIR:-/var/backups/new-api/postgres}"
RETENTION_DAYS="${RETENTION_DAYS:-14}"
PG_SERVICE="${PG_SERVICE:-postgres}"
PG_USER="${PG_USER:-root}"
PG_DB="${PG_DB:-new-api}"
BACKUP_ENCRYPTION_PASSPHRASE="${BACKUP_ENCRYPTION_PASSPHRASE:-}"

mkdir -p "$BACKUP_DIR"

STAMP="$(date +%Y%m%d-%H%M%S)"
TMP_FILE="${BACKUP_DIR}/${PG_DB}-${STAMP}.dump.tmp"
OUT_FILE="${BACKUP_DIR}/${PG_DB}-${STAMP}.dump"

cleanup() {
  rm -f "$TMP_FILE" "${TMP_FILE}.enc"
}
trap cleanup EXIT

docker compose exec -T "$PG_SERVICE" pg_dump -U "$PG_USER" -Fc --no-owner "$PG_DB" > "$TMP_FILE"
if [ ! -s "$TMP_FILE" ]; then
  echo "Backup failed: empty dump produced" >&2
  exit 1
fi

if [ -n "$BACKUP_ENCRYPTION_PASSPHRASE" ]; then
  OUT_FILE="${OUT_FILE}.enc"
  export BACKUP_ENCRYPTION_PASSPHRASE
  openssl enc -aes-256-cbc -pbkdf2 -iter 600000 -salt -pass env:BACKUP_ENCRYPTION_PASSPHRASE -in "$TMP_FILE" -out "${TMP_FILE}.enc"
  mv "${TMP_FILE}.enc" "$OUT_FILE"
  rm -f "$TMP_FILE"
else
  mv "$TMP_FILE" "$OUT_FILE"
fi

if [ "$RETENTION_DAYS" -gt 0 ]; then
  find "$BACKUP_DIR" -type f \( -name "${PG_DB}-*.dump" -o -name "${PG_DB}-*.dump.enc" \) -mtime "+${RETENTION_DAYS}" -delete
fi

echo "Backup written: ${OUT_FILE}"
echo "Reminder: keep an off-site encrypted copy of .env (CRYPTO_SECRET / SESSION_SECRET) alongside DB backups."
