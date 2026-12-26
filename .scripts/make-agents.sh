#!/usr/bin/env bash
# Makes the ready-made agents of a release in agents/: a bundle and its fake tools for each example. All the scripted calls of
# an agent have to pass. An example without a graph.json is skipped.
# Kokoro, on this computer, records all that the dental agent says. That needs uv, a model of 354 MB and the better part of an
# hour, once: it is all kept in .kokoro/. The recordings are never in git.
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
  if [ "$name" = dental ]; then
    rm -rf .kokoro/dental
    go run ./internal/kokoro "$dir/by-hand" .kokoro/dental .kokoro # written by hand, and less eager than what compile writes today
    "$answr" retrain .kokoro/dental -o "agents/$name.answr"
  else
    "$answr" retrain "$dir" -o "agents/$name.answr"
  fi
  cp "$dir/fake-tools.json" "agents/$name-tools.json"
  "$answr" eval "agents/$name.answr" "$dir/agent.yaml" --tools "agents/$name-tools.json"
done
