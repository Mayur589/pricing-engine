# Problem 1 — High-Precision Bond Pricing Engine

The engine prices fixed, floating, amortizing and zero-coupon bonds, computes yield and risk, and evaluates demand elasticity from local JSON data.

## Run the sample end to end

From the repository root, run **one command** with Go 1.27.0 and Make installed.

```sh
make run
```

This builds the executable using the checked-in dependencies and processes the three sample requests. It writes three JSON lines to stdout. The first reports `dirtyAmount` of `992.50000000` USD and `dirtyPer100` of `99.250000000000`.

On a Docker host, `make docker-run` builds and runs the same sample. The image pins the Go builder by digest, uses vendored dependencies, and runs a static non-root binary in a `scratch` image. The first image pull requires registry access. Sample evaluation runs with container networking disabled. [Docker Official Go image](https://hub.docker.com/_/golang)

## Architecture and inputs

```text
Terms + calendars + market snapshot → validation and contractual schedules
Request → settlement → entitled cash flows and accrual → price, yield or risk → JSON
JSONL input → bounded worker pool → ordered JSONL output
```

| Path | Role |
| --- | --- |
| `src/bond/` | Schedules, calendars, cash flows, pricing, risk and demand calculations |
| `src/internal/cli/` | Schema validation, request dispatch, ordered batch processing and response encoding |
| `src/cmd/bond-engine/` | Standalone CLI entry point |
| `tests/` | Black-box tests for generated bonds, numerical invariants and adversarial inputs |
| `fixtures/v1/`, `schemas/v1/` | Sample datasets and versioned input/output contracts |
| `vendor/`, `go.mod`, `go.sum` | Offline dependency sources and version pins |

Run `make test` for the race-enabled suite, including package-level unit tests and the evaluation tests. The race detector requires a C compiler. See the [conventions](docs/conventions.md), [release and replay checks](docs/release.md), and [benchmark results](docs/performance.md).

## Use your own data

After `make build`, use `run` for one request. The selected bond and curve must exist in the supplied term sheet and market snapshot.

```sh
./bin/bond-engine run --calendars fixtures/v1/calendars.json \
  --terms fixtures/v1/terms.json --market fixtures/v1/market.json \
  --request fixtures/v1/curve-price.json
```

Use `validate` with the same dataset flags to check the files before pricing. To process your own JSONL, use `batch --input path/to/requests.jsonl --workers 4` and the dataset flags. Batch writes one response per physical line in input order. Exit codes are `0` for success, `1` for request or row errors, and `2` for usage, startup data or I/O failures.

The checked-in [technical write-up](SUBMISSION.md) carries a field for the confirmed evaluation SHA. If the submission portal accepts the report separately, `bash tools/release/submission-report.sh <sha>` prints the report from that commit with its full SHA filled in.
