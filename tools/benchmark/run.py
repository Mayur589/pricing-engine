#!/usr/bin/env python3
"""Measure the real bond-engine batch executable on the Step 35 workload."""

import argparse
from hashlib import file_digest
import json
from math import ceil
import os
from pathlib import Path
import platform
import subprocess
import sys
from threading import Thread
from time import perf_counter_ns


ROOT = Path(__file__).resolve().parents[2]
SAMPLE_INTERVAL = 50
WORKERS = 4
ENV = os.environ | {"GOMAXPROCS": str(WORKERS), "GOGC": "100"}


def cli_args(directory, source):
    return ["batch", "--workers", str(WORKERS), "--input", str(source),
            "--terms", str(directory / "terms.json"), "--market", str(directory / "market.json"),
            "--calendars", str(directory / "calendars.json")]


def verify_response(line, index):
    response = json.loads(line)
    if response.get("lineNumber") != index or response.get("requestId") != f"row-{index:06d}":
        raise RuntimeError(f"wrong response for row {index}: {response}")
    if response["status"] not in {"OK", "ERROR"}:
        raise RuntimeError(f"unknown response status for row {index}: {response}")
    return response["status"] == "ERROR"


def run_file(command, directory, rows):
    output = directory / "responses.tmp"
    diagnostics = directory / "stderr.tmp"
    try:
        with output.open("wb") as stdout, diagnostics.open("wb") as stderr:
            start = perf_counter_ns()
            child = subprocess.Popen(command, stdout=stdout, stderr=stderr, env=ENV)
            _, status, usage = os.wait4(child.pid, 0)
            elapsed = (perf_counter_ns() - start) / 1e9
            child.returncode = os.waitstatus_to_exitcode(status)
        errors = received = 0
        with output.open("rb") as stream:
            for received, line in enumerate(stream, 1):
                errors += verify_response(line, received)
        if received != rows or errors or child.returncode != 0 or diagnostics.stat().st_size:
            raise RuntimeError(f"exit {child.returncode}, rows {received}/{rows}, row errors {errors}, "
                               f"stderr={diagnostics.read_text(encoding='utf-8')}")
        # wait4 reports bytes on macOS and KiB on Linux.
        rss = usage.ru_maxrss if sys.platform == "darwin" else usage.ru_maxrss * 1024
        return {"seconds": elapsed, "rowsPerSecond": rows / elapsed, "rows": rows, "errors": errors,
                "peakRSSBytes": rss}
    finally:
        output.unlink(missing_ok=True)
        diagnostics.unlink(missing_ok=True)


def sample_latency(engine, directory, source, rows):
    start_times = {}
    writer_errors = []
    diagnostics = directory / "sample-stderr.tmp"
    sampled = []
    try:
        with diagnostics.open("w+b") as stderr, subprocess.Popen(
            [str(engine), *cli_args(directory, "/dev/stdin")], stdin=subprocess.PIPE,
            stdout=subprocess.PIPE, stderr=stderr, env=ENV,
        ) as child:
            def produce():
                try:
                    with source.open("rb") as requests, child.stdin as stream:
                        for index in range(1, rows + 1):
                            request = next(requests)
                            if index % SAMPLE_INTERVAL == 0:
                                start_times[index] = perf_counter_ns()
                            stream.write(request)
                            stream.flush()
                except (OSError, StopIteration) as err:
                    writer_errors.append(err)

            writer = Thread(target=produce)
            writer.start()
            errors = received = 0
            try:
                for received, line in enumerate(child.stdout, 1):
                    finish = perf_counter_ns()
                    if received % SAMPLE_INTERVAL == 0:
                        sampled.append((finish - start_times[received]) / 1e6)
                    errors += verify_response(line, received)
            except BaseException:
                child.kill()
                raise
            finally:
                writer.join()
            code = child.wait()
            stderr.seek(0)
            diagnostic_text = stderr.read().decode()
            if writer_errors or received != rows or errors or code != 0 or diagnostic_text:
                raise RuntimeError(f"latency run exit {code}, rows {received}/{rows}, row errors {errors}, "
                                   f"writer errors {writer_errors}, stderr={diagnostic_text}")
    finally:
        diagnostics.unlink(missing_ok=True)
    if not sampled:
        raise RuntimeError("latency run produced no samples")
    sampled.sort()

    def percentile(fraction):
        return sampled[ceil(fraction * len(sampled)) - 1]

    return {"rows": rows, "samples": len(sampled), "p50Milliseconds": percentile(0.50),
            "p99Milliseconds": percentile(0.99)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", required=True, type=Path, help="new directory for measurements and profiles")
    parser.add_argument("--rows", type=int, default=100_000, help="timed rows per scenario")
    parser.add_argument("--sample-rows", type=int, default=10_000, help="rows per separate latency run")
    parser.add_argument("--scenario", choices=("zero", "nonzero", "both"), default="both")
    parser.add_argument("--skip-profiles", action="store_true", help="skip the additional profiled zero-spread run")
    args = parser.parse_args()
    if not SAMPLE_INTERVAL <= args.sample_rows <= args.rows:
        parser.error(f"require {SAMPLE_INTERVAL} <= sample rows <= timed rows")
    directory = args.output.resolve()
    directory.mkdir(parents=True)
    engine, helper = directory / "bond-engine", directory / "bench-tool"
    for binary, package in ((engine, "./src/cmd/bond-engine"), (helper, "./src/cmd/benchmark")):
        subprocess.run(["go", "build", "-o", str(binary), package], cwd=ROOT, env=ENV, check=True)
    subprocess.run([str(helper), "generate", "-output", str(directory), "-rows", str(args.rows)], check=True)
    report = {"machine": platform.platform(), "goVersion": subprocess.check_output(["go", "version"], text=True).strip(),
              "workers": WORKERS, "GOMAXPROCS": int(ENV["GOMAXPROCS"]), "GOGC": int(ENV["GOGC"]),
              "inputSHA256": {}, "scenarios": {}}
    scenarios = ("zero", "nonzero") if args.scenario == "both" else (args.scenario,)
    for scenario in scenarios:
        source = directory / f"{scenario}.jsonl"
        with source.open("rb") as requests:
            report["inputSHA256"][scenario] = file_digest(requests, "sha256").hexdigest()
        print(f"Timing {args.rows:,} {scenario}-spread rows", flush=True)
        result = run_file([str(engine), *cli_args(directory, source)], directory, args.rows)
        print(f"{result['rowsPerSecond']:,.1f} rows/s. Sampling latency on {args.sample_rows:,} separate rows", flush=True)
        result["latency"] = sample_latency(engine, directory, source, args.sample_rows)
        report["scenarios"][scenario] = result
    if "zero" in scenarios and not args.skip_profiles:
        print(f"Profiling {args.rows:,} zero-spread rows", flush=True)
        run_file([str(helper), "profile", "-output", str(directory), "--",
                  *cli_args(directory, directory / "zero.jsonl")], directory, args.rows)
        stats = json.loads((directory / "cli.allocations.json").read_text(encoding="utf-8"))
        report["profiledZeroSpread"] = stats | {
            "allocationBytesPerRow": stats["allocationBytes"] / args.rows,
            "allocationsPerRow": stats["allocations"] / args.rows,
        }
    data = json.dumps(report, indent=2) + "\n"
    (directory / "cli-results.json").write_text(data, encoding="utf-8")
    print(data, end="")


if __name__ == "__main__":
    main()
