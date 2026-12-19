#!/usr/bin/env bash
# Runs one k6 scenario (PRF-LOAD-002, PRF-LOAD-012). `make profiling-load`
# calls it from deploy/profiling with the variables below in the environment.
#
# Without LOAD_HOSTS, k6 runs on this machine, on the monitoring network.
# With LOAD_HOSTS, every load host runs one execution segment of the scenario
# in parallel over SSH. Each one writes its metrics through a reverse SSH
# forward to this machine's VictoriaMetrics, so a load host needs only Docker
# and SSH, and this machine opens no port, even behind NAT.
#
# The script runs on macOS's bash 3.2: an empty array expands as
# ${a[@]+"${a[@]}"} because "${a[@]}" fails under `set -u` there.
set -euo pipefail

: "${SCENARIO:?}" "${PROFILING_RUN:?}" "${PROFILING_SSH_USER:?}"
: "${PROFILING_REMOTE_DIR:?}" "${STATE:?}" "${REPORTS:?}"
: "${MONITORING_NETWORK:?}"

K6_IMAGE=grafana/k6:1.4.2@sha256:3656673de3f30424e8ebcfa46acd9558d83b6a43612d0f668ffeac953950c6c7
# The dashboards read these trend statistics (PRF-LOAD-002).
TREND_STATS='p(50),p(95),p(99),min,max'
VICTORIAMETRICS_PORT=28428
# One fixed name, so a later run or `make profiling-clean` can stop a k6 that
# lost its SSH session.
K6_CONTAINER=vetchium-profiling-k6

# LOAD_DIR goes unquoted into a remote `rm -rf`.
case "$PROFILING_REMOTE_DIR" in '' | / | . | .. | *..* | *' '* | '~'* | */*)
	echo "PROFILING_REMOTE_DIR must be one directory name, without a slash"
	exit 1
	;;
esac
LOAD_DIR="$PROFILING_REMOTE_DIR-load"
# The run name goes unquoted into the remote command line and into paths.
if ! [[ $PROFILING_RUN =~ ^[A-Za-z0-9_-][A-Za-z0-9._-]*$ ]]; then
	echo "PROFILING_RUN must use only letters, digits, dots, hyphens, and underscores, and not start with a dot"
	exit 1
fi

read -r -a ssh_opts <<<"${PROFILING_SSH_OPTS:-}"
ssh_to() {
	ssh -o BatchMode=yes ${ssh_opts[@]+"${ssh_opts[@]}"} "$@"
}

# The scenario variables that are set. The pattern keeps a value from
# changing the remote command line.
env_args=()
for name in RATE DURATION VUS OPENINGS_PER_ORG POSTS_PER_USER \
	FOLLOWS_PER_USER APPLICATIONS_PER_USER; do
	value=${!name:-}
	if [ -z "$value" ]; then continue; fi
	if ! [[ $value =~ ^[A-Za-z0-9.]+$ ]]; then
		echo "$name=$value: use only letters, digits, and dots"
		exit 1
	fi
	env_args+=(-e "$name=$value")
done

stamp=$(date -u +%Y%m%dT%H%M%SZ)
reports="$REPORTS/$PROFILING_RUN"
install -d "$reports"

if [ -z "${LOAD_HOSTS:-}" ]; then
	report="$SCENARIO-$stamp.html"
	status=0
	docker run --rm --read-only --security-opt no-new-privileges:true \
		--network "$MONITORING_NETWORK" --user "$(id -u):$(id -g)" \
		--volume "$PWD/k6:/scripts:ro" \
		--volume "$PWD/$STATE/accounts.json:/state/accounts.json:ro" \
		--volume "$PWD/$reports:/reports" \
		--env K6_PROMETHEUS_RW_SERVER_URL=http://victoriametrics:8428/api/v1/write \
		--env "K6_PROMETHEUS_RW_TREND_STATS=$TREND_STATS" \
		--env K6_WEB_DASHBOARD=true --env K6_WEB_DASHBOARD_PORT=-1 \
		--env "K6_WEB_DASHBOARD_EXPORT=/reports/$report" \
		${env_args[@]+"${env_args[@]}"} \
		"$K6_IMAGE" run --out experimental-prometheus-rw \
		--tag "run=$PROFILING_RUN" --tag load_host=control \
		"/scripts/scenarios/$SCENARIO.ts" || status=$?
	echo "report: $PWD/$reports/$report"
	exit "$status"
fi

read -r -a hosts <<<"$LOAD_HOSTS"
seen=" "
for host in "${hosts[@]}"; do
	if ! [[ $host =~ ^[A-Za-z0-9.:-]+$ ]]; then
		echo "LOAD_HOSTS entry '$host' is not a host name or address"
		exit 1
	fi
	# Two segments on one host would share its directory and container name.
	case "$seen" in *" $host "*)
		echo "LOAD_HOSTS names $host twice"
		exit 1
		;;
	esac
	seen+="$host "
done
# setup() and teardown() run once per k6 instance, so a second instance
# would repeat the Org phases of seed-content.
if [ "$SCENARIO" = seed-content ] && [ "${#hosts[@]}" -gt 1 ]; then
	echo "seed-content runs on one load host: ${hosts[0]}"
	hosts=("${hosts[0]}")
fi
count=${#hosts[@]}

# Checks every load host before any of them receives the session tokens. The
# forward check fails when the SSH server refuses forwarding or when an earlier
# run still holds the port.
for host in "${hosts[@]}"; do
	echo "==> check load host $host"
	if ! err=$(ssh_to "$PROFILING_SSH_USER@$host" true 2>&1); then
		echo "$host: ssh as $PROFILING_SSH_USER failed: $err"
		exit 1
	fi
	if ! err=$(ssh_to -o ExitOnForwardFailure=yes \
		-R "$VICTORIAMETRICS_PORT:127.0.0.1:$VICTORIAMETRICS_PORT" \
		"$PROFILING_SSH_USER@$host" true 2>&1); then
		echo "$host: the reverse forward of port $VICTORIAMETRICS_PORT failed: $err"
		echo "Allow TCP forwarding in its sshd, and stop any earlier run there."
		exit 1
	fi
	if ! ssh_to "$PROFILING_SSH_USER@$host" \
		"docker run --rm --security-opt no-new-privileges:true $K6_IMAGE version" \
		>/dev/null 2>&1; then
		echo "$host: Docker cannot run the k6 image with no-new-privileges for $PROFILING_SSH_USER; install Docker Engine from Docker's apt repository, not the snap"
		exit 1
	fi
done

# Stops every segment and deletes the copied tokens, also after Ctrl-C, a
# closed terminal, or a failed copy. A segment that runs in the background
# ignores SIGINT, so the trap stops its container on the load host; its ssh
# then ends.
stage="$STATE/load"
pids=()
cleanup() {
	# A second Ctrl-C must not stop the cleanup halfway.
	trap - EXIT
	trap '' INT TERM HUP
	for pid in ${pids[@]+"${pids[@]}"}; do kill "$pid" 2>/dev/null || true; done
	for host in "${hosts[@]}"; do
		# Ctrl-C no longer interrupts the cleanup, so bound each attempt.
		ssh_to -o ConnectTimeout=10 "$PROFILING_SSH_USER@$host" \
			"docker rm --force $K6_CONTAINER >/dev/null 2>&1; rm -rf $LOAD_DIR" ||
			echo "$host: cleanup failed; delete ~/$LOAD_DIR there, because it holds session tokens"
	done
	rm -rf "$stage"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

# What each load host receives: the scenarios and the accounts they read.
rm -rf "$stage"
install -d -m 700 "$stage" "$stage/k6" "$stage/state" "$stage/reports"
cp -R k6/lib k6/scenarios "$stage/k6/"
cp "$STATE/accounts.json" "$stage/state/"

# k6 splits the arrival rate and the iterations by execution segment.
sequence=0
for ((i = 1; i < count; i++)); do sequence+=",$i/$count"; done
sequence+=",1"

run_on() {
	local index=$1 host=$2 start end status=0
	local target="$PROFILING_SSH_USER@$host"
	local base="$reports/$SCENARIO-$stamp-$host"
	start=$([ "$index" -eq 0 ] && echo 0 || echo "$index/$count")
	end=$([ "$((index + 1))" -eq "$count" ] && echo 1 || echo "$((index + 1))/$count")
	ssh_to "$target" "docker rm --force $K6_CONTAINER >/dev/null 2>&1; rm -rf $LOAD_DIR && mkdir -m 700 $LOAD_DIR"
	COPYFILE_DISABLE=1 tar --no-xattrs -C "$stage" -cf - . |
		ssh_to "$target" "tar -C $LOAD_DIR -xpf -"
	ssh_to -o ExitOnForwardFailure=yes \
		-R "$VICTORIAMETRICS_PORT:127.0.0.1:$VICTORIAMETRICS_PORT" "$target" \
		"docker run --rm --name $K6_CONTAINER --read-only --security-opt no-new-privileges:true \
			--network host --user \$(id -u):\$(id -g) \
			--volume \$HOME/$LOAD_DIR/k6:/scripts:ro \
			--volume \$HOME/$LOAD_DIR/state:/state:ro \
			--volume \$HOME/$LOAD_DIR/reports:/reports \
			--env K6_PROMETHEUS_RW_SERVER_URL=http://127.0.0.1:$VICTORIAMETRICS_PORT/api/v1/write \
			--env 'K6_PROMETHEUS_RW_TREND_STATS=$TREND_STATS' \
			--env K6_WEB_DASHBOARD=true --env K6_WEB_DASHBOARD_PORT=-1 \
			--env K6_WEB_DASHBOARD_EXPORT=/reports/report.html \
			${env_args[*]+${env_args[*]}} \
			$K6_IMAGE run --quiet --out experimental-prometheus-rw \
			--execution-segment $start:$end --execution-segment-sequence $sequence \
			--tag run=$PROFILING_RUN --tag load_host=$host \
			/scripts/scenarios/$SCENARIO.ts" >"$base.log" 2>&1 || status=$?
	ssh_to "$target" "cat $LOAD_DIR/reports/report.html" >"$base.html" 2>/dev/null ||
		rm -f "$base.html"
	return "$status"
}

for ((i = 0; i < count; i++)); do
	echo "==> run $SCENARIO on ${hosts[i]}, segment $((i + 1)) of $count"
	run_on "$i" "${hosts[i]}" &
	pids+=("$!")
done
failed=0
for ((i = 0; i < count; i++)); do
	status=0
	wait "${pids[i]}" || status=$?
	base="$reports/$SCENARIO-$stamp-${hosts[i]}"
	echo
	echo "==> ${hosts[i]} exited $status; log $PWD/$base.log"
	tail -n 45 "$base.log" 2>/dev/null || true
	if [ -f "$base.html" ]; then echo "report: $PWD/$base.html"; fi
	if [ "$status" -ne 0 ]; then failed=1; fi
done
# The segments are reaped, so cleanup must not signal their reused PIDs.
pids=()
exit "$failed"
