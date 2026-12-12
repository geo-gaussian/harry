#!/bin/sh

# Manage the isolated FreeBSD test environment.
#
# Run this only inside an isolated FreeBSD guest or on a dedicated test host,
# never on a production system. The script refuses a pool that does not start
# with "hp-test" and only touches the dedicated test anchor when asked.

set -eu

pool=${HP_TEST_POOL:-hp-test}
dataset=${HP_TEST_DATASET:-$pool/azkaban}
image=${HP_TEST_IMAGE:-/tmp/harry-potter-test.img}
image_size=${HP_TEST_DISK_SIZE:-2g}
anchor=${HP_TEST_ANCHOR:-harry-potter/test}
state_file=${HP_TEST_STATE:-/var/run/harry-potter-test.env}

usage() {
  cat >&2 <<'EOF'
usage: scripts/test-env.sh setup|verify|status|teardown

Environment:
  HP_TEST_POOL         ZFS pool name (default hp-test; must start with hp-test)
  HP_TEST_DATASET      dataset root (default $HP_TEST_POOL/azkaban)
  HP_TEST_IMAGE        backing image (default /tmp/harry-potter-test.img)
  HP_TEST_DISK_SIZE    image size (default 2g)
  HP_TEST_MANAGE_PF    set to 1 to manage the harry-potter/test pf anchor
  HP_TEST_ANCHOR       anchor name (default harry-potter/test)
  HP_TEST_STATE        state file (default /var/run/harry-potter-test.env)
EOF
  exit 2
}

die() {
  printf '%s\n' "$*" >&2
  exit 1
}

require_freebsd() {
  [ "$(uname -s)" = FreeBSD ] || die "this script runs only on FreeBSD"
}

require_root() {
  [ "$(id -u)" -eq 0 ] || die "this script must run as root"
}

require_test_names() {
  case "$pool" in
    hp-test | hp-test-*) ;;
    *) die "refusing pool '$pool': the name must start with hp-test" ;;
  esac
  case "$dataset" in
    "$pool" | "$pool"/*) ;;
    *) die "refusing dataset '$dataset': it must be inside pool '$pool'" ;;
  esac
  case "$anchor" in
    harry-potter/test | harry-potter/test/*) ;;
    *) die "refusing anchor '$anchor': it must start with harry-potter/test" ;;
  esac
}

report_version() {
  printf 'FreeBSD version: %s\n' \
    "$(freebsd-version -kru 2>/dev/null | tr '\n' ' ')"
  printf 'architecture: %s\n' "$(uname -m)"
}

created_md=
setup_complete=0

cleanup_setup() {
  if [ "$setup_complete" -eq 0 ]; then
    if [ "${HP_TEST_MANAGE_PF:-0}" = 1 ]; then
      anchor_teardown
    fi
    if zpool list -H -o name "$pool" >/dev/null 2>&1; then
      zpool destroy -f "$pool" 2>/dev/null || true
    fi
    if [ -n "$created_md" ]; then
      mdconfig -d -u "$created_md" 2>/dev/null || true
    fi
    rm -f "$image" "$state_file"
  fi
}

read_md() {
  [ -f "$state_file" ] || return 0
  sed -n 's/^md=//p' "$state_file" | head -n 1
}

write_state() {
  mkdir -p "$(dirname "$state_file")"
  printf 'md=%s\nimage=%s\npool=%s\n' "$1" "$image" "$pool" >"$state_file"
}

find_md_from_pool() {
  zpool status -P "$pool" 2>/dev/null |
    sed -n 's/.*\(\/dev\/md[0-9][0-9]*\).*/\1/p' |
    head -n 1
}

find_md_from_image() {
  for candidate in $(mdconfig -l -t vnode 2>/dev/null || true); do
    if mdconfig -lv -u "$candidate" 2>/dev/null | grep -F "$image" >/dev/null; then
      printf '%s\n' "$candidate"
      return 0
    fi
  done
  return 0
}

anchor_setup() {
  kldload pf 2>/dev/null || true
  pfctl -e 2>/dev/null || true
  pfctl -a "$anchor" -F rules 2>/dev/null || true
  printf 'pass in quick on lo0 all\n' | pfctl -a "$anchor" -f - >/dev/null
  printf 'anchor %s rules:\n' "$anchor"
  pfctl -a "$anchor" -sr
}

anchor_teardown() {
  pfctl -a "$anchor" -F rules 2>/dev/null || true
}

setup() {
  require_freebsd
  require_root
  require_test_names

  if zpool list -H -o name "$pool" >/dev/null 2>&1; then
    printf 'pool %s already exists\n' "$pool"
    if ! zfs list -H -o name "$dataset" >/dev/null 2>&1; then
      zfs create -p "$dataset"
    fi
    if [ "${HP_TEST_MANAGE_PF:-0}" = 1 ]; then
      anchor_setup
    fi
    verify
    return 0
  fi

  [ ! -e "$image" ] || die "image $image already exists; run teardown first"

  created_md=
  setup_complete=0
  trap cleanup_setup EXIT
  trap 'exit 1' INT TERM

  truncate -s "$image_size" "$image"
  created_md=$(mdconfig -a -t vnode -f "$image")
  write_state "$created_md"

  zpool create -f "$pool" "/dev/$created_md"
  zfs create -p "$dataset"

  if [ "${HP_TEST_MANAGE_PF:-0}" = 1 ]; then
    anchor_setup
  fi

  verify

  setup_complete=1
  trap - EXIT INT TERM
}

status() {
  require_freebsd
  require_root
  require_test_names

  printf 'pool:    %s\n' "$pool"
  printf 'dataset: %s\n' "$dataset"
  printf 'image:   %s\n' "$image"
  if [ "${HP_TEST_MANAGE_PF:-0}" = 1 ]; then
    printf 'anchor:  %s (managed)\n' "$anchor"
  else
    printf 'anchor:  %s (not managed)\n' "$anchor"
  fi

  zpool list "$pool" 2>/dev/null || printf 'pool %s is not present\n' "$pool"
  zfs list "$dataset" 2>/dev/null || printf 'dataset %s is not present\n' "$dataset"
  ls -l "$image" 2>/dev/null || printf 'image %s is not present\n' "$image"

  md=$(read_md)
  if [ -n "$md" ]; then
    mdconfig -lv -u "$md" 2>/dev/null || printf 'md device %s is not attached\n' "$md"
  fi

  pfctl -a "$anchor" -sr 2>/dev/null || true

  report_version
}

verify() {
  require_freebsd
  require_root
  require_test_names

  zpool list -H -o name "$pool" >/dev/null 2>&1 ||
    die "pool $pool is missing"
  zfs list -H -o name "$dataset" >/dev/null 2>&1 ||
    die "dataset $dataset is missing"

  md=$(read_md)
  [ -n "$md" ] || die "state file $state_file has no md device"
  [ -c "/dev/$md" ] || die "device /dev/$md is missing"
  [ -f "$image" ] || die "image $image is missing"

  if [ "${HP_TEST_MANAGE_PF:-0}" = 1 ]; then
    pfctl -a "$anchor" -sr >/dev/null 2>&1 ||
      die "anchor $anchor is not readable"
  fi

  printf 'test environment verified: pool=%s dataset=%s md=%s\n' \
    "$pool" "$dataset" "$md"

  report_version
}

teardown() {
  require_freebsd
  require_root
  require_test_names

  md=$(read_md)
  [ -n "$md" ] || md=$(find_md_from_pool)
  [ -n "$md" ] || md=$(find_md_from_image)

  if [ "${HP_TEST_MANAGE_PF:-0}" = 1 ]; then
    anchor_teardown
  fi

  if zpool list -H -o name "$pool" >/dev/null 2>&1; then
    zpool destroy -f "$pool"
  fi
  if [ -n "$md" ]; then
    mdconfig -d -u "$md" 2>/dev/null || true
  fi
  rm -f "$image" "$state_file"

  printf 'test environment removed: pool=%s image=%s\n' "$pool" "$image"
}

[ "$#" -eq 1 ] || usage

case "$1" in
  setup)
    setup
    ;;
  verify)
    verify
    ;;
  status)
    status
    ;;
  teardown)
    teardown
    ;;
  *)
    usage
    ;;
esac
