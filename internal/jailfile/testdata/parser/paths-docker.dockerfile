FROM freebsd:14.5-RELEASE
WORKDIR /app
COPY ../up /abs
COPY /root a/../b .
WORKDIR /app/../../../x
