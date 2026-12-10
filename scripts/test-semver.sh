#!/usr/bin/env bash
# Fixture tests for scripts/semver-bump.sh. Run: bash scripts/test-semver.sh
set -euo pipefail

bump="$(dirname "$0")/semver-bump.sh"
failures=0

check() {
  local name=$1 want=$2 got
  got=$(bash "$bump")
  if [ "$got" = "$want" ]; then
    echo "ok   $name: $got"
  else
    echo "FAIL $name: want $want, got $got"
    failures=$((failures + 1))
  fi
}

check "squash body with feat" minor <<'MSG'
SF-146: release workflow pushes the image (#33)

* feat(release): push the image under the release tag
* fix(ci): run on Go 1.26.12
* docs: explain registry variables
MSG

check "squash body with feat!" major <<'MSG'
SF-150: new config format (#40)

* feat(config)!: rename HTTP_* settings
* chore: tidy
MSG

check "squash body with a fix only" patch <<'MSG'
SF-151: handle empty body (#41)

* fix(http): return 400 on empty body
MSG

check "BREAKING CHANGE footer" major <<'MSG'
SF-152: drop v0 API (#42)

* refactor(api): remove v0 handlers

BREAKING CHANGE: /v0 routes are gone
MSG

check "plain conventional subject (non-squash)" minor <<'MSG'
feat: add websocket module
MSG

check "PR title alone is a patch" patch <<'MSG'
SF-153: Feature flags for oracle (#43)
MSG

check "feat mentioned mid-line is not a feature" patch <<'MSG'
SF-154: docs (#44)

* docs: say that feat: commits bump the minor version
MSG

check "no commits" patch < /dev/null

if [ "$failures" -gt 0 ]; then
  echo "$failures semver test(s) failed"
  exit 1
fi
echo "all semver tests passed"
