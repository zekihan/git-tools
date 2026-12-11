ARG GO_IMAGE=golang:1.27.5-alpine3.24@sha256:73ccbb50bd7aee45389a12248d61e76f144a841429551fd6208201b535b09868
ARG RUNTIME_IMAGE=alpine:3.25.0@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
FROM ${GO_IMAGE} AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=2.1.0
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY *.go ./
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -X main.version=${VERSION#v}" -o /out/git-tools .

FROM ${RUNTIME_IMAGE}
RUN apk add --no-cache ca-certificates git openssh-client tini \
    && addgroup -g 65532 git-tools \
    && adduser -D -u 65532 -G git-tools -h /home/git-tools git-tools \
    && install -d -o 65532 -g 65532 /work
COPY --from=build /out/git-tools /usr/local/bin/git-tools
USER 65532:65532
WORKDIR /work
# Git detaches auto-maintenance after fetches; tini reaps those orphans.
ENTRYPOINT ["/sbin/tini", "--", "git-tools"]
CMD ["help"]
LABEL org.opencontainers.image.source="https://github.com/zekihan/git-tools" \
      org.opencontainers.image.title="git-tools" \
      org.opencontainers.image.description="Git workflow utilities"
