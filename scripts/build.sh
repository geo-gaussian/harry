#!/bin/sh

# Build harry from the current module into the requested output path.
set -eu

module=${1:?module path required}
output=${2:?output path required}

version=$(git describe --tags --always --dirty 2>/dev/null || echo dev)
commit=$(git rev-parse --short HEAD 2>/dev/null || echo none)
build_date=$(date -u '+%Y-%m-%dT%H:%M:%SZ')

ldflags="-X $module/command.Version=$version"
ldflags="$ldflags -X $module/command.Commit=$commit"
ldflags="$ldflags -X $module/command.BuildDate=$build_date"

mkdir -p "$(dirname "$output")"
go build -ldflags "$ldflags" -o "$output" .
