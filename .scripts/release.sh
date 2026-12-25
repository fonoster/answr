#!/usr/bin/env bash
# Builds the archive of a release for this machine, in dist/. The ready-made agents have to be in agents/.
# Usage: .scripts/release.sh <version> <os>-<arch>
set -euo pipefail
version=$1
name=answr-$2
root=dist/$name

rm -rf "$root"
mkdir -p "$root"
go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$root/" ./cmd/answr ./cmd/answr-fake
cp LICENSE examples/playground{,-live}.py examples/my-agent{.yaml,-tools.json} "$root/"
cp -R agents "$root/agents"

# The licenses of what is compiled in: Go itself, and each module.
{
  printf '%s\n\n' '==== Go, https://go.dev'
  cat "$(go env GOROOT)/LICENSE"
  go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/... | sort -u |
    while read -r module version dir; do
      for file in "$dir"/LICENSE* "$dir"/NOTICE*; do
        [ -e "$file" ] || continue
        printf '\n==== %s %s, %s\n\n' "$module" "$version" "$(basename "$file")"
        cat "$file"
      done
      [ -n "$(ls "$dir" | grep '^LICENSE')" ] || { echo "$module has no license" >&2; exit 1; }
    done
} > "$root/THIRD_PARTY_LICENSES.txt"

cd dist
case $2 in
  windows-*) 7z a -bso0 "$name.zip" "$name" ;;
  *) tar -czf "$name.tar.gz" "$name" ;;
esac
rm -rf "$name"
