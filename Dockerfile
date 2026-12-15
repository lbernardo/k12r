# Build the web console
FROM --platform=$BUILDPLATFORM node:26-alpine AS web
WORKDIR /web
# node 25+ no longer ships corepack/yarn; install the version the lockfile was written with.
RUN npm install -g yarn@1.22.22
COPY web/package.json web/yarn.lock web/.nvmrc ./
COPY web/scripts ./scripts
RUN yarn install --frozen-lockfile
COPY web/ ./
RUN yarn build

# Build the manager and agent binaries. The stage always runs on the build
# platform and cross-compiles with GOOS/GOARCH, so multi-arch builds do not
# go through QEMU emulation.
FROM --platform=$BUILDPLATFORM golang:1.26 AS builder
ARG TARGETOS
ARG TARGETARCH

WORKDIR /workspace
# Copy the Go Modules manifests
COPY go.mod go.mod
COPY go.sum go.sum
# cache deps before building and copying source so that we don't need to re-download as much
# and so that source changes don't invalidate our downloaded layer
RUN --mount=type=cache,target=/go/pkg/mod go mod download

# Copy the Go source (relies on .dockerignore to filter)
COPY . .
# The console is embedded by the web package.
COPY --from=web /web/dist ./web/dist

# Build
# the GOARCH has no default value to allow the binary to be built according to the host where the command
# was called. For example, if we call make docker-build in a local env which has the Apple Silicon M1 SO
# the docker BUILDPLATFORM arg will be linux/arm64 when for Apple x86 it will be linux/amd64. Therefore,
# by leaving it empty we can ensure that the container and binary shipped on it will have the same platform.
# Both binaries are built in one invocation so the shared packages compile once.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} \
    go build -o /out/ ./cmd/k12r-manager ./cmd/k12r-agent

# Use distroless as minimal base image to package the manager and agent binaries (the k12r CLI is installed separately)
# Refer to https://github.com/GoogleContainerTools/distroless for more details
FROM gcr.io/distroless/static:nonroot
WORKDIR /
COPY --from=builder /out/k12r-manager /out/k12r-agent ./
USER 65532:65532

ENTRYPOINT ["/k12r-manager"]
