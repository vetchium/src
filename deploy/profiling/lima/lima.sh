#!/usr/bin/env bash
# Starts or deletes the three profiling hosts as Lima VMs on a macOS control
# host. `make profiling` never calls this script; a control host on any other
# system brings its own hosts.
#
# Usage: lima.sh up | delete
# PROFILING_VM_CPUS, PROFILING_VM_MEMORY_GIB, and PROFILING_VM_DISK_GIB size
# each VM when it is created.
set -euo pipefail

HOSTS=(global sgp deu)
PREFIX=vetchium-profiling
TEMPLATE="$(cd "$(dirname "$0")" && pwd)/host.yaml"
CPUS=${PROFILING_VM_CPUS:-4}
MEMORY_GIB=${PROFILING_VM_MEMORY_GIB:-8}
DISK_GIB=${PROFILING_VM_DISK_GIB:-50}

if [ "$(uname -s)" != Darwin ]; then
	echo "lima.sh runs only on macOS; on other control hosts, give make profiling your own hosts" >&2
	exit 1
fi
if ! command -v limactl >/dev/null 2>&1; then
	echo "limactl not found; install Lima with 'brew install lima'" >&2
	exit 1
fi

# Prints the instance's status (Running, Stopped, ...), or nothing when the
# instance does not exist.
status() {
	limactl list --format '{{.Status}}' "$1" 2>/dev/null || true
}

# Starts or creates one instance. VZ sometimes puts a new VM into an error
# state at boot, which limactl notices only at its timeout; stop the VM and
# start it once more.
start_one() {
	local name=$1
	shift
	limactl start --tty=false --timeout=6m "$@" && return 0
	echo "retrying $name after a failed start"
	limactl stop --force "$name" || true
	limactl start --tty=false --timeout=6m "$name"
}

# The shared network needs socket_vmnet in a root-owned path and Lima's
# sudoers file; both need sudo once, so the script only checks them.
require_shared_network() {
	if [ ! -x /opt/socket_vmnet/bin/socket_vmnet ] || ! limactl sudoers --check >/dev/null 2>&1; then
		cat >&2 <<'MSG'
Lima's shared network is not set up. Run once:
  brew install socket_vmnet
  sudo install -d -o root -g wheel -m 755 /opt/socket_vmnet/bin
  sudo install -o root -g wheel -m 755 "$(brew --prefix)/opt/socket_vmnet/bin/socket_vmnet" /opt/socket_vmnet/bin/socket_vmnet
  limactl sudoers > /tmp/etc_sudoers.d_lima
  sudo install -o root -g wheel -m 444 /tmp/etc_sudoers.d_lima /private/etc/sudoers.d/lima
MSG
		exit 1
	fi
}

up() {
	local h name log pids=() logs=() failed=0
	require_shared_network
	for h in "${HOSTS[@]}"; do
		name="$PREFIX-$h"
		log="${TMPDIR:-/tmp}/$name.log"
		case "$(status "$name")" in
		Running)
			echo "==> $name is running"
			continue
			;;
		"")
			echo "==> create $name (${CPUS} CPUs, ${MEMORY_GIB} GiB, ${DISK_GIB} GiB disk); log: $log"
			start_one "$name" --name="$name" --cpus="$CPUS" \
				--memory="$MEMORY_GIB" --disk="$DISK_GIB" "$TEMPLATE" >"$log" 2>&1 &
			;;
		*)
			echo "==> start $name; log: $log"
			start_one "$name" "$name" >"$log" 2>&1 &
			;;
		esac
		pids+=("$!")
		logs+=("$log")
	done
	local i
	for i in "${!pids[@]}"; do
		if ! wait "${pids[$i]}"; then
			echo "limactl start failed; the last lines of ${logs[$i]}:" >&2
			tail -n 20 "${logs[$i]}" >&2
			failed=1
		fi
	done
	[ "$failed" = 0 ] || exit 1

	local user ip ips=()
	for h in "${HOSTS[@]}"; do
		name="$PREFIX-$h"
		user=$(limactl shell --workdir / "$name" id -un)
		ip=$(limactl shell --workdir / "$name" ip -4 -o addr show dev lima0 |
			awk '{ split($4, a, "/"); print a[1]; exit }')
		if [ -z "$ip" ]; then
			echo "$name has no IPv4 address on lima0" >&2
			exit 1
		fi
		# A deleted VM's address can come back with a new host key. The
		# targets run SSH in batch mode, so record the new key now.
		ssh-keygen -R "$ip" >/dev/null 2>&1 || true
		ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new "$user@$ip" true
		ips+=("$ip")
	done

	local user_arg=""
	[ "$user" = "$USER" ] || user_arg=" PROFILING_SSH_USER=$user"
	echo
	echo "The hosts are ready. Deploy with:"
	echo "  make profiling GLOBAL_IP=${ips[0]} SGP_IP=${ips[1]} DEU_IP=${ips[2]}$user_arg"
}

delete() {
	local h name
	for h in "${HOSTS[@]}"; do
		name="$PREFIX-$h"
		if [ -n "$(status "$name")" ]; then
			echo "==> delete $name"
			limactl delete --force "$name"
		fi
	done
}

case "${1:-}" in
up) up ;;
delete) delete ;;
*)
	echo "usage: lima.sh up | delete" >&2
	exit 2
	;;
esac
