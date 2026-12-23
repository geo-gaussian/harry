#!/bin/sh

# Record bounded runner diagnostics for E2E attempts. The values identify
# acceleration and capacity limits without logging hostnames, addresses or
# other sensitive host details.
#
# Usage: scripts/e2e-runner-diagnostics.sh [OUTPUT_FILE]

set -eu

output=${1:-}

emit() {
  value=$(printf '%s' "${2:-}" | tr '\r\n\t' '   ' | tr -cd '[:print:]' |
    sed 's/^ *//; s/ *$//' | cut -c1-160)
  [ -n "$value" ] || value=unavailable
  printf '%s=%s\n' "$1" "$value"
}

cpu_model=
if [ -r /proc/cpuinfo ]; then
  cpu_model=$(awk -F: '/^model name/ {sub(/^[ \t]+/, "", $2); print $2; exit}' /proc/cpuinfo 2>/dev/null || true)
fi
if [ -z "$cpu_model" ]; then
  cpu_model=$(sysctl -n hw.model 2>/dev/null || true)
fi

cpu_count=
if command -v nproc >/dev/null 2>&1; then
  cpu_count=$(nproc 2>/dev/null || true)
fi
if [ -z "$cpu_count" ]; then
  cpu_count=$(getconf _NPROCESSORS_ONLN 2>/dev/null || true)
fi
if [ -z "$cpu_count" ]; then
  cpu_count=$(sysctl -n hw.ncpu 2>/dev/null || true)
fi

memory_bytes=
if [ -r /proc/meminfo ]; then
  memory_bytes=$(awk '/^MemTotal:/ {printf "%.0f", $2 * 1024; exit}' /proc/meminfo 2>/dev/null || true)
fi
if [ -z "$memory_bytes" ]; then
  memory_bytes=$(sysctl -n hw.physmem 2>/dev/null || true)
fi
if [ -z "$memory_bytes" ]; then
  memory_bytes=$(sysctl -n hw.memsize 2>/dev/null || true)
fi

if [ -e /dev/kvm ]; then
  if [ -r /dev/kvm ] && [ -w /dev/kvm ]; then
    kvm_device=present_read_write
  else
    kvm_device=present_unusable
  fi
else
  kvm_device=absent
fi

runner_hypervisor=
if command -v systemd-detect-virt >/dev/null 2>&1; then
  runner_hypervisor=$(systemd-detect-virt 2>/dev/null || true)
fi
if [ -z "$runner_hypervisor" ] && [ -r /proc/cpuinfo ]; then
  if grep -q hypervisor /proc/cpuinfo 2>/dev/null; then
    runner_hypervisor=virtualised
  else
    runner_hypervisor=bare_metal
  fi
fi

qemu_version=
for binary in qemu-system-x86_64 qemu-system-aarch64; do
  if command -v "$binary" >/dev/null 2>&1; then
    qemu_version=$("$binary" --version 2>/dev/null | head -n 1 || true)
    break
  fi
done

render() {
  emit runner_os "$(uname -s 2>/dev/null || true)"
  emit runner_arch "$(uname -m 2>/dev/null || true)"
  emit runner_cpu_model "$cpu_model"
  emit runner_cpu_count "$cpu_count"
  emit runner_memory_bytes "$memory_bytes"
  emit runner_kvm_device "$kvm_device"
  emit runner_hypervisor "$runner_hypervisor"
  emit runner_qemu_version "$qemu_version"
}

if [ -n "$output" ]; then
  mkdir -p "$(dirname -- "$output")"
  render >"$output"
  cat "$output"
else
  render
fi
