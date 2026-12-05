#!/bin/sh
# fresh-queue.sh: run a command while macOS's first-exec check is busy.
#
# macOS checks a file on its first exec (syspolicyd), one file at a time
# across the machine. A test that times the exec of a file nobody has run yet
# waits in that queue with the CPU idle, so scripts/under-load.sh cannot bring
# the stall back. This keeps the queue full of fresh scripts instead.
#
#   scripts/fresh-queue.sh [-n LOOPS] [-- <command...>]
#
# -n  loops that each write a script, run it and remove it, one after
#     another, so about this many files wait ahead (default 48; 0 is the control)
#
# With a command, it runs with an empty DF_SHARED_TMPDIR, so every stand-in of
# internal/standin is a file never run. Without one, it writes a stand-in,
# runs it twice and prints both times: the first exec waits, the second does
# not. Every other first exec on the machine waits too while it runs. It
# refuses when `mem-guard check` says BLOCKED (exit 3), and stops only its own
# loops. Exit status is the command's.
set -u

loops=48
while getopts n: opt; do
	case $opt in
	n) loops=$OPTARG ;;
	*) exit 2 ;;
	esac
done
shift $((OPTIND - 1))
[ "${1:-}" = "--" ] && shift
case $loops in
'' | *[!0-9]*)
	echo "usage: $0 [-n loops] [-- <command...>]" >&2
	exit 2
	;;
esac

if command -v mem-guard >/dev/null 2>&1 && ! mem-guard check >/dev/null 2>&1; then
	echo "fresh-queue: mem-guard check is BLOCKED; not starting" >&2
	exit 3
fi

dir=$(mktemp -d "${TMPDIR:-/tmp}/fresh-queue.XXXXXX") || exit 1
pids=""
cleanup() {
	# The loops end by this file (or with this script, when it is killed),
	# each after the fresh script it is running.
	: >"$dir/stop"
	# shellcheck disable=SC2086
	[ -n "$pids" ] && wait $pids 2>/dev/null
	pids=""
	rm -rf "${dir:?}"
}
trap 'cleanup' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# Its own name and body each time: a file's result is cached.
flood() {
	n=0
	while [ ! -e "$dir/stop" ] && kill -0 $$ 2>/dev/null; do
		n=$((n + 1))
		f=$dir/f$1-$n
		printf '#!/bin/sh\n# %s %s %s\nexit 0\n' "$$" "$1" "$n" >"$f"
		chmod 755 "$f"
		"$f"
		rm -f "$f"
	done
}

i=0
while [ "$i" -lt "$loops" ]; do
	flood "$i" >/dev/null 2>&1 &
	pids="$pids $!"
	i=$((i + 1))
done
echo "fresh-queue: $loops loops of fresh scripts" >&2
[ "$loops" -gt 0 ] && sleep 2

if [ $# -eq 0 ]; then
	f=$dir/stand-in
	printf '#!/bin/sh\n# %s stand-in\nexit 0\n' "$$" >"$f"
	chmod 755 "$f"
	# shellcheck disable=SC2016
	set -- perl -MTime::HiRes=time -e 'for my $run ("first", "second") { my $t = time; my $rc = system $ARGV[0]; $rc == 0 or die "the stand-in did not run: $rc $!\n"; printf "%s exec: %.2f s\n", $run, time - $t }' "$f"
fi

mkdir "$dir/shared" || exit 1
# In the foreground, so the command sees Ctrl-C as it would outside this script.
DF_SHARED_TMPDIR=$dir/shared "$@"
exit $?
