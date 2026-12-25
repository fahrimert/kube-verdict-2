# The binary is built by 'make demo-image'; the build context holds only it.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY demo /demo
# 'make demo-image' also builds a variant that runs as root.
ARG UID=65532
USER ${UID}:${UID}
EXPOSE 8080
ENTRYPOINT ["/demo"]
