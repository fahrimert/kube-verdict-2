# The binary is built by 'make operator-image'; the build context holds only it.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY operator /operator
USER 65532:65532
ENTRYPOINT ["/operator"]
