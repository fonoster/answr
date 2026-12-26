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

# make <name> <folder of the graph>: the bundle of an example, once its scripted calls pass.
make() {
  cp "examples/$1/fake-tools.json" "agents/$1-tools.json"
  "$answr" retrain "$2" -o "agents/$1.answr"
  "$answr" eval "agents/$1.answr" "examples/$1/agent.yaml" --tools "agents/$1-tools.json"
}

for dir in examples/*/; do
  name=$(basename "$dir")
  if [ ! -e "$dir/graph.json" ]; then
    echo "== $name: skipped, it has no graph.json"
    continue
  fi
  echo "== $name"
  if [ "$name" = dental ]; then
    make dental examples/dental/by-hand # written by hand, and less eager than what compile writes today
  else
    make "$name" "${dir%/}"
  fi
done

echo "== dental, with its recordings" # last, because it takes so long
rm -rf .kokoro/dental
go run ./internal/kokoro examples/dental/by-hand .kokoro/dental .kokoro
make dental .kokoro/dental
