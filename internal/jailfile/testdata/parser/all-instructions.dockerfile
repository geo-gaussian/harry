# comment
FROM freebsd:14.5-RELEASE
ENV A=1 B="two words"
ENV LEGACY legacy value
RUN echo hi $HOME
RUN ["echo", "hi"]
COPY --chown=root:wheel --chmod=644 --exclude=*.tmp --exclude=build/ src/a "dest dir" /app/
ADD --chmod=u+x archive.tar.gz /data/
EXPOSE 80 53/UDP
WORKDIR /app
WORKDIR sub
USER 1000:1000
SHELL ["/bin/sh", "-c"]
LABEL "com.example.name"="demo" org.opencontainers.image.title=Demo
MAINTAINER Jane Doe <jane@example.com>
ENTRYPOINT ["/init"]
CMD echo hi
VOLUME /data
STOPSIGNAL SIGTERM
HEALTHCHECK NONE
