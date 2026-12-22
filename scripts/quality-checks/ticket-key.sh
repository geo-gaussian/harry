#!/bin/sh

# Shared ticket-key loading and identifier helpers for quality checks.
#
# Source this file from a quality-check script, then call ticket_key_load to
# read <repository>/.specify/project.yaml. The key must match
# [A-Z][A-Z0-9]{1,5}. Ticket identifiers are <key>-<NNN>, where NNN is the
# repository issue number padded to at least three digits with leading zeroes.

ticket_key_root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)

ticket_key_error() {
	printf 'ticket-key: %s must contain one ticket-key matching [A-Z][A-Z0-9]{1,5}\n' "$1" >&2
	exit 2
}

ticket_key_load() {
	ticket_key_file=${1:-"$ticket_key_root/.specify/project.yaml"}
	[ -f "$ticket_key_file" ] || {
		printf 'ticket-key: missing %s\n' "$ticket_key_file" >&2
		exit 2
	}
	ticket_key=$(awk '$1 == "ticket-key:" { print $2 }' "$ticket_key_file")
	case "$ticket_key" in
	[A-Z]*) ;;
	*) ticket_key_error "$ticket_key_file" ;;
	esac
	case "$ticket_key" in
	*[!A-Z0-9]*) ticket_key_error "$ticket_key_file" ;;
	esac
	if [ "${#ticket_key}" -lt 2 ] || [ "${#ticket_key}" -gt 6 ]; then
		ticket_key_error "$ticket_key_file"
	fi
}

# Print the canonical identifier for a decimal issue number.
ticket_key_identifier() {
	number=${1:-}
	case "$number" in
	'' | *[!0-9]*) return 1 ;;
	esac
	padded=$number
	while [ "${#padded}" -lt 3 ]; do
		padded=0$padded
	done
	printf '%s-%s\n' "$ticket_key" "$padded"
}

# Print the unpadded issue number when $1 is a canonical
# "<ticket-key>-<NNN>: <phrase>" title; return 1 otherwise.
ticket_key_title_number() {
	title=${1:-}
	prefix="$ticket_key-"
	case "$title" in
	"$prefix"*) ;;
	*) return 1 ;;
	esac
	remainder=${title#"$prefix"}
	case "$remainder" in
	*": "*) ;;
	*) return 1 ;;
	esac
	number_part=${remainder%%: *}
	case "$number_part" in
	'' | *[!0-9]*) return 1 ;;
	esac
	if [ "${#number_part}" -lt 3 ]; then
		return 1
	fi
	case "$number_part" in
	0*)
		if [ "${#number_part}" -ne 3 ] || [ "$number_part" = "000" ]; then
			return 1
		fi
		;;
	esac
	phrase=${remainder#*: }
	case "$phrase" in
	*[![:space:]]*) ;;
	*) return 1 ;;
	esac
	number=$number_part
	while :; do
		case "$number" in
		0?*) number=${number#0} ;;
		*) break ;;
		esac
	done
	printf '%s\n' "$number"
}
