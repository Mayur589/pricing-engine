# pricing-engine

Build the bond pricing CLI with Go 1.27. The verified release and benchmark toolchain is Go 1.27.0. The CLI reads local JSON files and uses a standalone binary.

```sh
mkdir -p bin
CGO_ENABLED=0 go build -trimpath -o bin/bond-engine ./cmd/bond-engine
```

On Windows, use `bin/bond-engine.exe` as the output name.

From the repository root, validate the fixture data and run the curve pricing example.

```sh
./bin/bond-engine validate --calendars fixtures/v1/calendars.json \
  --terms fixtures/v1/terms.json --market fixtures/v1/market.json

./bin/bond-engine run --calendars fixtures/v1/calendars.json \
  --terms fixtures/v1/terms.json --market fixtures/v1/market.json \
  --request fixtures/v1/curve-price.json
```

Use `schedule.json`, `cashflows.json`, `yield-price.json`, or `solve-yield.json`
in the same directory to try the other bond operations. Those four examples can
run without `--market`. Demand examples only need their request files.

```sh
./bin/bond-engine run --request fixtures/v1/demand-arc.json
./bin/bond-engine run --request fixtures/v1/demand-model.json
```

Run the JSONL example with four workers. Batch writes one response per physical
line, including blank lines, in input order and continues after any request error.

```sh
./bin/bond-engine batch --calendars fixtures/v1/calendars.json \
  --terms fixtures/v1/terms.json --market fixtures/v1/market.json \
  --input fixtures/v1/requests.jsonl --workers 4
```

Choose 1–32 workers. The default is one worker. Each batch row can contain up to
1 MiB, excluding its LF or CRLF delimiter.

`validate` is silent on success. `run` writes one JSON response to stdout.
Exit codes are `0` for success, `1` for a request error, and `2` for usage,
startup data, or I/O errors. Check the [v1 schemas](schemas/v1) for the JSON shapes.

See the [pricing conventions](docs/conventions.md), [offline replay and release checks](docs/release.md), and [performance results](docs/performance.md).
