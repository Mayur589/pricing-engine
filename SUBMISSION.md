# Problem 1 — High-Precision Bond Pricing Engine

Candidate Name: Mayur Hitendrabhai Patel  
Institution & Roll Identifier: VIT Chennai | 23BAI1024  
GitHub Repository Link: https://github.com/Mayur589/pricing-engine  
Target Commit Hash: [SELECTED_EVALUATION_COMMIT]

## 1. Problem Definition

Build a deterministic engine that values bonds quickly from a term sheet, business-day calendars, and a market snapshot. It must handle irregular coupon periods, day-count conventions, floating-rate fixings, amortization, and buyer entitlement at settlement. It also evaluates price elasticity using user-supplied demand assumptions or observations.

## 2. Solution Approach with Use Case

1. Supply the bond terms, calendars, market snapshot and settlement request as versioned JSON.
2. Inspect scheduled and entitled cash flows, then request a curve price, a yield price, or an implied yield from a target price.
3. Submit comparable scenarios as JSONL. A malformed row returns a structured error and later rows continue.

The sample two-year $1,000 bond pays annual $50 coupons. With discount factors of 0.95 and 0.90 at settlement, its value is $992.50, or 99.25 per 100. Decimal arithmetic costs more per operation and preserves the specified rounding and wire format.

## 3. User Interface Design

The CLI provides `validate`, `run`, and `batch`. Its output includes typed result or error fields, a request ID, and dataset hashes for successful valuations. The sample case runs with `make run` or `make docker-run`.

## 4. System Architecture & Technical Approach

The Go pricing package is independent of JSON and I/O. The CLI validates inputs and generates contractual periods at startup. Settlement determines entitled payments, accrued interest and outstanding principal. The curve price sums the entitled cash flows discounted to settlement. The clean quote equals the dirty quote minus accrued interest. Periodic yield pricing uses actual days over 365. Bracketed bisection inverts the quote for nonnegative net payment groups. Demand scenarios use constant elasticity, and the arc operation uses midpoint elasticity.

Pricing uses 42-digit decimals, exact nominal principal arithmetic, and round-half-even output. Sorted curve nodes support binary search and log-linear interpolation. Bounded caches reuse discount factors and settled cash flows within immutable dataset contexts.

## 5. Invariants, Concurrency & Edge Conditions

There is one ordered output per physical row, including malformed inputs. Workers can finish out of order, while a single emitter preserves order and bounds in-flight work to `max(8, 4 × workers)`. Tests cover exact principal retirement, clean/dirty identities, ex-coupon cutoffs, colliding payment dates, absent fixings, malformed JSON, and snapshot isolation. An independent 80-digit Python oracle checks numerical tolerances and formatted results. Generated tests price unseen bonds against exact rational expectations.

## 6. Empirical Benchmarks & Performance Metrics

Apple M3 Pro, 12 cores, 18 GB RAM, macOS 26.3.1 arm64, Go 1.27.0, `GOMAXPROCS=4`, `GOGC=100`. The seeded workload has 10,000 bonds, 24 remaining coupons each, five settlements and two curves. The mix is 80% plain fixed, 10% floating, 5% amortizing and 5% stubbed. Median warm zero-spread throughput rose from 6,412 to 94,206 prices/s. The 100,000-row zero-spread CLI run rose from 5,287 to 35,278 rows/s with zero errors. A separate run measured p50/p99 row latency of 11.80/92.72 ms. Replay hashes matched before and after optimization for 200,000 rows across two spread workloads. [Measurements](docs/performance/step36.md)

## 7. Trade-Off Analysis & Scalability Limits

Caching reduced repeated interpolation and allocations. Zero-spread CLI peak RSS rose from 106.84 to 134.92 MiB. At 10× distinct bond/date combinations, bounded caches may miss more often. Nonzero spread exponentiation and the ordered emitter are likely throughput limits. Profile that workload first, then evaluate bounded reuse of spread factors, buffered writes, and independent batch shards where consumers can merge by sequence number. No 10× throughput claim was measured.

## 8. AI Assistance Audit Log

OpenAI Codex (GPT-6) assisted with implementation, tests, debugging and documentation. An early schedule change failed to compile with `utcMidnight` undefined. I traced the dependency to the shared `Date` type. The fix defined UTC conversion on `Date` and called it through the receiver in schedule code. Date and schedule tests exercise the corrected path.
