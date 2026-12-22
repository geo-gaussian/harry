#!/bin/sh

# Check that the Go code and tests compile for Windows without a Windows runner.
#
# Usage: scripts/quality-checks/windows-build.sh
#
# The runtime remains FreeBSD-only. This check keeps the code and test files
# buildable on a Windows development host; Windows contributors still run
# `go test ./...` natively on their machine.

set -eu

for arch in amd64 arm64; do
	GOOS=windows GOARCH="$arch" go build ./...
done

GOOS=windows GOARCH=amd64 go vet ./...
