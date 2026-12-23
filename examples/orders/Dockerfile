FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY sdk ./sdk
COPY examples/orders ./examples/orders
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -o /orders ./examples/orders

FROM scratch
COPY --from=build /orders /orders
USER 10001
ENTRYPOINT ["/orders"]
