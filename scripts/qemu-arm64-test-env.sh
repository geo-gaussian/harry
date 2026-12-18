#!/bin/sh

# Manage a reproducible FreeBSD 14.5 arm64 QEMU guest through Vagrant.
#
# Usage:
#   scripts/qemu-arm64-test-env.sh box [--force]
#   scripts/qemu-arm64-test-env.sh up
#   scripts/qemu-arm64-test-env.sh provision
#   scripts/qemu-arm64-test-env.sh ssh [command...]
#   scripts/qemu-arm64-test-env.sh status
#   scripts/qemu-arm64-test-env.sh halt
#   scripts/qemu-arm64-test-env.sh destroy
#   scripts/qemu-arm64-test-env.sh reset
#
# `box` downloads the pinned official FreeBSD 14.5 arm64 BASIC-CLOUDINIT image,
# verifies its SHA256 checksums, builds a reusable Vagrant box from it and
# records the provenance. `up` boots a disposable VM from that box and runs the
# guest provisioning (root filesystem growth, sudo, rsync and guest NIC
# detection), writing a test-host configuration for the detected NIC.
#
# Environment:
#   HP_QEMU_WORKDIR        work directory (default ~/.harry-potter/qemu-arm64)
#   HP_QEMU_BOX            Vagrant box name (default freebsd-14.5-arm64)
#   HP_QEMU_DISK_SIZE      primary disk size (default 20GB)
#   HP_QEMU_SSH_PORT       forwarded SSH port (default 50023)
#   HP_QEMU_MEMORY         guest memory (default 4G)
#   HP_QEMU_SMP            guest vCPUs (default 2)
#   HP_QEMU_IMAGE_URL      pinned image URL override; checksum still required
#   HP_QEMU_BOX_SSH_PORT   SSH port used while building the box (default 50024)
#   HP_QEMU_ARCH           QEMU guest architecture override (Windows: aarch64)
#   HP_QEMU_MACHINE        QEMU machine/accelerator override (Windows: virt,highmem=on,accel=whpx)
#   HP_QEMU_CPU            QEMU CPU override (Windows: host)
#   HP_QEMU_BIN            qemu-system-aarch64 executable path override
#   HP_QEMU_DIR            QEMU firmware directory override
#   HP_QEMU_NO_DAEMONIZE   set to 1 for Windows QEMU (no daemonize or Unix sockets)
#   HP_QEMU_CONTROL_PORT   Windows QEMU monitor TCP port (default 50025)
#   HP_QEMU_DEBUG_PORT     Windows QEMU serial TCP port (default 50026)
#
# Supported host matrix: Apple Silicon arm64 with QEMU HVF and Windows arm64
# with QEMU WHPX via Git Bash/MSYS2 are verified arm64 exit fallbacks when a
# native arm64/Graviton host is unavailable; Linux and FreeBSD remain unverified.

set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo_root=$(CDPATH= cd -- "$script_dir/.." && pwd)
workdir=${HP_QEMU_WORKDIR:-${HOME:-/root}/.harry-potter/qemu-arm64}
box_name=${HP_QEMU_BOX:-freebsd-14.5-arm64}
disk_size=${HP_QEMU_DISK_SIZE:-20GB}
ssh_port=${HP_QEMU_SSH_PORT:-50023}
memory=${HP_QEMU_MEMORY:-4G}
smp=${HP_QEMU_SMP:-2}
box_ssh_port=${HP_QEMU_BOX_SSH_PORT:-50024}

case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) is_windows=1 ;;
  *) is_windows=0 ;;
esac

native_path() {
  if [ "$is_windows" -eq 1 ] && command -v cygpath >/dev/null 2>&1; then
    cygpath -m "$1"
  else
    printf '%s\n' "$1"
  fi
}

if [ "$is_windows" -eq 1 ] && command -v cygpath >/dev/null 2>&1; then
  case "$workdir" in
    [A-Za-z]:[\\/]*) workdir=$(cygpath -u "$workdir") ;;
  esac
fi

HP_QEMU_ARCH=${HP_QEMU_ARCH:-}
HP_QEMU_MACHINE=${HP_QEMU_MACHINE:-}
HP_QEMU_CPU=${HP_QEMU_CPU:-}
HP_QEMU_BIN=${HP_QEMU_BIN:-}
HP_QEMU_DIR=${HP_QEMU_DIR:-}
HP_QEMU_NO_DAEMONIZE=${HP_QEMU_NO_DAEMONIZE:-}
HP_QEMU_CONTROL_PORT=${HP_QEMU_CONTROL_PORT:-}
HP_QEMU_DEBUG_PORT=${HP_QEMU_DEBUG_PORT:-}
if [ "$is_windows" -eq 1 ]; then
  [ -n "$HP_QEMU_ARCH" ] || HP_QEMU_ARCH=aarch64
  [ -n "$HP_QEMU_MACHINE" ] || HP_QEMU_MACHINE=virt,highmem=on,accel=whpx
  [ -n "$HP_QEMU_CPU" ] || HP_QEMU_CPU=host
  [ -n "$HP_QEMU_NO_DAEMONIZE" ] || HP_QEMU_NO_DAEMONIZE=1
  [ -n "$HP_QEMU_CONTROL_PORT" ] || HP_QEMU_CONTROL_PORT=50025
  [ -n "$HP_QEMU_DEBUG_PORT" ] || HP_QEMU_DEBUG_PORT=50026
  for candidate_name in qemu-system-aarch64 qemu-system-aarch64.exe; do
    [ -n "$HP_QEMU_BIN" ] && break
    candidate=$(command -v "$candidate_name" 2>/dev/null || true)
    if [ -n "$candidate" ] && [ -f "$candidate" ]; then
      HP_QEMU_BIN=$candidate
    elif [ -n "$candidate" ] && [ -f "$candidate.exe" ]; then
      HP_QEMU_BIN="$candidate.exe"
    fi
  done
fi
[ -z "$HP_QEMU_BIN" ] || HP_QEMU_BIN=$(native_path "$HP_QEMU_BIN")
if [ -n "$HP_QEMU_DIR" ]; then
  HP_QEMU_DIR=$(native_path "$HP_QEMU_DIR")
elif [ "$is_windows" -eq 1 ]; then
  qemu_img=$(command -v qemu-img 2>/dev/null || true)
  if [ -n "$qemu_img" ]; then
    qemu_root=$(dirname -- "$qemu_img")
    for candidate in "$qemu_root/share/qemu" "$qemu_root/share" "$qemu_root"; do
      if [ -f "$candidate/edk2-aarch64-code.fd" ] &&
        [ -f "$candidate/edk2-arm-vars.fd" ]; then
        HP_QEMU_DIR=$(native_path "$candidate")
        break
      fi
    done
  fi
fi
export HP_QEMU_ARCH HP_QEMU_MACHINE HP_QEMU_CPU HP_QEMU_BIN HP_QEMU_DIR HP_QEMU_NO_DAEMONIZE HP_QEMU_CONTROL_PORT HP_QEMU_DEBUG_PORT

release=14.5-RELEASE
image_name=FreeBSD-14.5-RELEASE-arm64-aarch64-BASIC-CLOUDINIT-ufs.qcow2.xz
image_url=${HP_QEMU_IMAGE_URL:-https://download.freebsd.org/releases/VM-IMAGES/$release/aarch64/Latest/$image_name}
image_sha256=8c0309f7aaa69674c3e657eb4d4642d5eef816094aea3c7c0b0b505a7049f0ca
base_file=${image_name%.xz}
base_sha256=a632f2d9c3648a12cbc9ab93292a387b1ad11e3078cec75b003bc92884f3c7b3

box_archive="$workdir/$box_name.box"
provenance="$workdir/provenance.txt"
project="$workdir/project"
seed_iso="$workdir/seed.iso"

die() {
  printf 'qemu-arm64: %s\n' "$*" >&2
  exit 1
}

say() {
  printf 'qemu-arm64: %s\n' "$*"
}

need() {
  command -v "$1" >/dev/null 2>&1 || die "$1 is required"
}

sha256_file() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v sha256 >/dev/null 2>&1; then
    sha256 -q "$1"
  else
    die "shasum, sha256sum or sha256 is required"
  fi
}

require_qemu_host() {
  [ "$is_windows" -eq 1 ] || return 0
  [ -n "$HP_QEMU_BIN" ] ||
    die "qemu-system-aarch64.exe was not found; add QEMU to PATH or set HP_QEMU_BIN"
  [ -n "$HP_QEMU_DIR" ] ||
    die "QEMU firmware directory was not found; set HP_QEMU_DIR to the directory containing edk2-aarch64-code.fd and edk2-arm-vars.fd"
}

box_installed() {
  vagrant box list 2>/dev/null |
    awk -v name="$box_name" '$1 == name { found = 1 } END { exit !found }'
}

require_vagrant_project() {
  [ -d "$project/.vagrant" ] ||
    die "no VM project at $project; run '$(basename "$0") up' first"
}

box_fetch_image() {
  mkdir -p "$workdir"
  base_image="$workdir/$base_file"
  image_archive="$workdir/$image_name"
  if [ -f "$base_image" ]; then
    actual=$(sha256_file "$base_image")
    [ "$actual" = "$base_sha256" ] ||
      die "cached base image checksum mismatch for $base_image; remove it and retry"
    say "using cached base image $base_image"
    return 0
  fi
  need curl
  need xz
  if [ ! -f "$image_archive" ]; then
    part="$image_archive.part"
    rm -f "$part"
    say "downloading $image_url"
    curl -fL --retry 3 --connect-timeout 30 -o "$part" "$image_url"
    mv "$part" "$image_archive"
  fi
  actual=$(sha256_file "$image_archive")
  [ "$actual" = "$image_sha256" ] ||
    die "image checksum mismatch for $image_archive; remove it and retry"
  say "extracting $image_name"
  xz -d -c "$image_archive" >"$base_image.tmp"
  mv "$base_image.tmp" "$base_image"
  actual=$(sha256_file "$base_image")
  [ "$actual" = "$base_sha256" ] ||
    die "base image checksum mismatch after extraction; remove $base_image and retry"
}

make_seed_iso() {
  if [ -f "$seed_iso" ]; then
    return 0
  fi
  source_dir="$script_dir/qemu-arm64/cidata"
  raw="$workdir/seed.iso.tmp.$$.iso"
  source_path=$(native_path "$source_dir")
  raw_path=$(native_path "$raw")
  rm -f "$raw"
  if command -v hdiutil >/dev/null 2>&1; then
    hdiutil makehybrid -o "$raw_path" -hfs -joliet -iso -default-volume-name cidata "$source_path" >/dev/null
  elif command -v genisoimage >/dev/null 2>&1; then
    genisoimage -quiet -output "$raw_path" -volid cidata -joliet -rock "$source_path"
  elif command -v mkisofs >/dev/null 2>&1; then
    mkisofs -quiet -output "$raw_path" -volid cidata -joliet -rock "$source_path"
  elif command -v xorriso >/dev/null 2>&1; then
    # MSYS2 xorriso expects POSIX paths, not cygpath -m paths.
    xorriso -as mkisofs -output "$raw" -volid cidata -joliet -rock "$source_dir" >/dev/null
  else
    die "an ISO image tool (hdiutil, genisoimage, mkisofs or xorriso) is required"
  fi
  mv "$raw" "$seed_iso"
}

box_build() {
  force=0
  [ "${1:-}" = "--force" ] && force=1
  if box_installed && [ "$force" -ne 1 ]; then
    say "box $box_name is already installed; pass --force to rebuild it"
    return 0
  fi
  need vagrant
  need qemu-img
  need tar
  require_qemu_host
  box_fetch_image
  make_seed_iso

  build_dir="$workdir/box-build"
  placeholder_dir="$build_dir/placeholder"
  placeholder_box="hp-qemu-placeholder-$$"
  placeholder_added=0
  rm -rf "$build_dir"
  mkdir -p "$placeholder_dir"
  qemu-img create -f qcow2 "$(native_path "$placeholder_dir/box.img")" 64M >/dev/null
  cp "$script_dir/qemu-arm64/placeholder/metadata.json" "$placeholder_dir/metadata.json"
  cp "$script_dir/qemu-arm64/placeholder/Vagrantfile" "$placeholder_dir/Vagrantfile"
  tar -czf "$build_dir/placeholder.box" -C "$placeholder_dir" .
  cp "$script_dir/qemu-arm64/box-Vagrantfile" "$build_dir/Vagrantfile"

  cleanup_box_build() {
    if [ -d "$build_dir/.vagrant" ]; then
      (cd "$build_dir" && vagrant destroy -f >/dev/null 2>&1 || true)
    fi
    if [ "$placeholder_added" -eq 1 ]; then
      vagrant box remove --force --provider libvirt "$placeholder_box" >/dev/null 2>&1 || true
    fi
    rm -rf "$build_dir"
  }
  trap cleanup_box_build EXIT INT TERM

  say "adding temporary placeholder box"
  vagrant box add --name "$placeholder_box" "$(native_path "$build_dir/placeholder.box")" >/dev/null
  placeholder_added=1
  export HP_QEMU_PLACEHOLDER_BOX="$placeholder_box"
  export HP_QEMU_BASE_IMAGE="$(native_path "$workdir/$base_file")"
  export HP_QEMU_SEED_ISO="$(native_path "$seed_iso")"
  export HP_QEMU_BOX_SSH_PORT="$box_ssh_port"

  say "booting base image to create the reusable Vagrant box"
  (cd "$build_dir" && vagrant up --provider qemu)
  say "packaging $box_name"
  (cd "$build_dir" && vagrant package --output "$(native_path "$box_archive")")
  (cd "$build_dir" && vagrant destroy -f >/dev/null 2>&1 || true)
  say "installing Vagrant box $box_name"
  vagrant box add --force --name "$box_name" "$(native_path "$box_archive")" >/dev/null

  box_sha=$(sha256_file "$box_archive")
  box_size=$(wc -c <"$box_archive" | tr -d ' ')
  host_line=$(uname -srm)
  if [ "$is_windows" -eq 1 ]; then
    windows_arch=$(reg query 'HKLM\SYSTEM\CurrentControlSet\Control\Session Manager\Environment' //v PROCESSOR_ARCHITECTURE 2>/dev/null | awk '$1 == "PROCESSOR_ARCHITECTURE" { print $NF; exit }')
    host_line="$host_line windows_arch=${windows_arch:-${PROCESSOR_ARCHITEW6432:-${PROCESSOR_ARCHITECTURE:-unknown}}}"
  fi
  {
    printf 'created_utc: %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    printf 'name: %s\n' "$box_name"
    printf 'release: %s\n' "$release"
    printf 'source_url: %s\n' "$image_url"
    printf 'source_archive: %s\n' "$image_name"
    printf 'source_archive_sha256: %s\n' "$image_sha256"
    printf 'base_image: %s\n' "$base_file"
    printf 'base_image_sha256: %s\n' "$base_sha256"
    printf 'box_archive: %s\n' "$box_archive"
    printf 'box_size_bytes: %s\n' "$box_size"
    printf 'box_sha256: %s\n' "$box_sha"
    printf 'host: %s\n' "$host_line"
    printf 'qemu: arch=%s machine=%s cpu=%s no_daemonize=%s\n' \
      "${HP_QEMU_ARCH:-auto}" "${HP_QEMU_MACHINE:-auto}" \
      "${HP_QEMU_CPU:-auto}" "${HP_QEMU_NO_DAEMONIZE:-0}"
  } >"$provenance"
  say "wrote provenance to $provenance"
  cleanup_box_build
  trap - EXIT INT TERM
  say "box $box_name is ready"
}

guest_provision() {
  require_vagrant_project
  say "uploading guest provisioning script"
  (cd "$project" && project_vagrant ssh -c 'cat > /home/vagrant/hp-guest-provision.sh') \
    <"$script_dir/qemu-arm64/guest-provision.sh"
  say "running guest provisioning as root"
  (cd "$project" && project_vagrant ssh -c 'su -m root -c "sh /home/vagrant/hp-guest-provision.sh"')
  (cd "$project" && project_vagrant ssh -c 'sudo -n id')
  guest_env=$(cd "$project" && project_vagrant ssh -c 'cat /home/vagrant/hp-guest.env')
  guest_nic=$(printf '%s\n' "$guest_env" | sed -n 's/^external_interface=//p' | head -n 1)
  [ -n "$guest_nic" ] || die "could not determine the guest network interface"
  config="$workdir/test-host.yaml"
  sed "s/^[[:space:]]*external_interface:.*/  external_interface: $guest_nic/" \
    "$repo_root/docs/test-host-config.yaml" >"$config.tmp"
  chmod 600 "$config.tmp"
  mv "$config.tmp" "$config"
  (cd "$project" && project_vagrant ssh -c 'cat > /home/vagrant/test-host.yaml') <"$config"
  (cd "$project" && project_vagrant ssh -c 'chmod 600 /home/vagrant/test-host.yaml')
  say "guest NIC: $guest_nic"
  say "host configuration: $config"
}

project_vagrant() {
  HP_QEMU_BOX="$box_name" \
    HP_QEMU_DISK_SIZE="$disk_size" \
    HP_QEMU_SSH_PORT="$ssh_port" \
    HP_QEMU_MEMORY="$memory" \
    HP_QEMU_SMP="$smp" \
    vagrant "$@"
}

up_vm() {
  need vagrant
  require_qemu_host
  box_installed || die "box $box_name is not installed; run '$(basename "$0") box' first"
  mkdir -p "$project"
  cp "$script_dir/qemu-arm64/Vagrantfile" "$project/Vagrantfile"
  say "booting $box_name"
  (cd "$project" && project_vagrant up --provider qemu)
  guest_provision
}

usage() {
  cat >&2 <<'EOF'
usage: scripts/qemu-arm64-test-env.sh box [--force]|up|provision|ssh [command...]|status|halt|destroy|reset
EOF
  exit 2
}

action=${1:-}
[ -n "$action" ] || usage
[ "$#" -eq 0 ] || shift
case "$action" in
  box)
    box_build "$@"
    ;;
  up)
    up_vm
    ;;
  provision)
    guest_provision
    ;;
  ssh)
    require_vagrant_project
    if [ "$#" -gt 0 ]; then
      (cd "$project" && project_vagrant ssh -c "$*")
    else
      (cd "$project" && project_vagrant ssh)
    fi
    ;;
  status)
    require_vagrant_project
    (cd "$project" && project_vagrant status)
    ;;
  halt)
    require_vagrant_project
    (cd "$project" && project_vagrant halt)
    ;;
  destroy)
    require_vagrant_project
    (cd "$project" && project_vagrant destroy -f)
    ;;
  reset)
    require_vagrant_project
    (cd "$project" && project_vagrant destroy -f)
    up_vm
    ;;
  *)
    usage
    ;;
esac
