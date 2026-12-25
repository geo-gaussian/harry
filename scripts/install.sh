#!/bin/sh

# Install harry and the requested shorthand aliases into the destination.
set -eu

binary_path=${1:?source binary required}
destination=${2:?destination directory required}
binary_name=${3:?installed name required}
shift 3

install -m 755 "$binary_path" "$destination/$binary_name"
for alias in "$@"; do
  ln -sf "$destination/$binary_name" "$destination/$alias"
done
