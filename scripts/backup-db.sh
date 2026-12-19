#!/usr/bin/env bash
set -euo pipefail

# Anahix PostgreSQL backup script
# Usage: PGHOST=... PGPORT=... PGUSER=... PGPASSWORD=... PGDATABASE=anahix_prod ./scripts/backup-db.sh [output_dir]
OUT_DIR="${1:-./backups}"
mkdir -p "$OUT_DIR"
STAMP="$(date +%Y%m%d-%H%M%S)"
FILE="$OUT_DIR/anahix-${STAMP}.dump"
pg_dump --format=custom --no-owner --no-privileges --file="$FILE"
echo "Backup written: $FILE"
# Keep last 14 days
find "$OUT_DIR" -name 'anahix-*.dump' -mtime +14 -delete
