#!/usr/bin/env bash
# Prints the protobufs version a checkout generates bindings from, for the fieldmeta plugins' protobufs_version parameter.
#   scripts/protobufs-version.sh [checkout-dir]
# "2.8.3" at a release tag, "2.8.3+60.gc850826" 60 commits past it, ".dirty" appended for uncommitted changes.
# Prints nothing when git cannot describe the checkout (no tags fetched, not a git checkout). Works from any cwd;
# the directory defaults to the checkout holding this script.
set -euo pipefail

dir=${1:-"$(dirname "${BASH_SOURCE[0]}")/.."}
# Only the protobufs checkout's own tags count: a copy vendored without its .git would otherwise read the parent's.
top=$(git -C "$dir" rev-parse --show-toplevel 2>/dev/null) || exit 0
[ "$(cd "$top" && pwd -P)" = "$(cd "$dir" && pwd -P)" ] || exit 0
d=$(git -C "$dir" describe --tags --long --abbrev=7 --match 'v[0-9]*' --dirty 2>/dev/null) || exit 0

dirty=
case $d in *-dirty) dirty=.dirty; d=${d%-dirty} ;; esac
d=${d#v}
sha=${d##*-}
rest=${d%-*}
count=${rest##*-}
tag=${rest%-*}

if [ "$count" = 0 ] && [ -z "$dirty" ]; then
  v=$tag
else
  v="$tag+$count.$sha$dirty"
fi

# Same rule the plugins enforce, so a tag like v2.9.0-rc1 yields nothing rather than a value they reject.
[[ $v =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(\+(0|[1-9][0-9]*)\.g[0-9a-f]{7,12}(\.dirty)?)?$ ]] && [ ${#v} -le 32 ] || exit 0
echo "$v"
