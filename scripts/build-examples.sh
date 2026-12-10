#!/usr/bin/env bash
# Zips every example in examples/ for the release: dist/examples/theme-<slug>.zip and mod-<slug>.zip, each with the
# folder <slug>/ inside (as HobStack imports it). The landing page links to them through releases/latest/download/.
set -euo pipefail
cd "$(dirname "$0")/.."
out="$PWD/dist/examples"
rm -rf "$out" && mkdir -p "$out"
for kind in themes mods; do
  prefix=${kind%s} # theme / mod
  for dir in examples/$kind/*/; do
    slug=$(basename "$dir")
    (cd "examples/$kind" && zip -q -r -X "$out/$prefix-$slug.zip" "$slug" -x '*.DS_Store')
  done
done
ls -l "$out"
