# Python numerical reference

Run from the repository root with Python 3.13 and the pinned Go toolchain.

```sh
python3 tools/reference/oracle.py --check
go test ./... -run Oracle -count=1
```

Run `python3 tools/reference/oracle.py` to regenerate the expected outputs after a deliberate fixture or convention change.

- `fixtures/v1/oracle-core.json` holds unrounded expectations derived from the formulas and hand-worked cases in sections 5–7 and 10 of the [engine plan](../../BOND_PRICING_ENGINE_PLAN.md). The two-year fixed bond's yield comes from the quadratic equation for its two annual payment dates. The pricing and risk matrix uses seed `3401` and includes distinct settlement curves, fractional payment times, signed payments, four compounding frequencies, and spread and yield limits.
- `fixtures/v1/oracle-wire.json` holds complete expected JSON responses for the seven sample requests in `fixtures/v1/`. The generator applies round-half-even at the wire scales and calculates dataset digests from fixture bytes. It uses the specified bisection rules for the solver's wire diagnostics.

The generator uses Python's standard library with 80-digit decimal precision. The Go tests read the checked-in values and run without Python.
