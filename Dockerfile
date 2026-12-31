# Packages the released Linux binaries; it does not compile anything. The build
# context is a directory holding amd64/plugit, arm64/plugit and LICENSE, which
# .github/workflows/docker.yml fills from a checked GitHub release.
# distroless/static: CA certificates and a non-root user, no shell.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
ARG TARGETARCH
COPY LICENSE /LICENSE
COPY --chmod=0755 ${TARGETARCH}/plugit /usr/local/bin/plugit
ENTRYPOINT ["/usr/local/bin/plugit"]
