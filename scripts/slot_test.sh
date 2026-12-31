#!/usr/bin/env bash
# Tests for slot.sh. Run from the repository root: bash scripts/slot_test.sh
set -euo pipefail

slot="$(dirname "$0")/slot.sh"
failed=0

# check "expected slot" now [readings taken today]...
check() {
  local want=$1
  shift
  local got
  got=$(bash "$slot" "$@")
  if [[ $got != "$want" ]]; then
    echo "FAIL slot.sh $*: got '$got', want '$want'"
    failed=1
  fi
}

# outside every window
check "" 0000
check "" 0429
check "" 0700
check "" 0829
check "" 0940
check "" 1459
check "" 2330
check "" 2359

# inside a window that has no reading yet
check early 0430
check early 0659
check scored 0830
check scored 0939
check reference 1500
check reference 2329

# a reading of another slot does not close this one
check scored 0837 0522
check reference 1507 0522 0837
check early 0500 0001

# the slot already has its reading
check "" 0552 0437
check "" 0922 0522 0837
check "" 0922 0830
check "" 2107 0522 0837 1507

# a reading just after the window does not count for it, a manual one inside does
check scored 0922 0522 0941
check "" 0937 0915

# names that are no reading are ignored
check scored 0900 README.md 12345 abc

# a missing time is an error
if bash "$slot" 2>/dev/null; then
  echo "FAIL slot.sh without a time must fail"
  failed=1
fi

if ((failed)); then
  exit 1
fi
echo "slot.sh ok"
