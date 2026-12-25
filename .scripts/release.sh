#!/usr/bin/env bash
# Builds the archives of a release for this machine, in dist/: answr with the ready-made agents, which have to be in agents/, and
# answr-fake.
# Usage: .scripts/release.sh <version> <os>-<arch>
set -euo pipefail
version=$1
platform=$2

# The licenses of what is compiled into a command: Go itself, and each module.
licenses() {
  printf '%s\n\n' '==== Go, https://go.dev'
  cat "$(go env GOROOT)/LICENSE"
  go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' "./cmd/$1" | sort -u |
    while read -r module version dir; do
      for file in "$dir"/LICENSE* "$dir"/NOTICE*; do
        [ -e "$file" ] || continue
        printf '\n==== %s %s, %s\n\n' "$module" "$version" "$(basename "$file")"
        cat "$file"
      done
      [ -n "$(ls "$dir" | grep '^LICENSE')" ] || { echo "$module has no license" >&2; exit 1; }
    done
}

for command in answr answr-fake; do
  name=$command-$platform
  root=dist/$name
  rm -rf "$root"
  mkdir -p "$root"
  go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$root/" "./cmd/$command"
  cp LICENSE "$root/"
  licenses "$command" > "$root/THIRD_PARTY_LICENSES.txt"
  if [ "$command" = answr ]; then cp -R agents "$root/agents"; fi
  case $platform in
    windows-*) (cd dist && 7z a -bso0 "$name.zip" "$name") ;;
    *) tar -czf "dist/$name.tar.gz" -C dist "$name" ;;
  esac
  rm -rf "$root"
done
