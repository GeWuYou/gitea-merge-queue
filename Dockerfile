# syntax=docker/dockerfile:1.7

FROM --platform=$BUILDPLATFORM oven/bun:1.3.14-alpine AS web-build
WORKDIR /src
COPY package.json bun.lock ./
COPY frontend/package.json ./frontend/package.json
RUN --mount=type=cache,target=/root/.bun/install/cache bun install --frozen-lockfile
COPY frontend/ ./frontend/
WORKDIR /src/frontend
RUN bun run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-build
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
ARG VCS_REF=unknown
ARG BUILD_TIME=unknown
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY backend/ ./
COPY --from=web-build /src/frontend/dist ./internal/webui/dist
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X main.gitCommit=${VCS_REF} -X main.buildTime=${BUILD_TIME}" \
    -o /out/mergeraild ./cmd/mergeraild

FROM alpine:3.25
RUN apk upgrade --no-cache \
    && apk add --no-cache git ca-certificates tzdata \
    && addgroup -g 65532 -S nonroot \
    && adduser -u 65532 -S -G nonroot -h /home/nonroot nonroot
ARG VCS_REF=unknown
ARG VERSION=dev
LABEL org.opencontainers.image.source="https://github.com/GeWuYou/mergerail" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.licenses="MIT"
COPY --from=go-build /out/mergeraild /mergeraild
EXPOSE 8090
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/mergeraild", "--healthcheck"]
ENTRYPOINT ["/mergeraild"]
