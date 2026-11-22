#!/usr/bin/env bash
# Install dependencies with @exo/* linked from a local exo checkout.
# Until @exo/* 0.1.0 is on the registry, this is the only way to install.
#
#   EXO_LOCAL=/path/to/exo scripts/link-exo.sh
#
# EXO_LOCAL is the exo repo working tree (the directory holding packages/).
# Its packages must be built (pnpm build in that checkout).
# No lockfile is read or written: link paths are machine-specific.
set -euo pipefail

: "${EXO_LOCAL:?set EXO_LOCAL to your exo checkout (the directory containing packages/)}"
[ -d "$EXO_LOCAL/packages/cli" ] || { echo "EXO_LOCAL: no packages/cli in $EXO_LOCAL" >&2; exit 1; }
[ -f "$EXO_LOCAL/packages/cli/dist/bin.js" ] || { echo "exo not built: run pnpm build in $EXO_LOCAL" >&2; exit 1; }

cd "$(dirname "$0")/.."
export EXO_LOCAL
exec pnpm install --no-frozen-lockfile --lockfile=false \
  --pnpmfile "$PWD/scripts/local-exo.pnpmfile.cjs" "$@"
