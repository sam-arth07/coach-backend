#!/usr/bin/env bash
# Checks the migration files themselves, without a database:
#   - each is NNNNNN_name.up.sql or NNNNNN_name.down.sql, and has its pair
#   - numbers run 1, 2, 3... with no gap or duplicate (two branches can both
#     pick the next number and still merge without a conflict)
#   - with BASE_REF set, none that exists there was edited, renamed or deleted,
#     since databases that already applied it would never see the change
set -euo pipefail

cd "$(git rev-parse --show-toplevel)/db/migrations"
failed=0
fail() {
  echo "error: $*" >&2
  failed=1
}

expected=1
for file in *; do
  if [[ ! "$file" =~ ^([0-9]{6}_[a-z0-9_]+)\.(up|down)\.sql$ ]]; then
    fail "$file is not named NNNNNN_name.up.sql or NNNNNN_name.down.sql"
    continue
  fi
  name="${BASH_REMATCH[1]}"
  if [[ "${BASH_REMATCH[2]}" == down ]]; then
    [[ -f "$name.up.sql" ]] || fail "$file has no $name.up.sql"
    continue
  fi
  [[ -f "$name.down.sql" ]] || fail "$file has no $name.down.sql"
  number=$((10#${name%%_*}))
  ((number == expected)) || fail "$file should be number $expected (gap or duplicate)"
  expected=$((number + 1))
done

if [[ -n "${BASE_REF:-}" ]]; then
  changed="$(git diff --no-renames --diff-filter=MDT --name-only "$BASE_REF" HEAD -- .)"
  while IFS= read -r file; do
    [[ -z "$file" ]] || fail "$file is already merged; add a new migration instead of changing it"
  done <<<"$changed"
fi

((failed == 0)) && echo "Migration files are consistent."
exit "$failed"
