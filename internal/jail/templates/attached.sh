#!/bin/sh
exec </dev/null >/dev/null 2>&1
/usr/sbin/daemon -f /bin/sh -c 'while :; do sleep 3600; done'
