# shellcheck shell=bash
# lib.sh's part (lib.sh sources it, issue-cli inlines it): summary, and
# ticking and commenting on the real issue.

# ── Summary ──────────────────────────────────────────────────────────
summary() {
	_ck_in_sub summary
	_ck_close
	_ck_summarized=$_ck_opened
	local all_boxes=() then='' b
	while [ $# -gt 0 ]; do
		case "$1" in
		--all)
			for b in ${2//,/ }; do all_boxes+=("$b"); done
			shift
			;;
		--then) then=${2:-} && shift ;;
		esac
		shift
	done

	local id failed=() eyes=() skipped=() passed_boxes=()
	declare -A box_ok=() box_seen=()
	local box_order=()
	echo
	echo "${_ck_b}Summary${_ck_0}"
	for id in "${_ck_order[@]}"; do
		local r=${_ck_result[$id]:-fail} n=${_ck_note[$id]:-}
		case "$r" in
		pass) echo "  ${_ck_g}✓ $id pass${_ck_0}" ;;
		fail) echo "  ${_ck_r}✗ $id fail${_ck_0}: $n" && failed+=("$id") ;;
		skip) echo "  ${_ck_y}- $id skipped${_ck_0}: $n" && skipped+=("$id") ;;
		eyes) echo "  ${_ck_y}? $id needs your eyes${_ck_0} (machine checks passed)" && eyes+=("$id") ;;
		esac
		for b in ${_ck_boxes[$id]}; do
			if [ -z "${box_seen[$b]:-}" ]; then
				box_seen[$b]=1
				box_order+=("$b")
				box_ok[$b]=1
			fi
			[ "$r" = pass ] || box_ok[$b]=0
		done
	done
	for b in "${box_order[@]}"; do
		[ "${box_ok[$b]}" = 1 ] && passed_boxes+=("$b")
	done
	local loose
	for loose in "${_ck_loose[@]}"; do
		echo "  ${_ck_r}✗ failed outside a step${_ck_0}: $loose"
	done
	local lost
	lost=$(_ck_lost)
	[ -z "$lost" ] || echo "  ${_ck_r}✗ $lost${_ck_0}"
	local nfailed=$((${#failed[@]} + ${#_ck_loose[@]}))
	if [ ${#all_boxes[@]} -gt 0 ] && [ ${#_ck_order[@]} -gt 0 ] && [ "$nfailed" = 0 ] && [ -z "$lost" ] && [ ${#eyes[@]} = 0 ] && [ ${#skipped[@]} = 0 ]; then
		for b in "${all_boxes[@]}"; do
			[ -n "${box_ok[$b]:-}" ] || passed_boxes+=("$b")
		done
	fi
	echo "  Boxes passed: ${passed_boxes[*]:-none}"
	local nothing=
	if [ ${#_ck_order[@]} = 0 ]; then
		nothing="no steps ran: a run that checks nothing fails"
		echo "  ${_ck_r}✗ $nothing${_ck_0}"
	fi
	local notes=() note=
	[ -z "$nothing" ] || notes+=("$nothing")
	[ ${#_ck_loose[@]} = 0 ] || notes+=("failed outside a step: ${_ck_loose[*]}")
	[ -z "$lost" ] || notes+=("$lost")
	for loose in "${notes[@]}"; do note+="${note:+; }$loose"; done
	if [ "$nfailed" = 0 ] && [ ${#notes[@]} = 0 ]; then _ck_verdict=pass; else _ck_verdict=fail; fi
	_ck_record "$_ck_verdict" "$note" "${passed_boxes[*]:-}"

	if [ "$CHECKS_MODE" = machine ]; then
		# The boxes of steps that need the owner's eyes or were skipped: the
		# machine run ticks nothing, and these are the owner's to check.
		local owner_boxes=() r
		for b in "${box_order[@]}"; do
			for id in "${_ck_order[@]}"; do
				r=${_ck_result[$id]:-fail}
				if [[ " ${_ck_boxes[$id]} " == *" $b "* ]] && { [ "$r" = eyes ] || [ "$r" = skip ]; }; then
					owner_boxes+=("$b")
					break
				fi
			done
		done
		echo "Machine run: $nfailed failed, ${#eyes[@]} need the owner's eyes, ${#skipped[@]} skipped. Left to the owner: ${owner_boxes[*]:-none from this script}."
		[ "$_ck_verdict" = pass ]
		return
	fi

	if [ -n "${CHECKS_SLUG:-}" ]; then
		local answer
		if [ ${#passed_boxes[@]} -gt 0 ]; then
			read -r -p "  Tick the passed boxes (${passed_boxes[*]}) on ${CHECKS_SLUG}? [y/n] " answer
			[[ $answer == [yY]* ]] && _ck_tick "${passed_boxes[@]}"
		fi
		if [ "$nfailed" -gt 0 ] || [ -n "$lost" ]; then
			local text="checks: $CHECKS_NAME:" sep=
			for id in "${failed[@]}"; do
				text="$text$sep $id failed: ${_ck_note[$id]}"
				sep=";"
			done
			for loose in "${_ck_loose[@]}"; do
				text="$text$sep failed outside a step: $loose"
				sep=";"
			done
			[ -z "$lost" ] || text="$text$sep $lost"
			read -r -p "  Comment the failures on ${CHECKS_SLUG} for the agent? [y/n] " answer
			[[ $answer == [yY]* ]] && _ck_comment "$text"
		fi
	fi
	if [ -n "$nothing" ]; then
		echo "Tell the agent the script ran no steps."
	elif [ "$nfailed" = 0 ] && [ -z "$lost" ] && [ ${#skipped[@]} = 0 ]; then
		echo "${then:-All steps passed.}"
	elif [ "$nfailed" -gt 0 ] || [ -n "$lost" ]; then
		echo "Tell the agent which step failed and what you saw."
	fi
	[ "$_ck_verdict" = pass ]
}

# _ck_free_stamp <dir> prints the name stamp of a file written into dir now:
# the UTC second, and when dir already holds a file of that second, the
# second with .01, .02 … after it (checks.freeStamp is the same rule). Two
# runs in one second so each keep their own file, and the later one still
# sorts last ('.' sorts after '-'), which is how the gate finds the newest.
_ck_free_stamp() {
	local stamp n=0 s f taken
	stamp=$(date -u +%Y%m%dT%H%M%SZ)
	s=$stamp
	while :; do
		taken=
		for f in "$1/$s"-*; do
			[ -e "$f" ] && taken=1 && break
		done
		[ -z "$taken" ] && break
		n=$((n + 1))
		s=$(printf '%s.%02d' "$stamp" "$n")
	done
	printf '%s\n' "$s"
}

# _ck_record <pass|fail> <note> <boxes passed> writes the run record under
# .agent-logs/checks/<name>/: the step lines so far, then the run's result,
# which the human-testing gate reads (checks.MachineRunPassed).
_ck_record() {
	local dir="$CHECKS_ROOT/.agent-logs/checks/$CHECKS_NAME" stamp id
	mkdir -p "$dir" 2> /dev/null || return 0
	stamp=$(_ck_free_stamp "$dir")
	{
		echo "script: $CHECKS_NAME"
		echo "issue: ${CHECKS_SLUG:-}"
		echo "mode: $CHECKS_MODE"
		echo "lib: $CHECKS_LIB_VERSION"
		for id in "${_ck_order[@]}"; do
			echo "step $id ${_ck_result[$id]:-fail} boxes=${_ck_boxes[$id]// /,}${_ck_note[$id]:+ note=${_ck_note[$id]}}"
		done
		echo "boxes passed: $3"
		echo "result: $1"
		[ -z "$2" ] || echo "note: $2"
	} > "$dir/$stamp-$CHECKS_MODE.txt"
}

_ck_project_args() {
	[ -n "${CHECKS_PROJECT:-}" ] && printf '%s\n' --project "$CHECKS_PROJECT"
}

_ck_tick() {
	local proj=()
	mapfile -t proj < <(_ck_project_args)
	_ck_real "$CHECKS_ISSUE_CLI" "${proj[@]}" check "$CHECKS_SLUG" "$@"
}

_ck_comment() {
	local proj=()
	mapfile -t proj < <(_ck_project_args)
	_ck_real "$CHECKS_ISSUE_CLI" "${proj[@]}" comment "$CHECKS_SLUG" "$1"
}
