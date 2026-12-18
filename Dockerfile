# syntax=docker/dockerfile:1.7

FROM oven/bun:1.3.14-alpine AS bun-toolchain
FROM node:24-alpine AS web-build
COPY --from=bun-toolchain /usr/local/bin/bun /usr/local/bin/bun
WORKDIR /src
COPY package.json bun.lock ./
COPY frontend/package.json ./frontend/package.json
RUN bun install --frozen-lockfile
COPY frontend/ ./frontend/
WORKDIR /src/frontend
RUN bun run build

FROM golang:1.26-alpine AS go-build
ARG VERSION=dev
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
COPY --from=web-build /src/frontend/dist ./internal/webui/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/mergequeue ./cmd/mergequeue

FROM gcr.io/distroless/static-debian12:nonroot
ARG VCS_REF=unknown
ARG VERSION=dev
LABEL org.opencontainers.image.source="https://github.com/GeWuYou/gitea-merge-queue" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.licenses="MIT"
COPY --from=go-build /out/mergequeue /mergequeue
EXPOSE 8090
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/mergequeue", "--healthcheck"]
ENTRYPOINT ["/mergequeue"]
