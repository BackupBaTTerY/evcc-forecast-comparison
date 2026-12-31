#!/usr/bin/env bash
# Decides whether a reading is due now.
#
#   slot.sh HHMM [HHMM of a reading already taken today]...
#
# Prints the name of the slot that is open and still empty, or nothing.
# All times are UTC.
#
# GitHub starts scheduled runs late, at times by hours, and drops some. The
# snapshot workflow is therefore triggered every 15 minutes, and a run reads
# the providers only if it starts inside a slot that has no reading yet.
# One reading per slot, all providers in the same run.
set -euo pipefail

# name, from, until. The first run that starts inside the window takes the reading.
slots=(
  "early 0430 0700"     # fallback for the scored reading
  "scored 0830 0940"    # the last reading before 10:00 UTC is the one that is scored
  "reference 1500 2330" # brings the published prices of the next day
)

if [[ ! ${1:-} =~ ^[0-9]{4}$ ]]; then
  echo "usage: slot.sh HHMM [HHMM]..." >&2
  exit 2
fi
now=$((10#$1))
shift

for s in "${slots[@]}"; do
  read -r name from until <<<"$s"
  if ((now < 10#$from || now >= 10#$until)); then
    continue
  fi
  for t in "$@"; do
    if [[ $t =~ ^[0-9]{4}$ ]] && ((10#$t >= 10#$from && 10#$t < 10#$until)); then
      exit 0
    fi
  done
  echo "$name"
  exit 0
done
