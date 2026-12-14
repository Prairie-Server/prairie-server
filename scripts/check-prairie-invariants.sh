#!/usr/bin/env bash
# Fails when Prairie-only code listed in scripts/prairie-invariants.txt is gone.
# Upstream syncs have repeatedly resolved files wholesale to upstream and
# deleted Prairie wiring while keeping its tests; this is a cheap, build-free
# tripwire that runs on every PR. See docs/upstream-sync.md.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
manifest=scripts/prairie-invariants.txt
failures=0
checked=0
while IFS=$'\t' read -r path min pattern why || [[ -n "${path:-}" ]]; do
  # [:space:] also covers the \r of a CRLF checkout on Windows.
  [[ -z "${path//[[:space:]]}" || "$path" == \#* ]] && continue
  checked=$((checked + 1))
  if [[ ! -f "$path" ]]; then
    echo "::error file=$path::Prairie invariant: file missing ($why)"
    failures=$((failures + 1))
    continue
  fi
  count=$(grep -cE -- "$pattern" "$path" || true)
  if (( count < min )); then
    echo "::error file=$path::Prairie invariant: /$pattern/ matched $count, need $min ($why)"
    failures=$((failures + 1))
  fi
done < "$manifest"

# Locale strings come from prairie-translations, which rebrands upstream Silo's strings on
# import. A Silo mention here means a string skipped that; fix it in prairie-translations and
# rerun scripts/sync-translations, never by editing these generated files. The one allowed
# mention is the silo-download-artifacts folder name Silo's downloader creates.
checked=$((checked + 1))
silo=$(grep -HoiE 'silo(-download-artifacts)?' web/src/locales/*.json web/src/locales/keys.ts \
  | grep -viE ':silo-download-artifacts$' | sort | uniq -c || true)
if [[ -n "$silo" ]]; then
  while read -r n match; do
    echo "::error file=${match%%:*}::Prairie invariant: ${match#*:} appears $n time(s) in locale strings (fix in prairie-translations)"
  done <<< "$silo"
  failures=$((failures + 1))
fi

if (( failures > 0 )); then
  echo "$failures of $checked Prairie invariants failed. If an upstream sync dropped this code, restore it; do not delete the invariant." >&2
  exit 1
fi
echo "All $checked Prairie invariants hold."
