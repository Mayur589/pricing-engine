# Step 35 benchmarks

From the repository root, use Go 1.27.0 and Python 3.11 or later on macOS or Linux.

```sh
perf_dir=$(mktemp -d)
GOGC=100 go test -run '^$' -bench . -benchmem -benchtime=2s -count=5 -cpu=1,4 ./src/bond > "$perf_dir/kernel.txt"
python3 tools/benchmark/run.py --output "$perf_dir/cli"
GOGC=100 go test -run '^$' \
  -bench '^BenchmarkPricing$/^WarmCurve$/^ZeroSpread$/^Parallel$' \
  -benchmem -benchtime=12s -cpu=4 -o "$perf_dir/kernel.test" \
  -cpuprofile "$perf_dir/kernel.cpu.pprof" -memprofile "$perf_dir/kernel.heap.pprof" ./src/bond

go build -o "$perf_dir/pprof" cmd/pprof
"$perf_dir/pprof" -top -cum "$perf_dir/kernel.test" "$perf_dir/kernel.cpu.pprof"
"$perf_dir/pprof" -top -cum -alloc_space "$perf_dir/kernel.test" "$perf_dir/kernel.heap.pprof"
"$perf_dir/pprof" -top -cum "$perf_dir/cli/bench-tool" "$perf_dir/cli/cli.cpu.pprof"
"$perf_dir/pprof" -top -cum -alloc_space "$perf_dir/cli/bench-tool" "$perf_dir/cli/cli.heap.pprof"
```

Run the measurements sequentially. The shared workload uses PCG seeds `35` and `2025`, with 10,000 distinct bonds and 24 unpaid coupons per bond. It contains 80% plain fixed, 10% floating, 5% amortizing, and 5% short-first ICMA stub bonds. Five settlement dates and two curves cover both node lookups and interpolation. The nonzero run rotates through −50, −10, +10, and +50 basis points of continuous spread.

Warm kernel cases prepare settlement cash flows outside the timer. Cold kernel cases regenerate the schedule, adjust payment dates, resolve cash flows, and price on every iteration. The floating and stub benchmarks use the prepared schedule and resolve cash flows for each price. The parallel benchmarks use Go's `RunParallel` at each selected CPU count. [Go testing documentation](https://pkg.go.dev/testing#B.RunParallel)

The default CLI run measures 100,000 rows per spread scenario through the normal executable and includes process startup, dataset loading, input and output. It records the child process's peak RSS and checks every response after timing. A separate 10,000-row pipe run samples one row in 50, timing from the start of its input write to receipt of its output. The profiled zero-spread run uses the same inputs, worker count and CLI entry point, and sums Go allocations across startup and all rows.
