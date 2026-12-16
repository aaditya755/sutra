# Self-hosted server, console and optional example.
# Stage 1 builds the console (web/), stage 2 builds the Go binary with the console embedded.
FROM node:22-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY web/ ./
COPY docs/reference/http-api.md /docs/reference/http-api.md
RUN npm test && npm run build

FROM golang:1.26-alpine AS source
WORKDIR /src
COPY go.mod go.sum ./
COPY sdk/go.mod sdk/go.sum ./sdk/
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .

FROM source AS build
COPY --from=web /web/dist ./internal/ui/dist
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /out/sutra ./cmd/sutra

FROM source AS example
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go build -trimpath -o /out/hello ./examples/hello

FROM alpine:3.21 AS runtime
RUN apk upgrade --no-cache

FROM runtime AS hello
COPY --from=example /out/hello /hello
USER 10001
ENTRYPOINT ["/hello"]

FROM runtime AS server
ARG VERSION=dev
LABEL org.opencontainers.image.version=$VERSION org.opencontainers.image.licenses=Apache-2.0 \
  org.opencontainers.image.title=Sutra \
  org.opencontainers.image.description="Self-hosted durable workflow engine for Go, backed by PostgreSQL" \
  org.opencontainers.image.source=https://github.com/debrajrout/sutra \
  org.opencontainers.image.documentation=https://debrajrout.github.io/sutra/
RUN apk add --no-cache ca-certificates wget && adduser -D -u 10001 sutra
COPY --from=build /out/sutra /usr/local/bin/sutra
USER sutra
EXPOSE 7233
HEALTHCHECK --interval=5s --timeout=2s --retries=10 CMD wget -qO- http://127.0.0.1:7233/readyz || exit 1
ENTRYPOINT ["sutra"]
CMD ["server"]
