#!/bin/sh
while true; do
  printf 'HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok' | /usr/bin/nc -4 -l 80
done
