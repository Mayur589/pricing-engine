#!/usr/bin/env python3
"""Check release replay and measured throughput using only Python's standard library."""

import argparse
from hashlib import sha256
import json
import locale
from math import isfinite
import os
from pathlib import Path
import re
from statistics import median
import subprocess
import sys
from tempfile import TemporaryDirectory


ROOT = Path(__file__).resolve().parents[2]
FIXTURES = ROOT / "fixtures" / "v1"
PERFORMANCE = ROOT / "docs" / "performance"
ENVIRONMENTS = (("C", "UTC"), ("fr_FR.UTF-8", "America/New_York"))
EXPECTED_CODES = (None, None, None, None, None, "INVALID_JSON", "UNKNOWN_BOND", "INVALID_JSON", None, None, None)


def verify_replay(engine, expected):
    dataset_args = [argument for dataset in ("calendars", "terms", "market")
                    for argument in (f"--{dataset}", str(FIXTURES / f"{dataset}.json"))]
    source = FIXTURES / "replay.jsonl"
    requests = source.read_bytes().splitlines()
    reference = None
    original_locale = locale.setlocale(locale.LC_ALL)
    try:
        for locale_name, zone in ENVIRONMENTS:
            locale.setlocale(locale.LC_ALL, locale_name)
            env = os.environ | {"LC_ALL": locale_name, "LANG": locale_name, "TZ": zone}
            for workers in (1, 4, 8):
                command = [str(engine), "batch", *dataset_args, "--input", str(source), "--workers", str(workers)]
                result = subprocess.run(command, capture_output=True, env=env, check=False)
                if result.returncode != 1 or result.stderr:
                    raise ValueError(f"batch ({locale_name}, {zone}, {workers} workers) must exit 1 with empty stderr: {result.stderr!r}")
                if reference is None:
                    reference = result.stdout
                elif reference != result.stdout:
                    raise ValueError(f"replay stdout changed under {locale_name}, {zone}, {workers} workers")

            verify_replay_rows(engine, dataset_args, requests, result.stdout, env)
    finally:
        locale.setlocale(locale.LC_ALL, original_locale)

    checksum = f"{sha256(reference).hexdigest()}  replay.stdout.jsonl\n"
    if checksum != expected.read_text(encoding="ascii"):
        raise ValueError(f"replay checksum differs from {expected.name}: {checksum.strip()}")
    return checksum


def verify_replay_rows(engine, datasets, requests, output, env):
    rows = output.splitlines(keepends=True)
    if len(requests) != len(EXPECTED_CODES) or len(rows) != len(requests) or not output.endswith(b"\n"):
        raise ValueError(f"expected {len(EXPECTED_CODES)} newline-terminated replay rows, got {len(rows)}")
    with TemporaryDirectory(prefix="bond-replay-") as work:
        request_file = Path(work) / "request.json"
        for number, (request, row, code) in enumerate(zip(requests, rows, EXPECTED_CODES), 1):
            response = json.loads(row)
            if response.get("lineNumber") != number or response.get("status") != ("ERROR" if code else "OK"):
                raise ValueError(f"unexpected response on line {number}: {row!r}")
            if code and response.get("error", {}).get("code") != code:
                raise ValueError(f"expected {code} on line {number}: {row!r}")
            request_file.write_bytes(request)
            single = subprocess.run([str(engine), "run", *datasets, "--request", str(request_file)],
                                    capture_output=True, env=env, check=False)
            without_line = row.replace(f'"lineNumber":{number},'.encode(), b"", 1)
            if single.returncode != int(code is not None) or single.stderr or single.stdout != without_line:
                raise ValueError(f"single response differs from batch line {number}: {single.stdout!r}, {single.stderr!r}")


def verify_throughput(kernel_file, cli_file):
    pattern = re.compile(r"^BenchmarkPricing/WarmCurve/ZeroSpread/Parallel-4\s+\d+\s+(\d+(?:\.\d+)?)\s+ns/op", re.MULTILINE)
    times = [float(time) for time in pattern.findall(kernel_file.read_text(encoding="utf-8"))]
    if len(times) != 5 or min(times) <= 0:
        raise ValueError("expected five positive four-worker zero-spread kernel measurements")
    prices_per_second = 1e9 / median(times)

    report = json.loads(cli_file.read_text(encoding="utf-8"))
    go_version = re.search(r"^go (\S+)$", (ROOT / "go.mod").read_text(), re.MULTILINE).group(1)
    if report["goVersion"].split()[:3] != ["go", "version", f"go{go_version}"]:
        raise ValueError(f"expected a CLI measurement with Go {go_version}")
    if any(report[name] != value for name, value in (("workers", 4), ("GOMAXPROCS", 4), ("GOGC", 100))):
        raise ValueError("expected the four-worker CLI measurement with GOMAXPROCS=4 and GOGC=100")
    batch = report["scenarios"]["zero"]
    seconds = batch["seconds"]
    if batch["rows"] < 100_000 or batch["errors"] != 0 or not isfinite(seconds) or seconds <= 0:
        raise ValueError("expected a timed zero-spread run of at least 100,000 CLI rows with zero errors")
    rows_per_second = batch["rows"] / seconds
    if prices_per_second < 50_000 or rows_per_second < 8_000:
        raise ValueError(f"throughput gates failed at {prices_per_second:,.0f} prices/s and {rows_per_second:,.0f} rows/s")
    print(f"Recorded throughput passes at {prices_per_second:,.0f} prices/s and {rows_per_second:,.0f} rows/s.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    replay = commands.add_parser("replay", help="verify the CLI replay and print its SHA-256 manifest")
    replay.add_argument("--engine", type=Path, required=True)
    replay.add_argument("--expected", type=Path, default=FIXTURES / "replay.sha256")
    throughput = commands.add_parser("throughput", help="check the recorded zero-spread performance gates")
    throughput.add_argument("--kernel", type=Path, default=PERFORMANCE / "step36-kernel.txt")
    throughput.add_argument("--cli", type=Path, default=PERFORMANCE / "step36-cli.json")
    args = parser.parse_args()
    try:
        if args.command == "replay":
            print(verify_replay(args.engine.resolve(), args.expected), end="")
        else:
            verify_throughput(args.kernel, args.cli)
    except (KeyError, OSError, ValueError, locale.Error) as err:
        print(f"Release check failed: {err}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
