#!/usr/bin/env bash
# Says which version a build from this directory is. The number stands in VERSION. Only the
# commit with the tag of that number is that version; every other build is on the way to it and
# names its commit: 0.2.0-dev+1a2b3c4, with .changed when files differ from the commit.
set -euo pipefail
cd "$(dirname "$0")/.."

number=$(<VERSION)
commit=$(git rev-parse --short=7 HEAD 2>/dev/null) || { echo "$number-dev"; exit; }
changed=$(git status --porcelain 2>/dev/null)
if [ -z "$changed" ] && git tag --points-at HEAD | grep -qxF "v$number"; then
  echo "$number"
else
  echo "$number-dev+$commit${changed:+.changed}"
fi
