#!/usr/bin/env bash
# Prints the semver bump (major, minor or patch) for the commit messages read
# on stdin, e.g. `git log v1.2.3..HEAD --format=%B | scripts/semver-bump.sh`.
#
# Full messages are read, not only subjects: with squash merges the subject is
# the PR title (`SF-146: ...`) and the conventional commits are listed in the
# body, one per line, optionally prefixed with `* ` (GitHub's squash format).
#
#   major: a line `type!:` / `type(scope)!:` (lower-case type), or a footer
#          line starting `BREAKING CHANGE: ` / `BREAKING-CHANGE: `
#   minor: a line `feat:` / `feat(scope):` (also `feature`, any case)
#   patch: anything else, including those words mid-line in prose
set -euo pipefail

messages=$(cat)

if grep -Eq '^(\* )?[a-z]+(\([^)]*\))?!:' <<< "$messages" \
  || grep -Eq '^BREAKING[ -]CHANGE: ' <<< "$messages"; then
  echo major
elif grep -Eqi '^(\* )?feat(ure)?(\([^)]*\))?!?:' <<< "$messages"; then
  echo minor
else
  echo patch
fi
