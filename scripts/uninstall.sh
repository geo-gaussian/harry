#!/bin/sh

# Remove harry and its installed shorthand aliases from the destination.
set -eu

destination=${1:?destination directory required}
binary_name=${2:?installed name required}
shift 2

rm -f "$destination/$binary_name"
for alias in "$@"; do
  rm -f "$destination/$alias"
done
