#!/bin/bash
# Prints the version to release next, based on the VERSION currently in the
# Makefile. main always carries the version that is being built, so an alpha line
# in progress is what a stable release promotes.
#
#   alpha        the next alpha of the patch line main is on
#   stable-patch promote the alpha line in progress, or the next patch
#   stable-minor the next minor

set -euo pipefail

PKG="marin3r"
mode="${1:-}"

current="$(make -s print-VERSION)"
base="${current%%-alpha.*}"

bump_patch() { awk -F. -v OFS=. '{print $1, $2, $3+1}' <<<"$1"; }

# Already published: a git tag, or a rendered CSV committed by an earlier run.
# Unmerged branches are not consulted: the release workflow supersedes them, so a
# stale branch can never make the counter skip.
exists() {
  local v="$1"
  [ -f "catalog/${PKG}/objects/${PKG}.v${v}.clusterserviceversion.yaml" ] && return 0
  git rev-parse -q --verify "refs/tags/v${v}" >/dev/null && return 0
  return 1
}

if [ "$base" != "$current" ]; then
  # main is on an unreleased alpha line, already N alphas deep
  line="$base"
  counter="${current##*-alpha.}"
else
  line="$(bump_patch "$base")"
  counter=0
fi

case "$mode" in
  alpha)
    # The line could have been released while alphas were in flight.
    if git rev-parse -q --verify "refs/tags/v${line}" >/dev/null; then
      line="$(bump_patch "$line")"
      counter=0
    fi
    n=$((counter + 1))
    while exists "${line}-alpha.${n}"; do
      n=$((n + 1))
    done
    echo "${line}-alpha.${n}"
    ;;
  stable-patch)
    echo "${line}"
    ;;
  stable-minor)
    awk -F. -v OFS=. '{print $1, $2+1, 0}' <<<"$line"
    ;;
  *)
    echo "usage: $0 <alpha|stable-patch|stable-minor>" >&2
    exit 64
    ;;
esac
