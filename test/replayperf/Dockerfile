FROM rust:1.100.1-bookworm AS native
COPY test/replayperf/count.rs /count.rs
RUN rustc --edition=2024 -O --crate-type staticlib /count.rs -o /libcount.a

FROM golang:1.27.5-bookworm
WORKDIR /bench
COPY sdk/go.mod sdk/go.sum ./
RUN go mod download
COPY sdk/ ./
COPY test/replayperf/candidate.go.in candidate.go
COPY test/replayperf/candidate_test.go.in candidate_test.go
RUN CGO_ENABLED=0 go test -run '^TestDecodeLargeWorkflowTask$' .
COPY --from=native /libcount.a /bench/libcount.a
COPY test/replayperf/native.go.in native.go
COPY test/replayperf/compare.go.in compare_test.go
RUN go test -c -o /bench/perf .
ENTRYPOINT ["/bench/perf","-test.run=^$","-test.bench=^BenchmarkPollDecode$","-test.benchmem"]
CMD ["-test.count=5","-test.benchtime=300ms"]
