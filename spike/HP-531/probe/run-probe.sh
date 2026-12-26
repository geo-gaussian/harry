#!/bin/sh
# cspell:ignore harryop hp531probe
set -eu

probe=/home/vagrant/hp531probe-arm64
base=/tmp/hp531
socket="$base/run/helper.sock"
logdir="$base/logs"

rm -rf "$base"
mkdir -p "$base/root" "$base/run" "$logdir"
chmod 0755 "$base" "$base/run"
cp "$probe" "$base/probe"
chmod 0755 "$base/probe"

printf 'allowed-payload\n' > "$base/root/allowed.txt"
printf 'secret-payload\n' > "$base/secret.txt"
ln -s "$base/secret.txt" "$base/root/escape-abs"
ln -s ../secret.txt "$base/root/escape-rel"
ln -s allowed.txt "$base/root/inside-link"

pw groupadd -n harry -g 4500 2>/dev/null || true
pw useradd -n harryop -u 4501 -g 4500 -s /bin/sh -d "$base" 2>/dev/null || true
pw useradd -n harryintruder -u 4502 -g 4500 -s /bin/sh -d "$base" 2>/dev/null || true
id harryop > "$logdir/identities.txt"
id harryintruder >> "$logdir/identities.txt"
id nobody >> "$logdir/identities.txt"

"$base/probe" server -socket "$socket" -root "$base/root" -allow 0,4501 -socket-mode 0660 -socket-gid 4500 > "$logdir/server.log" 2>&1 &
server_pid=$!
for i in 1 2 3 4 5 6 7 8 9 10; do
  [ -S "$socket" ] && break
  sleep 1
done
ls -l "$socket" > "$logdir/socket-permissions.txt"

run_client() {
  label=$1
  shift
  printf '=== %s ===\n' "$label"
  set +e
  "$base/probe" client -socket "$socket" "$@"
  code=$?
  set -e
  printf 'exit=%s\n' "$code"
}

{
  run_client root-whoami -op whoami
  printf '=== harryop-whoami ===\n'
  set +e
  su -m harryop -c "'$base/probe' client -socket '$socket' -op whoami"
  printf 'exit=%s\n' "$?"
  printf '=== harryintruder-whoami ===\n'
  su -m harryintruder -c "'$base/probe' client -socket '$socket' -op whoami"
  printf 'exit=%s\n' "$?"
  printf '=== nobody-whoami ===\n'
  su -m nobody -c "'$base/probe' client -socket '$socket' -op whoami"
  printf 'exit=%s\n' "$?"
  printf '=== harryop-spoofed-uid ===\n'
  su -m harryop -c "'$base/probe' client -socket '$socket' -op whoami -claimed-uid 0"
  printf 'exit=%s\n' "$?"
  printf '=== harryop-read-allowed ===\n'
  su -m harryop -c "'$base/probe' client -socket '$socket' -op read -path allowed.txt"
  printf 'exit=%s\n' "$?"
  printf '=== harryop-read-traversal ===\n'
  su -m harryop -c "'$base/probe' client -socket '$socket' -op read -path ../secret.txt"
  printf 'exit=%s\n' "$?"
  printf '=== harryop-read-absolute ===\n'
  su -m harryop -c "'$base/probe' client -socket '$socket' -op read -path $base/secret.txt"
  printf 'exit=%s\n' "$?"
  printf '=== harryop-read-escape-abs ===\n'
  su -m harryop -c "'$base/probe' client -socket '$socket' -op read -path escape-abs"
  printf 'exit=%s\n' "$?"
  printf '=== harryop-read-escape-rel ===\n'
  su -m harryop -c "'$base/probe' client -socket '$socket' -op read -path escape-rel"
  printf 'exit=%s\n' "$?"
  printf '=== harryop-read-missing ===\n'
  su -m harryop -c "'$base/probe' client -socket '$socket' -op read -path missing.txt"
  printf 'exit=%s\n' "$?"
  printf '=== harryop-unknown-op ===\n'
  su -m harryop -c "'$base/probe' client -socket '$socket' -op host.exec"
  printf 'exit=%s\n' "$?"
  printf '=== harryop-malformed ===\n'
  su -m harryop -c "'$base/probe' client -socket '$socket' -malformed"
  printf 'exit=%s\n' "$?"
  printf '=== harryop-oversize ===\n'
  su -m harryop -c "'$base/probe' client -socket '$socket' -oversize"
  printf 'exit=%s\n' "$?"
  set -e

  kill "$server_pid" 2>/dev/null || true
  wait "$server_pid" 2>/dev/null || true
  sleep 1
  printf '=== helper-unavailable ===\n'
  su -m harryop -c "'$base/probe' client -socket '$socket' -op whoami"
  printf 'exit=%s\n' "$?"
} > "$logdir/client-transcript.log" 2>&1

echo 'probe complete'
