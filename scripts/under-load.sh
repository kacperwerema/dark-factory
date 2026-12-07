#!/bin/sh
# under-load.sh: run a command beside a synthetic CPU and memory hog, the way
# CI runs while several workers run `make validate` on the same machine.
#
#   scripts/under-load.sh [-c CPU_HOGS] [-m MEM_MB] [-x MAX_PCT] [-l MAX_LOAD] [-r RUNS] -- <command...>
#
# -c  busy loops to start (default: the core count)
# -m  memory the hog holds, in MB (default 2048)
# -x  stop everything once mem-guard reports this much used (default 70)
# -l  load cap on the 1-minute load average (default: 4x the core count)
# -r  run the command this many times, each a fresh process, beside the same
#     hogs (default 1). `go test -count=N` is one process: its TestMain and
#     the first exec of each file it builds happen once, in the first run.
#
# It refuses to start when `mem-guard check` says BLOCKED, or when the load now
# plus the busy loops would be past -l. Once the load reaches -l during the run
# it stops its hogs and lets the command (and every later run) finish without
# them. It only ever kills the hogs it started itself (and the command, if
# memory gets past -x). Exit status is the command's, also when its hogs were
# stopped for load (the last line says so); with -r, 0 when every run passed,
# else the first failed run's (each failed run and the tally are printed); 3
# when it was stopped or refused for memory, 4 when it was refused for load,
# so the command never ran.
#
# It cannot bring back a wait in macOS's first-exec check: scripts/fresh-queue.sh.
set -u

cores=$(sysctl -n hw.ncpu 2>/dev/null || nproc)
cpu=$cores
mem_mb=2048
max_pct=70
max_load=$((cores * 4))
runs=1
while getopts c:m:x:l:r: opt; do
	case $opt in
	c) cpu=$OPTARG ;;
	m) mem_mb=$OPTARG ;;
	x) max_pct=$OPTARG ;;
	l) max_load=$OPTARG ;;
	r) runs=$OPTARG ;;
	*) exit 2 ;;
	esac
done
shift $((OPTIND - 1))
[ "${1:-}" = "--" ] && shift
case $runs in
'' | *[!0-9]* | 0) set -- ;;
esac
if [ $# -eq 0 ]; then
	echo "usage: $0 [-c cpu] [-m mb] [-x pct] [-l load] [-r runs] -- <command...>" >&2
	exit 2
fi

used_pct() {
	mem-guard used 2>/dev/null
}

if command -v mem-guard >/dev/null 2>&1; then
	if ! mem-guard check >/dev/null 2>&1; then
		echo "under-load: mem-guard check is BLOCKED; not starting" >&2
		exit 3
	fi
	guard=1
else
	echo "under-load: no mem-guard on PATH; memory is not watched" >&2
	guard=0
fi

# The 1-minute load average; empty when uptime has none.
load_now() {
	LC_ALL=C uptime 2>/dev/null | sed -n 's/.*load averages\{0,1\}: *\([0-9][0-9.]*\).*/\1/p'
}

load=$(load_now)
if [ -z "$load" ]; then
	echo "under-load: no load average from uptime; load is not watched" >&2
elif awk -v l="$load" -v c="$cpu" -v m="$max_load" 'BEGIN { exit !(l + c > m + 0) }'; then
	echo "under-load: load $load plus $cpu busy loops is past the load cap $max_load (-l); not starting" >&2
	exit 4
fi

hogs=""
cmd_pid=""
stop_hogs() {
	# shellcheck disable=SC2086
	[ -n "$hogs" ] && kill $hogs 2>/dev/null
	hogs=""
}
# A signal goes on to the command as itself (Ctrl-C reaches it from the
# terminal too; a second INT is harmless).
trap 'stop_hogs; [ -n "$cmd_pid" ] && kill -INT "$cmd_pid" 2>/dev/null; exit 130' INT
trap 'stop_hogs; [ -n "$cmd_pid" ] && kill -TERM "$cmd_pid" 2>/dev/null; exit 143' TERM
trap 'stop_hogs' EXIT

i=0
while [ "$i" -lt "$cpu" ]; do
	sh -c 'while :; do :; done' &
	hogs="$hogs $!"
	i=$((i + 1))
done
if [ "$mem_mb" -gt 0 ]; then
	perl -e '$x = "a" x ($ARGV[0] * 1024 * 1024); sleep 86400' "$mem_mb" &
	hogs="$hogs $!"
fi
echo "under-load: $cpu busy loops, ${mem_mb} MB held, stop at ${max_pct}% or load $max_load (pids$hogs)" >&2

# A non-interactive sh starts a background job with SIGINT and SIGQUIT
# ignored, and a child cannot trap a signal ignored on entry: perl puts them
# back to the default before it execs the command, so the command sees
# Ctrl-C as it would outside this script.
over=0
capped=0
capped_in=0
failed=0
first_fail=0
run=1
while [ "$run" -le "$runs" ]; do
	perl -e '$SIG{INT} = $SIG{QUIT} = "DEFAULT"; exec { $ARGV[0] } @ARGV or do { print STDERR "under-load: $ARGV[0]: $!\n"; exit 127 }' -- "$@" &
	cmd_pid=$!
	while kill -0 "$cmd_pid" 2>/dev/null; do
		if [ "$guard" = 1 ]; then
			pct=$(used_pct)
			if [ -n "$pct" ] && [ "$pct" -ge "$max_pct" ]; then
				echo "under-load: memory at ${pct}%, stopping" >&2
				stop_hogs
				kill "$cmd_pid" 2>/dev/null
				over=1
				break
			fi
		fi
		if [ "$capped" = 0 ]; then
			load=$(load_now)
			if [ -n "$load" ] && awk -v l="$load" -v m="$max_load" 'BEGIN { exit !(l + 0 >= m + 0) }'; then
				echo "under-load: load $load is at the load cap $max_load (-l); hogs stopped, the command goes on without them" >&2
				stop_hogs
				capped=1
				capped_in=$run
			fi
		fi
		# Memory and load every 2 s; the command's exit within 0.2 s, so a
		# short command run many times with -r does not wait 2 s a run.
		tick=0
		while [ "$tick" -lt 10 ] && kill -0 "$cmd_pid" 2>/dev/null; do
			sleep 0.2
			tick=$((tick + 1))
		done
	done
	wait "$cmd_pid"
	status=$?
	cmd_pid=""
	[ "$over" = 1 ] && break
	if [ "$status" -ne 0 ]; then
		failed=$((failed + 1))
		[ "$failed" = 1 ] && first_fail=$status
		[ "$runs" -gt 1 ] && echo "under-load: run $run of $runs exited $status" >&2
	fi
	run=$((run + 1))
done
stop_hogs
[ "$over" = 1 ] && exit 3
if [ "$runs" = 1 ]; then
	if [ "$capped" = 1 ]; then
		echo "under-load: the command exited $status, its hogs were stopped at the load cap" >&2
	fi
	exit "$status"
fi
if [ "$capped" = 1 ]; then
	echo "under-load: $failed of $runs runs failed; its hogs were stopped at the load cap in run $capped_in, the runs after it went without them" >&2
else
	echo "under-load: $failed of $runs runs failed" >&2
fi
exit "$first_fail"
