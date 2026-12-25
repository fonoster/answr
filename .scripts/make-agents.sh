#!/usr/bin/env bash
# Makes the ready-made agents of a release in agents/: a bundle and its fake tools for each example. All the scripted calls of
# an agent have to pass. An example without a graph.json is skipped.
# Usage: .scripts/make-agents.sh <answr>
set -euo pipefail
answr=$1

rm -rf agents
mkdir agents
for dir in examples/*/; do
  dir=${dir%/}
  name=$(basename "$dir")
  if [ ! -e "$dir/graph.json" ]; then
    echo "== $name: skipped, it has no graph.json"
    continue
  fi
  echo "== $name"
  "$answr" retrain "$dir" -o "agents/$name.answr"
  cp "$dir/fake-tools.json" "agents/$name-tools.json"
  "$answr" eval "agents/$name.answr" "$dir/agent.yaml" --tools "agents/$name-tools.json"
done
