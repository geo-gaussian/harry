#!/bin/sh
# cspell:ignore tailfail chatter mred mfail
mode=${1:-basic}
secret=${SECRET:-}
case "$mode" in
  basic)
    printf 'live-out-one\n'
    printf 'live-err-one\n' >&2
    sleep 1
    printf 'live-out-two\n'
    printf 'live-err-two\n' >&2
    ;;
  order)
    printf 'stream-out-one\n'
    sleep 1
    printf 'stream-err-one\n' >&2
    sleep 1
    printf 'stream-out-two\n'
    sleep 1
    printf 'stream-err-two\n' >&2
    ;;
  complex)
    part=${secret%??????}
    rest=${secret#"$part"}
    printf 'split-before-'
    printf '%s' "$part"
    sleep 1
    printf '%s\n' "$rest"
    printf 'secret-stderr-%s\n' "$secret" >&2
    printf 'ansi-\033[31mred\033[0m-bell-\007-end\rCRLF\r\n'
    printf 'binary-\377\376-nul-\000-end\n'
    awk 'BEGIN { printf "long-start-"; for (i = 0; i < 5000; i++) printf "x"; printf "\n" }'
    printf 'unterminated-tail'
    ;;
  failure)
    printf 'fail-stdout-one\n'
    printf 'fail-stderr-%s\007\n' "$secret" >&2
    printf '\033[31mfail-ansi-red\033[0m\r\n' >&2
    awk 'BEGIN { printf "fail-long-"; for (i = 0; i < 5000; i++) printf "y"; printf "\n" }' >&2
    exit 7
    ;;
  tail)
    i=1
    while [ "$i" -le 12 ]; do
      printf 'tail-line-%s\n' "$i"
      i=$((i + 1))
    done
    sleep 2
    ;;
  tailfail)
    printf 'tail-failure-detail-%s\n' "$secret" >&2
    sleep 1
    i=1
    while [ "$i" -le 10 ]; do
      printf 'tail-line-%s\n' "$i"
      i=$((i + 1))
    done
    exit 9
    ;;
  chatter)
    printf 'live-ready\n'
    i=0
    while [ "$i" -lt 60 ]; do
      sleep 1
      printf 'live-heartbeat-%s\n' "$i"
      i=$((i + 1))
    done
    ;;
  *)
    printf 'unknown-output-mode\n' >&2
    exit 2
    ;;
esac
