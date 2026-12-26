#!/usr/bin/env bash
# What CI runs on a pull request, except Windows. Run it before you push. The model part downloads up to 349 MB, once.
# Usage: .scripts/check.sh [go|model]. Without an argument, both.
set -euo pipefail
cd "$(dirname "$0")/.."

check_go() {
  echo "== gofmt"
  unformatted=$(gofmt -l .)
  if [ -n "$unformatted" ]; then echo "$unformatted"; exit 1; fi
  echo "== go vet"
  go vet ./...
  echo "== Tests with the race detector"
  go test -race ./...
  echo "== More random conversations"
  ANSWR_TEST_SESSIONS=12000 go test -run TestRandomWritesAreAgreed ./core/
}

check_model() {
  export ANSWR_MODEL_TESTS=1
  echo "== Download the matching model"
  go run ./cmd/answr setup
  echo "== Tests of the matching model"
  go test -timeout 20m -v -run TestModel ./nlu/... ./cmd/... # the model is slow on some machines of GitHub
  echo "== Concurrent matching with the race detector"
  go test -race -v -run TestModelConcurrent ./nlu/
}

case ${1:-all} in
  go) check_go ;;
  model) check_model ;;
  all) check_go; check_model ;;
  *) echo "Usage: .scripts/check.sh [go|model]" >&2; exit 2 ;;
esac
