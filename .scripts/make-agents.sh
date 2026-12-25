#!/usr/bin/env bash
# Makes the ready-made agents of a release in agents/: a bundle and its fake tools for each example. It is free, because it
# takes the recorded answers of the LLM. An example without them is skipped.
# Usage: .scripts/make-agents.sh <answr>
set -euo pipefail
answr=$1

rm -rf agents
mkdir agents
# passed LOG: how many calls passed, in "44 of 44 passed".
passed() { grep -Eo '[0-9]+ of [0-9]+ passed' "$1" | cut -d ' ' -f 1; }
log=$(mktemp)
trap 'rm -f "$log"' EXIT
for dir in examples/*/; do
  dir=${dir%/}
  name=$(basename "$dir")
  if [ ! -d "$dir/recorded" ]; then
    echo "== $name: skipped, it has no recorded/"
    continue
  fi
  echo "== $name"
  "$answr" compile "$dir/agent.yaml" -o "agents/$name.answr" --tools "$dir/fake-tools.json" | tee "$log"
  compiled=$(passed "$log" || true)
  cp "$dir/fake-tools.json" "agents/$name-tools.json"
  # Its exit code is 1 when any call fails, and some may.
  "$answr" eval "agents/$name.answr" "$dir/agent.yaml" --tools "$dir/fake-tools.json" | tee "$log" || true
  evaluated=$(passed "$log" || true)
  if [ -z "$compiled" ] || [ -z "$evaluated" ] || [ "$evaluated" -lt "$compiled" ]; then
    echo "$name passed ${compiled:-no} calls when it was compiled, and ${evaluated:-none} now" >&2
    exit 1
  fi
done
