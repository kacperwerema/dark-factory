#!/bin/sh
# validate-stop.sh: stop the make validate that holds a log's lock, and
# release the log (make validate-stop).
#
#   scripts/validate-stop.sh <log> <full log>   (either may be empty)
#
# make validate takes <log>.lock (a directory holding its pid and start time)
# beside VALIDATE_LOG and VALIDATE_FULL_LOG, and a second run refuses while
# that pid lives. This stops that run: it signals the recipe's shell and every
# process under it (the steps, go test and its test binaries, the tee and awk
# of the output) with TERM, then KILL for what is still alive after
# VALIDATE_STOP_WAIT seconds (default 10), removes both locks, and appends
# `validate: FAIL (stopped by make validate-stop)` to each log, so the log's
# last validate: line still says how the run ended. A lock whose pid is gone,
# or whose pid is no longer a make validate (a reused pid), is only removed.
# With no lock it says so and exits 0: running it twice is harmless.
# Only the process tree under the lock's pid is signalled, never a process
# group, so the shell or agent that started the run is left alone.
# TestValidateStopCancelsARunAndReleasesItsLog.

wait_s=${VALIDATE_STOP_WAIT:-10}

# pid ppid, one line each, from ps or, without ps (a slim container), /proc.
table() {
	if command -v ps >/dev/null 2>&1; then
		ps -A -o pid= -o ppid= 2>/dev/null
	else
		cat /proc/[0-9]*/stat 2>/dev/null | sed -n 's/^\([0-9]*\) .*) [A-Za-z] \([0-9]*\) .*/\1 \2/p'
	fi
}

# The command line of a pid.
cmdline() {
	if command -v ps >/dev/null 2>&1; then
		ps -o command= -p "$1" 2>/dev/null
	else
		tr '\0' ' ' <"/proc/$1/cmdline" 2>/dev/null
	fi
}

# A pid and every process under it, the root last.
tree() {
	table | awk -v root="$1" '
		{ kids[$2] = kids[$2] " " $1 }
		function walk(p,   n, i, k) { n = split(kids[p], k, " "); for (i = 1; i <= n; i++) walk(k[i]); print p }
		END { walk(root) }'
}

alive() {
	for p in "$@"; do
		kill -0 "$p" 2>/dev/null && return 0
	done
	return 1
}

# Both locks are read before anything is signalled: the run's own EXIT trap
# may remove them as it dies.
info1=""
info2=""
[ -n "$1" ] && info1=$(cat "$1.lock/pid" 2>/dev/null)
[ -n "$2" ] && info2=$(cat "$2.lock/pid" 2>/dev/null)
log=$1
full=$2

release() {
	rm -f "$1.lock/pid" 2>/dev/null
	rmdir "$1.lock" 2>/dev/null
	return 0
}

stopped=""
# stop <file> <pid> <since>
stop() {
	f=$1 pid=$2 since=$3
	case " $stopped " in
	*" $pid "*)
		release "$f"
		echo "validate: FAIL (stopped by make validate-stop)" >>"$f" 2>/dev/null
		echo "validate-stop: released $f"
		return 0
		;;
	esac
	if [ -z "$pid" ] || ! kill -0 "$pid" 2>/dev/null; then
		release "$f"
		echo "validate-stop: released $f (its run, pid ${pid:-unknown}, had already ended)"
		return 0
	fi
	case "$(cmdline "$pid")" in
	*validate*) ;;
	*)
		release "$f"
		echo "validate-stop: released $f (pid $pid is no longer a make validate: left running)"
		return 0
		;;
	esac
	# Twice: a step that started between the first look and the signal is
	# caught by the second.
	pids=$(tree "$pid")
	# shellcheck disable=SC2086 # a list of pids
	kill -TERM $pids 2>/dev/null
	more=$(tree "$pid")
	# shellcheck disable=SC2086
	[ -n "$more" ] && kill -TERM $more 2>/dev/null
	pids="$pids $more"
	i=0
	# shellcheck disable=SC2086
	while alive $pids && [ "$i" -lt $((wait_s * 10)) ]; do
		sleep 0.1
		i=$((i + 1))
	done
	# shellcheck disable=SC2086
	if alive $pids; then
		kill -KILL $pids 2>/dev/null
		sleep 0.2
	fi
	if kill -0 "$pid" 2>/dev/null; then
		echo "validate-stop: make validate (pid $pid) is still alive after KILL: $f stays locked"
		exit 1
	fi
	release "$f"
	echo "validate: FAIL (stopped by make validate-stop)" >>"$f" 2>/dev/null
	stopped="$stopped $pid"
	echo "validate-stop: stopped make validate (pid $pid, since $since) and released $f"
}

# shellcheck disable=SC2086 # pid and start time, two words
if [ -n "$info1" ]; then stop "$log" $info1; elif [ -n "$log" ]; then echo "validate-stop: no make validate is writing $log"; fi
# shellcheck disable=SC2086
if [ -n "$info2" ]; then stop "$full" $info2; elif [ -n "$full" ] && [ -z "$info1" ]; then echo "validate-stop: no make validate is writing $full"; fi
exit 0
