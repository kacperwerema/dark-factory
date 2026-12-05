# shellcheck shell=bash
# lib.sh's part (lib.sh sources it, issue-cli inlines it): cleanup on exit,
# and the steps: step, run, expect, eventually, ask, skip, pause, keep, show.

# ── Cleanup ──────────────────────────────────────────────────────────
_ck_cleanups=()
# The script's own trap … EXIT handler (trap below keeps it here), and the
# run's verdict once summary gave one: _ck_on_exit reads both.
_ck_own_exit=
_ck_verdict=
_ck_opened=0
_ck_summarized=0
# The script's own shell: steps and checks called anywhere else (a pipeline's
# loop, ( ), $( )) would never reach summary (_ck_in_sub). A subshell that
# tries says so in $_ck_state/subshell, which summary and _ck_on_exit read.
_ck_shell=$BASHPID
# The folder is made only when a subshell writes there, so a run that is
# killed before its EXIT trap leaves nothing behind.
_ck_state="${TMPDIR:-/tmp}/checks-state.$BASHPID.$RANDOM$RANDOM"
# Checks that failed with no step open (before the first, after step_end):
# summary counts them, so the next step can't erase them.
_ck_loose=()

on_exit() {
	_ck_cleanups+=("$(printf '%q ' "$@")")
}

_ck_run_cleanups() {
	local i
	for ((i = ${#_ck_cleanups[@]} - 1; i >= 0; i--)); do
		eval "${_ck_cleanups[$i]}" > /dev/null 2>&1
	done
	_ck_cleanups=()
}

# trap keeps a script's own EXIT handler for _ck_on_exit instead of letting it
# replace the lib's: the handler still runs, but in a subshell, so an exit in
# it can't change the run's exit code or skip the on_exit cleanups. Every
# other use goes to the builtin.
trap() {
	local args=("$@") action s sig=() rest=() own=0
	[ "${args[0]:-}" = -- ] && args=("${args[@]:1}")
	if [ ${#args[@]} = 0 ] || [[ ${args[0]} == -* && ${args[0]} != - ]]; then
		builtin trap "$@"
		return
	fi
	if [ ${#args[@]} = 1 ]; then
		action=- sig=("${args[0]}")
	else
		action=${args[0]} sig=("${args[@]:1}")
	fi
	for s in "${sig[@]}"; do
		case "${s^^}" in
		EXIT | 0 | SIGEXIT) own=1 ;;
		*) rest+=("$s") ;;
		esac
	done
	if [ "$own" = 1 ]; then
		if [ "$action" = - ]; then _ck_own_exit=; else _ck_own_exit=$action; fi
	fi
	[ ${#rest[@]} = 0 ] || builtin trap -- "$action" "${rest[@]}"
}

# _ck_on_exit is the lib's EXIT trap. A script that opened a step and never
# reached summary after it (no summary, or an exit before it) checked less
# than it says: the run fails, with a record saying so. A failing summary
# stays failed whatever the script exits with after it. A stop (q, Ctrl-C,
# exit 130) is no verdict and leaves no record.
_ck_on_exit() {
	local code=$? lost
	lost=$(_ck_lost)
	if [ -n "$lost" ] && [ "$code" != 130 ]; then
		if [ -z "$_ck_verdict" ]; then
			_ck_pause_off=1
			_ck_close
			_ck_record fail "$lost" "" > /dev/null
		fi
		code=2
	elif [ "$_ck_opened" -gt "$_ck_summarized" ] && [ "$code" != 130 ]; then
		_ck_pause_off=1
		_ck_close
		echo
		echo "${_ck_r}${_ck_b}The script ended before summary${_ck_0} (exit $code): the run fails."
		_ck_record fail "the script ended before summary (exit $code)" "" > /dev/null
		[ "$code" = 0 ] && code=1
	elif [ -z "$_ck_verdict" ] && [ ${#_ck_loose[@]} -gt 0 ] && [ "$code" != 130 ]; then
		echo
		echo "${_ck_r}${_ck_b}A check failed outside a step${_ck_0} and the script ended before summary: the run fails."
		_ck_record fail "failed outside a step: ${_ck_loose[*]}" "" > /dev/null
		[ "$code" = 0 ] && code=1
	elif [ "$_ck_verdict" = fail ] && [ "$code" = 0 ]; then
		code=1
	fi
	if [ -n "$_ck_own_exit" ]; then
		(
			_ck_rc "$code"
			eval "$_ck_own_exit"
		)
	fi
	_ck_run_cleanups
	rm -rf -- "${_ck_state:?}"
	exit "$code"
}

# _ck_in_sub <helper> stops a step helper called outside the script's own
# shell: its step or verdict would stay in the subshell and summary would
# never see it. It notes the call for the parent and exits the subshell 2;
# the run then fails with exit 2.
_ck_in_sub() {
	[ "$BASHPID" = "$_ck_shell" ] && return 0
	echo "${_ck_r}${_ck_b}$1 called in a subshell${_ck_0} (a pipeline, ( ) or \$( )): its result would never reach summary, so the run fails (exit 2). Call it from the script's own shell: while read …; done < <(cmd), not cmd | while read …" >&2
	mkdir -p "$_ck_state" && printf '%s\n' "$1" >> "$_ck_state/subshell"
	exit 2
}

# _ck_lost prints what was called in a subshell, if anything was.
_ck_lost() {
	[ -s "$_ck_state/subshell" ] || return 0
	local what
	what=$(sort -u "$_ck_state/subshell" | paste -sd, - | sed 's/,/, /g')
	printf '%s\n' "$what called in a subshell: its steps and checks never reached summary"
}

_ck_stop() {
	echo
	echo "Stopped."
	exit 130
}

builtin trap _ck_on_exit EXIT
builtin trap _ck_stop INT TERM HUP

_ck_quit_if_q() {
	[[ ${1:-} == [qQ]* ]] && _ck_stop
	return 0
}

# ── Steps ────────────────────────────────────────────────────────────
_ck_order=()
declare -A _ck_result=() _ck_note=() _ck_boxes=() _ck_title=()
_ck_cur=
_ck_failed=0
_ck_eyes=0
_ck_skipping=0
_ck_skip_why=
_ck_reason=
# _ck_proved is 1 once the open step holds a check (expect, eventually,
# ask): a step with none, only run or show, proves nothing and fails.
_ck_proved=0
_ck_default_box=

_ck_add_boxes() { # _ck_add_boxes <id> <box list>
	local b
	for b in ${2//,/ }; do
		[[ " ${_ck_boxes[$1]:-} " == *" $b "* ]] || _ck_boxes[$1]="${_ck_boxes[$1]:+${_ck_boxes[$1]} }$b"
	done
}

_ck_fail() {
	if [ -z "$_ck_cur" ]; then
		_ck_loose+=("$1")
		return
	fi
	_ck_failed=1
	[ -n "$_ck_reason" ] || _ck_reason=$1
}

# _ck_close records the open step's verdict. A repeated id merges: fail wins,
# then skip, then needs-eyes, then pass. A step that held no check fails.
_ck_close() {
	[ -n "$_ck_cur" ] || return 0
	local id=$_ck_cur verdict note=
	if [ "$_ck_failed" = 0 ] && [ "$_ck_skipping" = 0 ] && [ "$_ck_proved" = 0 ]; then
		echo "  ${_ck_r}✗ step proves nothing${_ck_0} ${_ck_d}(no expect, eventually or ask)${_ck_0}"
		_ck_fail "step proves nothing (no expect, eventually or ask)"
	fi
	if [ "$_ck_failed" = 1 ]; then
		verdict=fail note=$_ck_reason
	elif [ "$_ck_skipping" = 1 ]; then
		verdict=skip note=$_ck_skip_why
	elif [ "$_ck_eyes" = 1 ]; then
		verdict=eyes note="needs your eyes"
	else
		verdict=pass
	fi
	local prev=${_ck_result[$id]:-}
	if [ -z "$prev" ] || [ "$verdict" = fail ] || { [ "$verdict" = skip ] && [ "$prev" != fail ]; } ||
		{ [ "$verdict" = eyes ] && [ "$prev" = pass ]; }; then
		_ck_result[$id]=$verdict
		_ck_note[$id]=$note
	fi
	case "$verdict" in
	pass) echo "  ${_ck_g}${_ck_b}$id passed${_ck_0}" ;;
	fail) echo "  ${_ck_r}${_ck_b}$id failed${_ck_0}: $note" ;;
	skip) echo "  ${_ck_y}${_ck_b}$id skipped${_ck_0}: $note" ;;
	eyes) echo "  ${_ck_y}${_ck_b}$id machine checks passed${_ck_0}; the rest needs your eyes" ;;
	esac
	_ck_cur= _ck_skipping=0
	pause
}

checks_intro() {
	echo "${_ck_b}Manual checks for ${CHECKS_SLUG:-$CHECKS_NAME}${_ck_0} (${CHECKS_NAME})"
	local line
	for line in "$@"; do echo "$line"; done
	if [ "$CHECKS_MODE" = machine ]; then
		echo "${_ck_d}Machine run: machine checks only; questions are left for the owner and nothing is ticked.${_ck_0}"
	fi
	pause
}

step() {
	_ck_in_sub step
	_ck_close
	local id=${1:?step needs an id} title=${2:?step needs a title}
	shift 2
	local what='' why='' look='' exp='' real='' boxes=''
	while [ $# -gt 0 ]; do
		# shift 2 with one word left fails and shifts nothing: the loop
		# never ended.
		if [ $# -lt 2 ]; then
			echo "step $id: $1 needs a value" >&2
			exit 2
		fi
		case "$1" in
		--box) boxes="$boxes ${2:-}" ;;
		--what) what=${2:-} ;;
		--why) why=${2:-} ;;
		--look) look=${2:-} ;;
		--expect) exp=${2:-} ;;
		--touches-real) real=${2:-} ;;
		*)
			echo "step $id: unknown option $1" >&2
			exit 2
			;;
		esac
		shift 2
	done
	if [ -z "${_ck_title[$id]:-}" ]; then
		_ck_order+=("$id")
		_ck_title[$id]=$title
	fi
	_ck_add_boxes "$id" "${boxes:-${_ck_default_box:-$id}}"
	_ck_opened=$((_ck_opened + 1))
	_ck_cur=$id _ck_failed=0 _ck_eyes=0 _ck_skipping=0 _ck_skip_why='' _ck_reason='' _ck_proved=0
	# A new step reads only its own run: the last step's $out and $code go.
	out='' code=''

	echo
	echo "${_ck_b}${_ck_c}━━ $id · $title ━━${_ck_0}  ${_ck_d}(box ${_ck_boxes[$id]// /, })${_ck_0}"
	[ -n "$what" ] && echo "  ${_ck_b}What:${_ck_0}    $what"
	[ -n "$why" ] && echo "  ${_ck_b}Why:${_ck_0}     $why"
	[ -n "$look" ] && echo "  ${_ck_b}Look at:${_ck_0} $look"
	[ -n "$exp" ] && echo "  ${_ck_b}Expect:${_ck_0}  $exp"
	if [ -n "$real" ]; then
		echo "  ${_ck_y}${_ck_b}Touches your real environment:${_ck_0} $real"
		if [ "$CHECKS_MODE" = machine ]; then
			skip "touches your real environment; run it from a terminal"
			return 1
		fi
		local answer
		read -r -p "  Run this step? It creates the above and removes it at the end [y/N, q stops] " answer
		_ck_quit_if_q "$answer"
		if [[ $answer != [yY]* ]]; then
			skip "you chose not to run it"
			return 1
		fi
	fi
	echo
	return 0
}

checks_default_box() {
	_ck_in_sub checks_default_box
	_ck_default_box="$*"
}

step_active() {
	[ -n "$_ck_cur" ] && [ "$_ck_skipping" = 0 ]
}

step_end() {
	_ck_in_sub step_end
	_ck_close
}

skip() {
	_ck_in_sub skip
	[ -n "$_ck_cur" ] || return 1
	_ck_skipping=1
	_ck_skip_why=${1:-skipped}
	return 1
}

# _ck_words prints a command the way you would type it: plain words as they
# are, others in single quotes.
_ck_words() {
	local a sep='' s=''
	for a in "$@"; do
		if [[ $a =~ ^[A-Za-z0-9_./:=@%+,-]+$ ]]; then
			s+="$sep$a"
		else
			s+="$sep'${a//\'/\'\\\'\'}'"
		fi
		sep=' '
	done
	printf '%s' "$s"
}

# run returns its command's exit code, so $? after it is that code; a check
# script never sets -e, so a failing command stops nothing.
run() {
	[ "$_ck_skipping" = 1 ] && return 0
	if [ $# = 0 ] || [ -z "$1" ]; then
		out='' code=''
		echo "  ${_ck_r}✗ run needs a command${_ck_0}"
		_ck_fail "run needs a command"
		return 2
	fi
	echo "${_ck_d}\$ $(_ck_words "$@")${_ck_0}"
	out=$("$@" 2>&1)
	code=$?
	[ -n "$out" ] && printf '%s\n' "$out" | sed 's/^/    /'
	echo "${_ck_d}  (exit $code)${_ck_0}"
	return "$code"
}

# _ck_rc sets $? to its argument: expect and eventually give <cond> the exit
# code of the caller's last command, which their own tests overwrite.
# <cond> runs in a subshell, so an exit in it (a loop's exit 1 / exit 0) is
# its verdict instead of ending the script with later steps never run.
_ck_rc() { return "$1"; }

# _ck_cond <last exit code> <cond> runs a condition: in a subshell, under
# pipefail, $? set to the caller's last exit code.
_ck_cond() {
	(
		set -o pipefail
		_ck_rc "$1"
		eval "$2"
	)
}

# _ck_lint <cond> prints why <cond> can pass without checking anything, or
# nothing: an unquoted $out or $code in a [ ] test word-splits ([ -n $out ]
# with an empty $out is [ -n ], true), and ! is_worker is true when issue-cli
# couldn't answer. Quoted text and [[ ]] tests are left out first; $code
# before a comparison ([ $code = 0 ]) fails loudly when empty, so it stays.
_ck_lint() {
	local s=$1 pre rest inner bad=''
	while [[ $s =~ ^(.*)\'[^\']*\'(.*)$ ]]; do s="${BASH_REMATCH[1]} ${BASH_REMATCH[2]}"; done
	while [[ $s =~ ^(.*)\"[^\"]*\"(.*)$ ]]; do s="${BASH_REMATCH[1]} ${BASH_REMATCH[2]}"; done
	while [[ $s == *'[['*']]'* ]]; do
		pre=${s%%'[['*}
		rest=${s#*'[['}
		s="$pre ${rest#*']]'}"
	done
	if [[ $s =~ (^|[^[:alnum:]_])![[:space:]]+is_worker([^[:alnum:]_]|$) ]]; then
		echo "write is_not_worker, not ! is_worker (true when issue-cli couldn't answer)"
		return
	fi
	rest=$s
	while [[ $rest == *'[ '*' ]'* ]]; do
		rest=${rest#*'[ '}
		inner=" ${rest%%' ]'*} "
		rest=${rest#*' ]'}
		# $code then a comparison operator is fine; any other bare use is not.
		inner=$(sed -E 's/\$\{?code\}?[[:space:]]+(=|==|!=|-eq|-ne|-lt|-le|-gt|-ge)[[:space:]]/ /g' <<< "$inner")
		if [[ $inner =~ \$\{?(out|code)\}?([^[:alnum:]_]|$) ]]; then
			bad=1
			break
		fi
	done
	[ -z "$bad" ] || echo 'quote $out and $code inside [ ]: [ -n "$out" ], or use [[ ]]'
}

expect() {
	local _ck_last=$? _ck_why
	_ck_in_sub expect
	[ "$_ck_skipping" = 1 ] && return 0
	if [[ -z ${1//[[:space:]]/} ]]; then
		_ck_proved=1
		echo "  ${_ck_r}✗ ${2:+$2: }expect needs a condition${_ck_0}"
		_ck_fail "expect needs a condition"
		return 1
	fi
	_ck_proved=1
	_ck_why=$(_ck_lint "$1")
	if [ -n "$_ck_why" ]; then
		echo "  ${_ck_r}✗ ${2:+$2: }$_ck_why${_ck_0}"
		_ck_fail "$_ck_why"
		return 1
	fi
	if _ck_cond "$_ck_last" "$1"; then
		echo "  ${_ck_g}✓ $2${_ck_0}"
		return 0
	fi
	echo "  ${_ck_r}✗ $2${_ck_0}"
	_ck_fail "$2"
	return 1
}

# _ck_tries prints how many 0.2 s tries [seconds] gives: whole or decimal
# seconds (0.2, 1.5), rounded up, at least one; anything else returns 1.
_ck_tries() {
	[[ $1 =~ [0-9] ]] && [[ $1 =~ ^([0-9]*)(\.([0-9]*))?$ ]] || return 1
	local whole=${BASH_REMATCH[1]:-0} frac=${BASH_REMATCH[3]}000
	local tries=$((10#$whole * 5 + (10#${frac:0:3} * 5 + 999) / 1000))
	echo $((tries > 0 ? tries : 1))
}

eventually() {
	local _ck_last=$?
	_ck_in_sub eventually
	[ "$_ck_skipping" = 1 ] && return 0
	local tries
	if ! tries=$(_ck_tries "${3:-10}"); then
		echo "  ${_ck_r}✗ $2${_ck_0}"
		_ck_fail "eventually: seconds must be a number like 10 or 0.5, not '$3'"
		return 1
	fi
	# A condition expect refuses fails now, not after the wait.
	[ -n "$(_ck_lint "$1")" ] && tries=0
	while [ "$tries" -gt 0 ]; do
		_ck_cond "$_ck_last" "$1" && break
		sleep 0.2
		tries=$((tries - 1))
	done
	_ck_rc "$_ck_last"
	expect "$1" "$2"
}

ask() {
	_ck_in_sub ask
	[ "$_ck_skipping" = 1 ] && return 0
	_ck_proved=1
	if [ "$CHECKS_MODE" = machine ]; then
		echo "  ${_ck_y}? $1${_ck_0} ${_ck_d}(needs your eyes)${_ck_0}"
		_ck_eyes=1
		return 0
	fi
	local answer
	read -r -p "  $1 [y/n, q stops] " answer
	_ck_quit_if_q "$answer"
	[[ $answer == [yY]* ]] && return 0
	_ck_fail "you answered no: $1"
	return 1
}

pause() {
	[ "$CHECKS_MODE" = owner ] && [ -z "${_ck_pause_off:-}" ] || return 0
	local answer
	read -r -p "${_ck_d}  Enter to continue, q to stop…${_ck_0}" answer
	_ck_quit_if_q "$answer"
}

keep() {
	local src=${1:?keep needs a file} dir="$CHECKS_ROOT/.agent-logs/checks/$CHECKS_NAME/files"
	kept=$src
	if [ ! -f "$src" ] || ! mkdir -p "$dir" 2> /dev/null; then
		echo "  ${_ck_y}keep: can't keep $src${_ck_0}"
		return 1
	fi
	kept="$dir/$(date -u +%Y%m%dT%H%M%SZ)-${2:-$(basename "$src")}"
	cp -- "$src" "$kept" || return 1
	echo "  Kept $kept"
}

show() {
	[ "$_ck_skipping" = 1 ] && return 0
	local file=${1:-} opener=
	if [ -z "$file" ] || [ ! -f "$file" ]; then
		echo "  ${_ck_r}✗ show: no file ${file:-(none given)}${_ck_0}"
		_ck_fail "show: no file ${file:-(none given)}"
		return 1
	fi
	keep "$file" > /dev/null && file=$kept
	if [ "$CHECKS_MODE" = owner ]; then
		if [ "$(uname)" = Darwin ] && command -v open > /dev/null; then
			opener=open
		elif [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ] && command -v xdg-open > /dev/null; then
			opener=xdg-open
		fi
	fi
	if [ -n "$opener" ]; then
		"$opener" "$file" > /dev/null 2>&1 &
		echo "  Opened $file"
	else
		echo "  Look at $file"
	fi
}
