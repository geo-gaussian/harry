#!/bin/sh
set -eu
mkdir -p /opt/app/sub
printf 'added\n' > /opt/app/added.txt
chmod 0644 /opt/app/added.txt
printf 'nested\n' > /opt/app/sub/nested.txt
chmod 0600 /opt/app/sub/nested.txt
ln -s added.txt /opt/app/link
printf 'app:x:1000:1001::/home/app:/bin/sh\n' >> /etc/passwd
rm -f /bin/echo
printf 'volume-only\n' > /data/volume.txt
printf 'bind-only\n' > /bind/bind.txt
