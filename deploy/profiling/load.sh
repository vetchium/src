#!/usr/bin/env bash
# Runs one k6 scenario for one sizing (PRF-LOAD-002, PRF-LOAD-012). `make
# profiling` calls it from deploy/profiling for the content phases
# `seed-orgs`, `seed-hub`, and `seed-pipeline`, then for `mixed`, with the
# variables below in the environment.
#
# Without LOAD_HOSTS, k6 runs on this machine, on the monitoring network.
# With LOAD_HOSTS, every load host runs one execution segment of the scenario
# in parallel over SSH. Each one writes its metrics through a reverse SSH
# forward to this machine's VictoriaMetrics, so a load host needs only Docker
# and SSH, and this machine opens no port, even behind NAT.
#
# For `mixed` it also writes $RESULT_DIR/hold.env (the hold's start and end,
# from the k6 logs) and $RESULT_DIR/load-cpu.txt (each load host's average CPU
# busy ratio over the hold, PRF-LOAD-011).
#
# Exit status (PRF-LOAD-014): 0 when every k6 exited 0; 99 when every k6
# exited 0 or 99 (a crossed threshold) and one exited 99; 3 for any other k6
# status, such as a crash, an OOM kill, or a lost SSH session, and for any
# failure of this script.
#
# The script runs on macOS's bash 3.2: an empty array expands as
# ${a[@]+"${a[@]}"} because "${a[@]}" fails under `set -u` there.
set -euo pipefail

K6_IMAGE=grafana/k6:1.4.2@sha256:3656673de3f30424e8ebcfa46acd9558d83b6a43612d0f668ffeac953950c6c7
# The dashboards read these trend statistics (PRF-LOAD-002).
TREND_STATS='p(50),p(95),p(99),min,max'
VICTORIAMETRICS_PORT=28428
# Seconds between the CPU samples of a load host; the hold is minutes long.
SAMPLE_SECONDS=20
# Seconds a load host's clock may differ from this machine's: the hold times
# come from the load hosts' clocks, the CPU sample times from this machine's.
MAX_CLOCK_SKEW=30
# One fixed name, so a later run or `make profiling-clean` can stop a k6 that
# lost its SSH session.
K6_CONTAINER=vetchium-profiling-k6

# Holds the stop signal and the CPU samples of the load hosts.
work=$(mktemp -d)
stop_file=$work/stop
samplers=()
sample_files=()
pids=()
# The load hosts that may hold a copy of the session tokens.
copied_to=()
stage=

# Stops the CPU samplers and every segment, and deletes the copied tokens,
# also after Ctrl-C, a closed terminal, or a failed copy. A segment that runs
# in the background ignores SIGINT, so the cleanup stops its container on the
# load host; its ssh then ends. Any status other than 0 and 99 becomes 3.
on_exit() {
	local code=$? pid host
	# A second Ctrl-C must not stop the cleanup halfway.
	trap - EXIT
	trap '' INT TERM HUP
	touch "$stop_file" 2>/dev/null || true
	for pid in ${pids[@]+"${pids[@]}"} ${samplers[@]+"${samplers[@]}"}; do
		kill "$pid" 2>/dev/null || true
	done
	rm -rf "$work"
	for host in ${copied_to[@]+"${copied_to[@]}"}; do
		# Ctrl-C no longer interrupts the cleanup, so bound each attempt.
		ssh_to -o ConnectTimeout=10 "$PROFILING_SSH_USER@$host" \
			"docker rm --force $K6_CONTAINER >/dev/null 2>&1; rm -rf $LOAD_DIR" ||
			echo "$host: cleanup failed; delete ~/$LOAD_DIR there, because it holds session tokens"
	done
	if [ -n "$stage" ]; then rm -rf "$stage"; fi
	case $code in 0 | 99) ;; *) code=3 ;; esac
	exit "$code"
}
trap on_exit EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

: "${SCENARIO:?}" "${SIZING:?}" "${PROFILING_RUN:?}" "${PROFILING_SSH_USER:?}"
: "${PROFILING_REMOTE_DIR:?}" "${STATE:?}" "${REPORTS:?}"
: "${MONITORING_NETWORK:?}"

case "$SCENARIO" in mixed | contention | seed-orgs | seed-hub | seed-pipeline) ;;
*)
	echo "SCENARIO must be mixed, contention, seed-orgs, seed-hub, or seed-pipeline"
	exit 1
	;;
esac
# LOAD_DIR goes unquoted into a remote `rm -rf`.
case "$PROFILING_REMOTE_DIR" in '' | / | . | .. | *..* | *' '* | '~'* | */*)
	echo "PROFILING_REMOTE_DIR must be one directory name, without a slash"
	exit 1
	;;
esac
LOAD_DIR="$PROFILING_REMOTE_DIR-load"
if ! [[ $SIZING =~ ^[a-z0-9-]+$ ]]; then
	echo "SIZING must use only lowercase letters, digits, and hyphens"
	exit 1
fi
if [ "$SCENARIO" = mixed ]; then : "${RESULT_DIR:?}"; fi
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
for name in RATE WARMUP HOLD SEED_VUS PREV_HUB_USERS PREV_ORGS \
	OPENINGS_PER_ORG POSTS_PER_USER FOLLOWS_PER_USER APPLICATIONS_PER_USER \
	CONTENTION_REGION; do
	value=${!name:-}
	if [ -z "$value" ]; then continue; fi
	if ! [[ $value =~ ^[A-Za-z0-9.]+$ ]]; then
		echo "$name=$value: use only letters, digits, and dots"
		exit 1
	fi
	env_args+=(-e "$name=$value")
done

# One /proc/stat line of a machine, read in the k6 image so it also works on a
# control host whose Docker runs in a virtual machine.
read_stat() {
	local who=$1 command="docker run --rm --security-opt no-new-privileges:true --entrypoint cat $K6_IMAGE /proc/stat"
	if [ "$who" = control ]; then
		docker run --rm --security-opt no-new-privileges:true \
			--entrypoint cat "$K6_IMAGE" /proc/stat | sed -n 1p
	else
		ssh_to -o ConnectTimeout=10 "$PROFILING_SSH_USER@$who" "$command" | sed -n 1p
	fi
}

# Appends "<unix time> <cpu line>" to a file every SAMPLE_SECONDS until the
# stop file exists. The hold is not known yet, so the sampler covers the run.
cpu_sampler() {
	local who=$1 out=$2 line n
	: >"$out"
	while [ ! -e "$stop_file" ]; do
		if line=$(read_stat "$who" 2>/dev/null) && [ -n "$line" ]; then
			echo "$(date +%s) $line" >>"$out"
		fi
		for ((n = 0; n < SAMPLE_SECONDS; n++)); do
			if [ -e "$stop_file" ]; then break; fi
			sleep 1
		done
	done
}

start_sampler() {
	local who=$1 out=$2
	sample_files+=("$out")
	cpu_sampler "$who" "$out" &
	samplers+=("$!")
}

stop_samplers() {
	touch "$stop_file"
	for pid in ${samplers[@]+"${samplers[@]}"}; do wait "$pid" 2>/dev/null || true; done
	samplers=()
}

# The busy share of the CPU between the first and last sample inside the
# hold, so no warmup or teardown counts; fails with fewer than two samples.
busy_ratio() {
	awk -v s="$2" -v e="$3" '
		$1 >= s && $1 <= e {
			total = 0
			for (i = 3; i <= 10; i++) total += $i
			idle = $6 + $7
			if (n == 0) { t0 = total; i0 = idle }
			t1 = total; i1 = idle; n++
		}
		END {
			if (n < 2 || t1 <= t0) exit 1
			printf "%.4f\n", ((t1 - t0) - (i1 - i0)) / (t1 - t0)
		}' "$1"
}

# Reads the hold from the k6 logs named: the latest start and the earliest
# end of any instance, so every instance is in its hold throughout.
write_results() {
	local start end log file host i=0
	start=$(cat "$@" 2>/dev/null | grep -o 'PROFILING_HOLD_START=[0-9]*' |
		sed 's/.*=//' | sort -n | tail -n 1)
	end=$(cat "$@" 2>/dev/null | grep -o 'PROFILING_HOLD_END=[0-9]*' |
		sed 's/.*=//' | sort -n | head -n 1)
	if [ -z "$start" ] || [ -z "$end" ]; then
		echo "no hold times in the k6 logs: the scenario did not start"
		return 1
	fi
	install -d "$RESULT_DIR"
	printf 'HOLD_START=%s\nHOLD_END=%s\n' "$start" "$end" >"$RESULT_DIR/hold.env"
	: >"$RESULT_DIR/load-cpu.txt"
	for file in ${sample_files[@]+"${sample_files[@]}"}; do
		host=${load_names[i]}
		i=$((i + 1))
		if ! ratio=$(busy_ratio "$file" "$start" "$end"); then
			echo "$host: fewer than two CPU samples inside the hold"
			return 1
		fi
		echo "$host $ratio" >>"$RESULT_DIR/load-cpu.txt"
		echo "load host $host: CPU busy $ratio over the hold"
	done
}

stamp=$(date -u +%Y%m%dT%H%M%SZ)
reports="$REPORTS/$PROFILING_RUN"
install -d "$reports"

# The exit status of one k6 for this script: 0, 99, or 3 (see the top).
k6_status() {
	case $1 in 0 | 99) echo "$1" ;; *) echo 3 ;; esac
}

load_names=()
if [ -z "${LOAD_HOSTS:-}" ]; then
	report="$SCENARIO-$SIZING-$stamp.html"
	log="$reports/$SCENARIO-$SIZING-$stamp.log"
	status=0
	if [ "$SCENARIO" = mixed ]; then
		load_names=(control)
		start_sampler control "$work/cpu-control"
	fi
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
		--tag "run=$PROFILING_RUN" --tag load_host=control --tag "sizing=$SIZING" \
		"/scripts/scenarios/$SCENARIO.ts" 2>&1 | tee "$log" || status=$?
	stop_samplers
	echo "report: $PWD/$reports/$report"
	status=$(k6_status "$status")
	if [ "$SCENARIO" = mixed ]; then
		write_results "$log" || status=3
	fi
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
# A content phase's iterations threshold counts one instance's iterations,
# so the phase runs whole on one load host.
if [ "$SCENARIO" != mixed ] && [ "${#hosts[@]}" -gt 1 ]; then
	echo "$SCENARIO runs on one load host: ${hosts[0]}"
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
	remote_time=$(ssh_to "$PROFILING_SSH_USER@$host" "date -u +%s" 2>/dev/null || true)
	if ! [[ $remote_time =~ ^[0-9]+$ ]]; then
		echo "$host: could not read the clock"
		exit 1
	fi
	skew=$((remote_time - $(date -u +%s)))
	if [ "${skew#-}" -gt "$MAX_CLOCK_SKEW" ]; then
		echo "$host: the clock is $skew s off this machine's; sync it, for example with chrony's 'makestep 1 -1', because the hold times and the CPU samples must agree"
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

stage="$STATE/load"
copied_to=("${hosts[@]}")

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
	local base="$reports/$SCENARIO-$SIZING-$stamp-$host"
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
			--tag run=$PROFILING_RUN --tag load_host=$host --tag sizing=$SIZING \
			/scripts/scenarios/$SCENARIO.ts" >"$base.log" 2>&1 || status=$?
	ssh_to "$target" "cat $LOAD_DIR/reports/report.html" >"$base.html" 2>/dev/null ||
		rm -f "$base.html"
	return "$status"
}

for ((i = 0; i < count; i++)); do
	echo "==> run $SCENARIO on ${hosts[i]}, segment $((i + 1)) of $count"
	if [ "$SCENARIO" = mixed ]; then
		load_names+=("${hosts[i]}")
		start_sampler "${hosts[i]}" "$work/cpu-$i"
	fi
	run_on "$i" "${hosts[i]}" &
	pids+=("$!")
done
threshold=false
failed=false
logs=()
for ((i = 0; i < count; i++)); do
	status=0
	wait "${pids[i]}" || status=$?
	base="$reports/$SCENARIO-$SIZING-$stamp-${hosts[i]}"
	logs+=("$base.log")
	echo
	echo "==> ${hosts[i]} exited $status; log $PWD/$base.log"
	tail -n 45 "$base.log" 2>/dev/null || true
	if [ -f "$base.html" ]; then echo "report: $PWD/$base.html"; fi
	case $(k6_status "$status") in
	0) ;;
	99) threshold=true ;;
	*) failed=true ;;
	esac
done
# The segments are reaped, so the cleanup must not signal their reused PIDs.
pids=()
stop_samplers
if [ "$failed" = true ]; then exit 3; fi
if [ "$SCENARIO" = mixed ]; then
	write_results "${logs[@]}" || exit 3
fi
if [ "$threshold" = true ]; then exit 99; fi
exit 0
