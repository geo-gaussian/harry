#!/bin/sh
# Run the harry CLI as the unprivileged phase-exit operator.
# The root phase-exit script invokes this wrapper with the normal CLI arguments.
set -eu
: "${HP_EXIT_OPERATOR:?}"
: "${HP_EXIT_OPERATOR_HOME:?}"
: "${HP_EXIT_REAL_CLI:?}"
if [ "$(id -u)" -ne 0 ]; then
  exec "$HP_EXIT_REAL_CLI" "$@"
fi
export HOME="$HP_EXIT_OPERATOR_HOME"
export USER="$HP_EXIT_OPERATOR"
export LOGNAME="$HP_EXIT_OPERATOR"
export PATH="${HP_EXIT_OPERATOR_PATH:-$HP_EXIT_OPERATOR_HOME:/bin:/sbin:/usr/bin:/usr/sbin:/usr/local/bin}"
exec /usr/bin/su -m "$HP_EXIT_OPERATOR" -c 'exec "$@"' phase-exit-operator "$HP_EXIT_REAL_CLI" "$@"
