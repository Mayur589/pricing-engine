# Step 36 prepared calculations

Step 35 identified discount-factor interpolation as the largest source of allocation churn. Step 36 reuses factors and settlement cash flows while keeping the same decimal precision, rounding, and operation order. See the [Step 35 baseline](step35.md) and the [benchmark instructions](../../tools/benchmark/README.md).

- A market snapshot owns its copied curve nodes and computes each node's logarithm on first use. It keeps up to 4,096 interpolated factors across its curves, keyed by curve and date. Exact-node factors come from the stored curve, and the public lookup returns a copy.
- The CLI reuses the schedules prepared during term loading. A batch can retain up to 1,024 successful settlement cash-flow results keyed by bond and settlement date. Results with space for more than 64 events are computed on demand. The batch owns the cache for its loaded term, calendar, and market data, so a new dataset load creates a new cache even when every dataset ID is reused.

Both caches evict in insertion order. Pricing options such as spread or yield are applied to the cached inputs for each request.

## Kernel results

Same Apple M3 Pro, Go 1.27.0, workload, and commands as Step 35. These are medians of five runs. Four-worker rows use `RunParallel` with `GOMAXPROCS=4`. [Raw Go benchmark output](step36-kernel.txt)

| Workload | Step 35 ops/s | Step 36 ops/s | Step 35 B/op | Step 36 B/op | Step 35 allocs/op | Step 36 allocs/op |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Warm zero-spread curve, serial | 1,765 | 26,267 | 492,998 | 34,410 | 10,131 | 735 |
| Warm zero-spread curve, four workers | 6,412 | 94,206 | 492,862 | 34,410 | 10,128 | 735 |
| Warm nonzero-spread curve, four workers | 3,060 | 5,394 | 1,032,494 | 573,964 | 21,151 | 11,756 |

The four-worker zero-spread kernel passed the 50,000 prices/s target. The curve interpolation benchmark repeatedly visits the same five dates, so its Step 36 result measures warm factor lookups.

## End-to-end JSONL results

Each run processed 100,000 rows with four workers and zero row errors. The benchmark input hashes matched Step 35. [Raw CLI measurements](step36-cli.json)

| Spread | Step 35 rows/s | Step 36 rows/s | Step 35 p50 / p99 | Step 36 p50 / p99 | Step 35 peak RSS | Step 36 peak RSS |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Zero | 5,287 | 35,278 | 84.24 / 128.45 ms | 11.80 / 92.72 ms | 106.84 MiB | 134.92 MiB |
| Nonzero grid | 2,980 | 5,181 | 160.04 / 192.10 ms | 93.80 / 137.13 ms | 107.92 MiB | 141.81 MiB |

The zero-spread CLI passed the 8,000 rows/s target. In separate zero-spread profiling runs, allocated bytes fell from 521,701 to 63,124 per row and allocations fell from 10,686 to 1,288 per row. Zero-spread peak RSS increased by 28.08 MiB.

## Numerical and replay checks

The full Go suite passed with the race detector. The tests compare cold single requests with cached batch responses, including another settlement date, spread and risk options, and changed curve contents with the same dataset IDs. The independent numerical fixtures also passed.

The Step 35 and Step 36 binaries produced matching SHA-256 hashes for their complete stdout on both 100,000-row benchmark files using the same dataset bytes and four workers. [Replay hashes](step36-replay.json)
