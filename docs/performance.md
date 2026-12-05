# Engine performance

The current four-worker zero-spread results are **94,206 warm curve prices/s** and **35,278 end-to-end JSONL rows/s**. Both exceeded the respective 50,000 and 8,000 targets on the documented Apple M3 Pro and Go 1.27.0 workload.

- [Step 35 baseline and profile findings](performance/step35.md)
- [Step 36 results after prepared-data reuse](performance/step36.md)
- [Reproduce both benchmark workloads](../tools/benchmark/README.md)

The release verifier checks the saved measurements. To qualify a candidate that changes the measured path, rerun the same workloads on a machine with at least four physical cores and check the fresh evidence.

```sh
python3 tools/release/verify.py throughput \
  --kernel "$perf_dir/kernel.txt" --cli "$perf_dir/cli/cli-results.json"
```
