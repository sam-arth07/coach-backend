#!/usr/bin/env bash
# Applies every migration to an empty database, reverts them all, applies them
# again, and checks that nothing is left behind and the schema comes out the same.
set -euo pipefail

: "${DATABASE_URL:?set DATABASE_URL to an empty database}"
read -ra migrate <<<"${MIGRATE:-migrate}"
migrate+=(-path "$(git rev-parse --show-toplevel)/db/migrations" -database "$DATABASE_URL")

# Newer pg_dump versions add \restrict lines with a random token.
dump() { pg_dump --schema-only --no-owner --exclude-table=schema_migrations "$DATABASE_URL" | sed -E '/^\\(un)?restrict /d'; }

tables="$(psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -Atc "SELECT count(*) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')")"
if [[ "$tables" != 0 ]]; then
  echo "error: refusing to run, the database already has $tables tables and this drops everything" >&2
  exit 1
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

dump >"$work/empty.sql"
"${migrate[@]}" up
dump >"$work/first.sql"
"${migrate[@]}" down -all
dump >"$work/reverted.sql"
"${migrate[@]}" up
dump >"$work/second.sql"

diff -u "$work/empty.sql" "$work/reverted.sql" || {
  echo "error: the down migrations leave something behind (see diff)" >&2
  exit 1
}
diff -u "$work/first.sql" "$work/second.sql" || {
  echo "error: up, down, up gives a different schema (see diff)" >&2
  exit 1
}
echo "Migrations apply, revert and re-apply cleanly."
