# shellcheck shell=bash
# lib.sh's part (lib.sh sources it, issue-cli inlines it): expect's lint,
# _ck_lint, which fails a condition that can pass without checking anything.

# _ck_unquoted <text> prints <text> with each quoted string blanked, read
# left to right as the shell does: '...', and "..." with any $( ) inside it,
# whose own quotes nest, so [ "$(grep -c x <<< "$out")" = 1 ] is one string
# (pairing quotes two by two took the inner " for its end). The _ck_skip_*
# helpers move the caller's $i past what they read in $s.
_ck_unquoted() {
	local s=$1 res='' c i=0 n=${#1}
	while ((i < n)); do
		c=${s:i:1}
		case $c in
		\\) res+=${s:i:2} i=$((i + 2)) ;;
		\') _ck_skip_single; res+=' ' ;;
		\") _ck_skip_double; res+=' ' ;;
		*) res+=$c i=$((i + 1)) ;;
		esac
	done
	printf '%s' "$res"
}

_ck_skip_single() {
	local rest=${s:i+1}
	if [[ $rest == *\'* ]]; then
		rest=${rest%%\'*}
		i=$((i + ${#rest} + 2))
	else
		i=$n
	fi
}

_ck_skip_double() {
	i=$((i + 1))
	while ((i < n)); do
		case ${s:i:1} in
		\\) i=$((i + 2)) ;;
		\") i=$((i + 1)); return ;;
		\$) if [ "${s:i+1:1}" = '(' ]; then i=$((i + 2)); _ck_skip_sub; else i=$((i + 1)); fi ;;
		*) i=$((i + 1)) ;;
		esac
	done
}

# _ck_skip_sub reads a $( ) from just after its "(" to just past its ")".
_ck_skip_sub() {
	local depth=1
	while ((i < n)); do
		case ${s:i:1} in
		\\) i=$((i + 2)) ;;
		\') _ck_skip_single ;;
		\") _ck_skip_double ;;
		\() depth=$((depth + 1)) i=$((i + 1)) ;;
		\)) depth=$((depth - 1)) i=$((i + 1)); ((depth == 0)) && return ;;
		*) i=$((i + 1)) ;;
		esac
	done
}

# _ck_lint <cond> prints why <cond> can pass without checking anything, or
# nothing: an unquoted $out or $code in a [ ] test word-splits ([ -n $out ]
# with an empty $out is [ -n ], true), and ! is_worker is true when issue-cli
# couldn't answer. Quoted text and [[ ]] tests are left out first; $code
# before a comparison ([ $code = 0 ]) fails loudly when empty, so it stays.
_ck_lint() {
	local s pre rest inner bad=''
	s=$(_ck_unquoted "$1")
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
