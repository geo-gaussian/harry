#!/bin/sh
set -eu

out=""
method="GET"
data=""
url=""
while [ $# -gt 0 ]; do
	case "$1" in
	-o)
		out=$2
		shift 2
		;;
	-w)
		shift 2
		;;
	-X)
		method=$2
		shift 2
		;;
	-H)
		shift 2
		;;
	-d)
		data=$2
		shift 2
		;;
	-sS)
		shift
		;;
	*)
		url=$1
		shift
		;;
	esac
done

dir=${FAKE_CURL_DIR:?}
count_file="$dir/count"
count=0
if [ -f "$count_file" ]; then
	count=$(cat "$count_file")
fi
count=$((count + 1))
printf '%s\n' "$count" >"$count_file"
printf '%s\t%s\t%s\n' "$method" "$url" "$data" >>"$dir/calls"
if [ -f "$dir/fail.$count" ]; then
	exit "$(cat "$dir/fail.$count")"
fi
status=200
if [ -f "$dir/status.$count" ]; then
	status=$(cat "$dir/status.$count")
fi
if [ -n "$out" ]; then
	if [ -f "$dir/response.$count" ]; then
		cp "$dir/response.$count" "$out"
	else
		: >"$out"
	fi
fi
printf '%s' "$status"
