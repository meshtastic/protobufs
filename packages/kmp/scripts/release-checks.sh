#!/usr/bin/env bash
# Gates for a staged KMP publication, used by snapshot-kmp.yml and a maintainer's shell (releases use the shared action's).
#
#   scripts/release-checks.sh no-snapshots <version>
#       Fail if any POM or Gradle module staged in $MAVEN_LOCAL (default ~/.m2/repository) for <version> depends on a -SNAPSHOT.
#   scripts/release-checks.sh wasm-ids <version>
#       Fail unless $MAVEN_LOCAL stages protobufs-wasm-js, protobufs-wasm-wasi and the serialization pair for <version>, the ids consumers resolve.
#       Toolchains before 0.15.0 stage the -wasmjs and -wasmwasi spellings instead.
set -euo pipefail

die() {
  echo "::error::$*" >&2
  exit 1
}

usage() {
  sed -n '2,8p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
}

no_snapshots() {
  local version="$1"
  local root="${MAVEN_LOCAL:-$HOME/.m2/repository}/org/meshtastic"
  local -a staged=()
  local path
  while IFS= read -r path; do
    staged+=("$path")
  done < <(find "$root" -path "*/$version/*" \( -name '*.pom' -o -name '*.module' \) 2>/dev/null)
  [ ${#staged[@]} -gt 0 ] || die "nothing staged for $version under $root; run publish mavenLocal first"
  local hits
  hits="$(grep -H -- '-SNAPSHOT' "${staged[@]}" || true)"
  [ -z "$hits" ] || die "$version depends on a -SNAPSHOT:"$'\n'"$hits"
  echo "ok   ${#staged[@]} staged POM/module files for $version, no -SNAPSHOT dependency"
}

wasm_ids() {
  local version="$1"
  local root="${MAVEN_LOCAL:-$HOME/.m2/repository}/org/meshtastic"
  local id
  for id in protobufs-wasm-js protobufs-wasm-wasi protobufs-serialization-wasm-js protobufs-serialization-wasm-wasi; do
    [ -f "$root/$id/$version/$id-$version.pom" ] ||
      die "$id is not staged for $version under $root: this Toolchain renames the wasm artifacts, and consumers resolve $id"
  done
  echo "ok   the wasm-js and wasm-wasi artifacts of both modules staged for $version"
}

[ $# -ge 2 ] || usage
cmd="$1"
shift
case "$cmd" in
  no-snapshots) no_snapshots "${1#v}" ;;
  wasm-ids) wasm_ids "${1#v}" ;;
  *) usage ;;
esac
