# Order API and worker

[Run the walkthrough](../../docs/guides/service-integration.md#run-the-example) with a local Sutra server, Go 1.26 and curl. The API listens on 127.0.0.1:8088 without authentication. Use synthetic orders only.

- [main.go](main.go) starts either the HTTP API or a long-running worker.
- [workflow.go](workflow.go) waits for approval, cancellation or a timer and simulates shipping.
- [main_test.go](main_test.go) checks duplicate starts, recovery, replay and cancellation. [Run the tests](../../docs/guides/service-integration.md#test-and-troubleshoot).

[Use your own service](../../docs/guides/service-integration.md#use-your-own-service) · [Feature guide](../../docs/guides/service-integration.md#feature-guide)
