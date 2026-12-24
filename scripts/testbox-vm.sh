#!/usr/bin/env bash
#
# scripts/testbox-vm.sh, a throwaway TrueNAS VM for the acceptance tests.
#
#   ./scripts/testbox-vm.sh image 27.0.1 DIR  # install TrueNAS once, into DIR
#   ./scripts/testbox-vm.sh start DIR         # boot a copy of it, wait until ready
#   ./scripts/testbox-vm.sh stop DIR          # throw that copy away
#
# Needs Linux with KVM, qemu-system-x86_64, qemu-img, socat and Go, plus 8 GiB
# of free memory. The box listens on https://127.0.0.1:8443 only, has a mirrored
# pool named "test", and its API key is in DIR/api-key. `start` writes to
# overlays, so every run begins from the same freshly installed system. It adds
# two empty disks, with the serial numbers spare1 and spare2, a second network
# card, with the MAC address 52:54:00:00:00:02, that leads nowhere, and an
# emulated USB tablet.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DISKS=(boot data1 data2)
SPARE_DISKS=(spare1 spare2) # for tests that create a pool
SPARE_MAC=52:54:00:00:00:02 # for tests that change a network interface
VM_DIR="" # files of the VM being started, for on_failure

die() { echo "testbox-vm: $*" >&2; exit 1; }

# release VERSION: sets iso_url and iso_sha256 from TrueNAS's release metadata.
# A patch release needs no edit here: only fully supported stable lines are
# accepted. Unlike a hand-pinned hash this trusts the official HTTPS origin end
# to end, which is enough for a throwaway VM that holds no secret.
release() {
  local resolved
  local -a lines
  resolved=$(cd "${ROOT}" && go run ./cmd/testbox resolve "$1") ||
    die "cannot resolve TrueNAS version '$1'"
  mapfile -t lines <<<"${resolved}"
  [ "${#lines[@]}" -eq 2 ] || die "bad release metadata for TrueNAS '$1'"
  iso_url=${lines[0]}
  iso_sha256=${lines[1]}
  [[ "${iso_url}" =~ ^https://download\.sys\.truenas\.net/[A-Za-z0-9._/-]+\.iso$ ]] ||
    die "unexpected ISO URL for TrueNAS '$1'"
  [[ "${iso_sha256}" =~ ^[0-9a-f]{64}$ ]] ||
    die "bad SHA-256 for TrueNAS '$1'"
}

# boot VMDIR [ISO]: start the VM in the background with the disks in VMDIR. An
# empty boot disk makes the firmware fall through to the ISO, so one boot order
# serves both phases.
boot() {
  local dir=$1 iso=${2:-} disk index
  local args=(
    -machine "q35,accel=kvm" -cpu host -smp 4 -m 8192
    -display none -daemonize -pidfile "${dir}/qemu.pid"
    -serial "file:${dir}/serial.log" -monitor "unix:${dir}/monitor.sock,server=on,wait=off"
    -netdev "user,id=net0,hostfwd=tcp:127.0.0.1:8443-:443,hostfwd=tcp:127.0.0.1:8080-:8080"
    -device "virtio-net-pci,netdev=net0" -device "virtio-scsi-pci,id=scsi0"
  )
  for disk in "${DISKS[@]}" "${SPARE_DISKS[@]}"; do
    [ -e "${dir}/${disk}.qcow2" ] || continue
    index=""
    [ "${disk}" != boot ] || index=",bootindex=0"
    args+=(
      -drive "file=${dir}/${disk}.qcow2,if=none,id=${disk},format=qcow2,cache=unsafe,discard=unmap,detect-zeroes=unmap"
      -device "scsi-hd,bus=scsi0.0,drive=${disk},serial=${disk}${index}"
    )
  done
  if [ -n "${iso}" ]; then
    args+=(-drive "file=${iso},if=none,id=iso,media=cdrom,readonly=on" -device "scsi-cd,bus=scsi0.0,drive=iso,bootindex=1")
  else
    # Restricted, so its DHCP server offers no second default route.
    args+=(
      -netdev "user,id=net1,net=10.0.3.0/24,ipv6=off,restrict=on"
      -device "virtio-net-pci,netdev=net1,mac=${SPARE_MAC}"
      -device "qemu-xhci,id=usb" -device "usb-tablet,bus=usb.0" # for tests that pass a USB device on
    )
  fi
  qemu-system-x86_64 "${args[@]}"
}

# power_off VMDIR: ask the guest to shut down and wait for QEMU to exit.
power_off() {
  local dir=$1 pid
  pid=$(cat "${dir}/qemu.pid")
  echo system_powerdown | socat - "UNIX-CONNECT:${dir}/monitor.sock" >/dev/null
  for _ in $(seq 1 150); do
    kill -0 "${pid}" 2>/dev/null || return 0
    sleep 2
  done
  die "the VM did not shut down within 5 minutes"
}

# on_failure: show what the console said and stop the VM in VM_DIR.
on_failure() {
  echo "testbox-vm: failed, end of the console log:" >&2
  tail -c 4000 "${VM_DIR}/serial.log" >&2 || true
  [ ! -f "${VM_DIR}/qemu.pid" ] || kill "$(cat "${VM_DIR}/qemu.pid")" || true
}

# clean VMDIR: remove the files a VM leaves behind, by name, then the directory.
clean() {
  local name
  for name in "${DISKS[@]/%/.qcow2}" "${SPARE_DISKS[@]/%/.qcow2}" serial.log monitor.sock qemu.pid; do
    [ ! -e "$1/${name}" ] || rm "${1:?}/${name}"
  done
  rmdir "$1"
}

image() {
  local version=$1 dir=$2 vm=$2/build disk
  release "${version}"
  mkdir -p "${vm}"
  curl -fL --retry 3 --no-progress-meter -o "${vm}/truenas.iso" "${iso_url}"
  echo "${iso_sha256}  ${vm}/truenas.iso" | sha256sum -c -
  qemu-img create -q -f qcow2 "${vm}/boot.qcow2" 32G
  qemu-img create -q -f qcow2 "${vm}/data1.qcow2" 20G
  qemu-img create -q -f qcow2 "${vm}/data2.qcow2" 20G
  VM_DIR=${vm}
  trap on_failure EXIT
  boot "${vm}" "${vm}/truenas.iso"
  (cd "${ROOT}" && go run ./cmd/testbox -key-file "${dir}/api-key")
  power_off "${vm}"
  trap - EXIT
  # Freed before the copies are written: a hosted runner has little disk.
  rm "${vm:?}/truenas.iso"
  for disk in "${DISKS[@]}"; do
    qemu-img convert -c -O qcow2 "${vm}/${disk}.qcow2" "${dir}/${disk}.qcow2"
  done
  clean "${vm}"
  du -sh "${dir}"
}

start() {
  local dir=$1 vm=$1/run disk
  mkdir "${vm}" || die "a copy is already running, or was not stopped: ${vm}"
  for disk in "${DISKS[@]}"; do
    qemu-img create -q -f qcow2 -F qcow2 -b "${dir}/${disk}.qcow2" "${vm}/${disk}.qcow2"
  done
  for disk in "${SPARE_DISKS[@]}"; do
    qemu-img create -q -f qcow2 "${vm}/${disk}.qcow2" 20G
  done
  VM_DIR=${vm}
  trap on_failure EXIT
  boot "${vm}"
  (cd "${ROOT}" && go run ./cmd/testbox -wait -timeout 10m -key-file "${dir}/api-key")
  trap - EXIT
}

# stop: the overlays are thrown away, so pulling the plug loses nothing.
stop() {
  local vm=$1/run pid
  pid=$(cat "${vm}/qemu.pid")
  kill "${pid}"
  while kill -0 "${pid}" 2>/dev/null; do sleep 1; done
  clean "${vm}"
}

[ $# -ge 2 ] || die "usage: $0 image VERSION DIR | start DIR | stop DIR"
[ -w /dev/kvm ] || die "/dev/kvm is missing or not writable, and TrueNAS is unusably slow without it"
cmd=$1
shift
case "${cmd}" in
  image)
    [ $# -eq 2 ] || die "image wants VERSION DIR"
    mkdir -p "$2"
    image "$1" "$(cd "$2" && pwd)" ;;
  start) start "$(cd "$1" && pwd)" ;;
  stop) stop "$(cd "$1" && pwd)" ;;
  *) die "unknown command '${cmd}'" ;;
esac
