#!/usr/bin/env bash
# Sets the version both published modules carry, for a build that is not the committed placeholder, and stamps the
# protobufs version (scripts/protobufs-version.sh at the repo root) into FieldMetadataRegistry.protobufsVersion.
#   scripts/set-version.sh <version>
# Run from packages/kmp. The committed value is 0.0.0-SNAPSHOT; CI sets it from the tag or `git describe`.
set -euo pipefail

[ $# -eq 1 ] || { sed -n '2,5p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2; }
here=$(dirname "$0")
# Before any file below changes, or the checkout reads as dirty.
PV=$("$here/../../../scripts/protobufs-version.sh")
V="$1" yq -i '.settings.publishing.version = strenv(V)' "$here/../published.module-template.yaml"
PV="$PV" yq -i '.plugins.wire.protobufsVersion = strenv(PV)' "$here/../protobufs/module.yaml"
echo "version $1"
echo "protobufs version ${PV:-(empty)}"
