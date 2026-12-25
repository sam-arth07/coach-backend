#!/usr/bin/env bash
# Fails if any committed file is larger than MAX_KB. Large files stay in git
# history forever; media belongs in object storage.
set -euo pipefail

max_kb="${MAX_KB:-500}"
failed=0

while IFS= read -r -d '' entry; do
  path="${entry#*$'\t'}"
  read -r _ _ _ size <<<"${entry%%$'\t'*}"
  [[ "$size" == "-" ]] && continue # submodule
  if ((size > max_kb * 1024)); then
    echo "error: $path is $((size / 1024)) KB (limit ${max_kb} KB)" >&2
    failed=1
  fi
done < <(git ls-tree -r -l -z HEAD)

((failed == 0)) && echo "No file over ${max_kb} KB."
exit "$failed"
