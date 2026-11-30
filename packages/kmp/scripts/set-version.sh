#!/usr/bin/env bash
# Sets the version both published modules carry, for a build that is not the committed placeholder.
#   scripts/set-version.sh <version>
# Run from packages/kmp. The committed value is 0.0.0-SNAPSHOT; CI sets it from the tag or `git describe`.
set -euo pipefail

[ $# -eq 1 ] || { sed -n '2,4p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2; }
for module in protobufs serialization; do
  V="$1" yq -i '.settings.publishing.version = strenv(V)' "$(dirname "$0")/../$module/module.yaml"
done
echo "version $1"
