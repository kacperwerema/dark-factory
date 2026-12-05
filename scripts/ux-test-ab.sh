#!/usr/bin/env bash
# ux-test-ab.sh: run playtest sessions the old way (-fresh: a board staged
# per step) and the shared way, interleaved per session so machine load hits
# both halves alike; then print the time each half took and every step whose
# status differs.
#
#   scripts/ux-test-ab.sh [-o DIR] [SESSION ...]   (default: every session)
#   scripts/ux-test-ab.sh -o DIR -summary          (summary of a finished run)
#
# Runs go to DIR/runs (default a fresh temp dir), never to an issue's
# Evidence tab. Needs jq.
set -u
out=""
summary_only=""
while [ $# -gt 0 ]; do
	case "$1" in
	-o) out="$2"; shift 2 ;;
	-summary) summary_only=1; shift ;;
	*) break ;;
	esac
done
[ -n "$out" ] || out=$(mktemp -d "${TMPDIR:-/tmp}/ux-ab.XXXXXX")
repo=$(git rev-parse --show-toplevel) || exit 2
command -v jq >/dev/null || { echo "ux-test-ab: needs jq" >&2; exit 2; }

if [ -z "$summary_only" ]; then
	mkdir -p "$out/runs"
	bin="$out/playtest"
	(cd "$repo" && go build -o "$bin" ./cmd/playtest) || exit 2
	sessions=("$@")
	if [ ${#sessions[@]} -eq 0 ]; then
		for f in "$repo"/playtest/sessions/*.yaml; do
			sessions+=("$(basename "$f" .yaml)")
		done
	fi
	for s in "${sessions[@]}"; do
		for m in fresh shared; do
			flag=""
			[ "$m" = fresh ] && flag="-fresh"
			(cd "$repo" && "$bin" ux-test -s "$s" $flag -runs "$out/runs" -results "$out/$m-$s.json" >"$out/$m-$s.out" 2>&1)
			echo "$s $m exit=$?"
		done
	done
fi

total() { cat "$out"/"$1"-*.json 2>/dev/null | jq -s '[.[].sessions[].duration_ms] | add // 0'; }
boards() { cat "$out"/"$1"-*.out 2>/dev/null | sed -n 's/^boards: \([0-9]*\) staged, \([0-9]*\) reused.*/\1 \2/p' | awk '{s+=$1; r+=$2} END {printf "%d staged, %d reused", s, r}'; }
f=$(total fresh)
s=$(total shared)
echo "fresh:  $((f / 1000)) s ($(boards fresh))"
echo "shared: $((s / 1000)) s ($(boards shared))"
echo "saved:  $(((f - s) / 1000)) s"
diffs=0
for ff in "$out"/fresh-*.json; do
	[ -e "$ff" ] || continue
	sf="$out/shared-${ff##*/fresh-}"
	[ -e "$sf" ] || { echo "no shared run for ${ff##*/}"; diffs=$((diffs + 1)); continue; }
	d=$(jq -rn --slurpfile a "$ff" --slurpfile b "$sf" '
		[$a[0].sessions[] | .session as $s | .steps[] | {k: ($s + "/" + .id), v: .status}] as $x |
		[$b[0].sessions[] | .session as $s | .steps[] | {k: ($s + "/" + .id), v: .status}] as $y |
		($y | map({(.k): .v}) | add // {}) as $ym |
		$x[] | select($ym[.k] != .v) | "\(.k): fresh \(.v), shared \($ym[.k] // "missing")"')
	if [ -n "$d" ]; then
		echo "$d"
		diffs=$((diffs + $(printf '%s\n' "$d" | wc -l)))
	fi
done
echo "steps that differ: $diffs (runs in $out)"
[ "$diffs" -eq 0 ]
