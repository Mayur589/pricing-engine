# Release verification and offline replay

Use a clean checkout with Go **1.27.0**, Python **3.13**, a C compiler for Go's race detector, and the `fr_FR.UTF-8` locale. The exact Go release comes from `go.mod`. The command below first populates the dependency cache. The verifier then uses that cache with `GOPROXY=off`.

```sh
go mod download
bash tools/release/check.sh
```

The verifier checks dependency checksums, regenerates the independent fixture values in memory, runs `go vet`, the race suite and both seeded fuzz targets, and builds a standalone `bin/bond-engine`. It runs the Go oracle checks with `C`/UTC and `fr_FR.UTF-8`/America/New_York settings. The final checks verify deterministic CLI replay and the measured [throughput targets](performance.md).

## Replay a built binary

```sh
python3 tools/release/verify.py replay --engine ./bin/bond-engine
```

The mixed replay covers every operation and includes deliberate errors. It must return the same stdout bytes for 1, 4 and 8 workers in both locale and time zone combinations. Each row is also compared with a single request, omitting the batch line number. The printed SHA-256 must match the [fixture manifest](../fixtures/v1/replay.sha256). The mixed batch itself exits `1` because some requests are intentionally invalid. The replay verifier exits `0` when the expected results match.

Use the exact [fixture files](../fixtures/v1) for replay. Editing or reformatting a dataset changes the raw-byte digests carried in successful result metadata. The smaller [example batch](../fixtures/v1/requests.jsonl) in the README contains only successful requests.

## Release checklist

1. Run the [verification workflow](../.github/workflows/verify.yml) and require both native Linux `amd64` and `arm64` jobs and the replay comparison to pass. [GitHub-hosted runner documentation](https://docs.github.com/en/actions/reference/runners/github-hosted-runners)
2. Review the independent numerical checks and the [performance evidence](performance.md). Rerun the benchmarks if the release candidate changes the measured path or the pinned Go toolchain.
3. Use the verified architecture-specific archives and their SHA-256 files from the passing workflow run. Each archive contains the standalone executable. Publication is a separate action after those checks pass.
