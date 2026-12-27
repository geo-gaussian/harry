#!/bin/sh

set -eu

# Project-authored YAML uses the .yaml extension. Managed Spec Kit assets,
# tool-required filenames such as Jekyll's docs/_config.yml, GitHub discussion
# forms under .github/DISCUSSION_TEMPLATE/, .github/dependabot.yml, and archived
# evidence keep the filenames their upstream tools or commit expect.
yaml_exceptions='^(\.specify/workflows/[^/]+/workflow\.yml|docs/_config\.yml|'
yaml_exceptions="${yaml_exceptions}"'\.github/DISCUSSION_TEMPLATE/[^/]+\.yml|\.github/dependabot\.yml)$'
violations=$(git ls-files --cached --others --exclude-standard '*.yml' |
  grep -v -E "$yaml_exceptions" || true)

if [ -n "$violations" ]; then
  printf 'Project-authored YAML must use the .yaml extension:\n%s\n' "$violations" >&2
  exit 1
fi
