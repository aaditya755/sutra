FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd ./cmd
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build CGO_ENABLED=0 go build -trimpath -o /sutra-mcp ./cmd/sutra-mcp

FROM scratch
LABEL io.modelcontextprotocol.server.name="io.github.debrajrout/sutra" \
      org.opencontainers.image.source="https://github.com/debrajrout/sutra"
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /sutra-mcp /
USER 65532:65532
ENTRYPOINT ["/sutra-mcp"]
