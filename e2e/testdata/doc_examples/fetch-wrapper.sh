#!/bin/sh
attempt=1
while [ "$attempt" -le 5 ]; do
	if /usr/bin/fetch "$@"; then
		exit 0
	fi
	attempt=$((attempt + 1))
	sleep 1
done
exit 1
