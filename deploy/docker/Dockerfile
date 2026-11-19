# Local / test image of the sutra server (the production image lives in deployment/sutra).
# Stage 1 builds the console (web/), stage 2 builds the Go binary with the console embedded.
FROM node:22-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY sdk/go.mod sdk/go.sum ./sdk/
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /web/dist ./internal/ui/dist
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/sutra ./cmd/sutra

FROM alpine:3.21
RUN apk add --no-cache ca-certificates wget && adduser -D -u 10001 sutra
COPY --from=build /out/sutra /usr/local/bin/sutra
USER sutra
EXPOSE 7233
HEALTHCHECK --interval=5s --timeout=2s --retries=10 CMD wget -qO- http://127.0.0.1:7233/readyz || exit 1
ENTRYPOINT ["sutra"]
CMD ["server"]
