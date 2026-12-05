# Step 35 performance baseline

Measured on a Mac15,7 with an Apple M3 Pro (12 cores, 6 performance and 6 efficiency), 18 GB of RAM, macOS 26.3.1 arm64, and Go 1.27.0. `GOGC=100` throughout. The shared, seeded workload contains 10,000 distinct bonds with 24 unpaid coupons each, five settlement dates, and two curves. The mix is 80% plain fixed, 10% floating, 5% amortizing, and 5% short-first ICMA stub bonds. See the [benchmark instructions](../../tools/benchmark/README.md) for exact commands and measurement definitions.

## Go kernel

Medians of five runs per case with a two-second benchmark target. Serial diagnostic rows below use `GOMAXPROCS=1`. The four-worker curve rows use `RunParallel` with `GOMAXPROCS=4`. The full output also contains serial results at `GOMAXPROCS=4` and `RunParallel` results at `GOMAXPROCS=1`. [Raw Go benchmark output](step35-kernel.txt)

| Workload | Workers | ns/op | ops/s | B/op | allocs/op |
| --- | ---: | ---: | ---: | ---: | ---: |
| Schedule generation and payment adjustment | 1 | 3,956 | 252,781 | 5,208 | 76 |
| Curve interpolation | 1 | 44,079 | 22,687 | 39,857 | 820 |
| Cold curve price | 1 | 585,548 | 1,708 | 519,654 | 10,661 |
| Floating curve price | 1 | 624,356 | 1,602 | 553,432 | 11,445 |
| ICMA stub curve price | 1 | 579,314 | 1,726 | 513,033 | 10,559 |
| Warm curve price, zero spread | 1 | 566,560 | 1,765 | 492,998 | 10,131 |
| Warm curve price, zero spread | 4 | 155,959 | 6,412 | 492,862 | 10,128 |
| Warm curve price, nonzero spread | 1 | 1,195,847 | 836 | 1,032,856 | 21,158 |
| Warm curve price, nonzero spread | 4 | 326,849 | 3,060 | 1,032,494 | 21,151 |
| YTM solve | 1 | 53,171,108 | 18.8 | 46,989,203 | 962,037 |
| Demand model, 21 scenarios | 1 | 1,277,660 | 783 | 1,123,944 | 23,120 |

The zero-spread four-worker result ranged from 6,396 to 6,457 prices/s against the 50,000 target. Warm pricing starts with resolved cash flows and still performs the production curve calculations on each operation.

## End-to-end JSONL

Four CLI workers with `GOMAXPROCS=4`. Throughput includes startup, data loading, and writing all responses. Latency comes from a separate run of 10,000 rows per scenario with 200 samples per run. Peak RSS is for the timed CLI process. [Raw CLI measurements](step35-cli.json)

| Spread | Rows | Errors | Seconds | Rows/s | p50 | p99 | Peak RSS |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Zero | 100,000 | 0 | 18.92 | 5,287 | 84.24 ms | 128.45 ms | 106.84 MiB |
| Nonzero grid | 100,000 | 0 | 33.55 | 2,980 | 160.04 ms | 192.10 ms | 107.92 MiB |

The separately profiled zero-spread run allocated 52.17 GB in total, or 521,701 B and 10,686 allocations per row, including startup. Zero-spread throughput fell short of the 8,000 rows/s target.

## What the profiles show

- **Kernel.** `interpolateDiscountFactor` accounted for 34.5% of sampled CPU time and 92.4% of sampled allocation bytes. Decimal logarithms and exponentials dominate the allocation stacks. The profile also shows substantial runtime allocator and heap contention.
- **CLI.** The same interpolation accounted for 87.8% of sampled allocation bytes. Response writes accounted for 35.5% of CPU samples in this file-output run. That share depends on the output destination.

The heap percentages use cumulative `alloc_space` and measure allocation churn. Peak resident memory is reported separately above. [CPU and heap profile excerpts](step35-profiles.txt)

Step 36 should start by reusing curve factors for repeated dates within the same immutable market data. Rerun the same workloads and confirm prices and wire output still match. Both zero-spread targets remain release blockers.
