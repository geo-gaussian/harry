# syntax=docker/dockerfile:1
# check=skip=all

FROM freebsd:14.5-RELEASE
RUN echo one \
# an ignored comment inside the continuation

  two \
three
RUN echo ends with escaped backslash \\
