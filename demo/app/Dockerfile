# The build context is prepared by 'make demo-image'; it holds the binary and an
# empty directory.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS base
COPY demo /demo
# 'make demo-image' also builds a variant that runs as root.
ARG UID=65532
USER ${UID}:${UID}
EXPOSE 8080
ENTRYPOINT ["/demo"]

# This variant writes to a directory that no manifest mentions.
FROM base AS v2
COPY --chown=65532:65532 empty /var/cache/demo
ENV DEMO_DIR=/var/cache/demo

FROM base
