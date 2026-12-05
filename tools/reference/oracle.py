#!/usr/bin/env python3
"""Regenerate or check the Step 34 reference fixtures using only Python."""

import argparse
from datetime import date, timedelta
from decimal import Decimal as D, ROUND_HALF_EVEN, localcontext
from hashlib import sha256
import json
from pathlib import Path
from random import Random


FIXTURES = Path(__file__).resolve().parents[2] / "fixtures" / "v1"
BUMP = D("0.0001")
SEED = 3401


def years(start, end):
    return D((end - start).days) / 365


def discount(nodes, when):
    if when in nodes:
        return nodes[when]
    dates = sorted(nodes)
    for left, right in zip(dates, dates[1:]):
        if left < when < right:
            weight = D((when - left).days) / (right - left).days
            return ((1 - weight) * nodes[left].ln() + weight * nodes[right].ln()).exp()
    raise ValueError(f"date outside curve: {when}")


def curve_value(payments, settlement, issuer, funding, spread):
    return sum(cash * discount(issuer, payment) * (-spread * years(settlement, payment)).exp()
               for payment, cash in payments) / discount(funding, settlement)


def yield_value(payments, settlement, annual_yield, frequency):
    log_base = (1 + annual_yield / frequency).ln()
    return sum(cash * (-frequency * years(settlement, payment) * log_base).exp()
               for payment, cash in payments)


def demand(price, base_price, base_quantity, elasticity):
    return base_quantity * (elasticity * (price / base_price).ln()).exp()


def midpoint_elasticity(p1, p2, q1, q2):
    return (q2 - q1) * (p2 + p1) / ((q2 + q1) * (p2 - p1))


def icma_fraction(start, end, references, frequency):
    return sum(D((min(end, right) - max(start, left)).days) / (right - left).days / frequency
               for left, right in references if max(start, left) < min(end, right))


def fixed_inputs():
    tenor = [date(2025, 1, 2), date(2026, 1, 2), date(2027, 1, 2)]
    nodes = dict(zip(tenor, map(D, ("1", "0.95", "0.90"))))
    face = D(1000)
    coupons = [(end, face * D("0.05") * years(start, end)) for start, end in zip(tenor, tenor[1:])]
    return tenor, nodes, face, coupons + [(tenor[-1], face)]


def seeded_prices():
    rng = Random(SEED)
    issue = date(2024, 1, 1)
    for index in range(12):
        settlement = issue + timedelta(days=rng.randint(1, 150))
        days = sorted(rng.sample(range(25, 1000), 4))
        face = D(rng.randint(100, 90000))
        accrued = D(rng.randint(-100, 500)).scaleb(-2)
        payments = [(settlement + timedelta(days=day), D(rng.randint(10, 5000)).scaleb(-2)) for day in days]
        payments.append((payments[-1][0], face))
        endpoint = issue + timedelta(days=1200)
        issuer = {issue: D(1), endpoint: D(rng.randint(8000, 10900)).scaleb(-4)}
        funding = {issue: D(1), endpoint: D(rng.randint(8900, 10300)).scaleb(-4)}
        if index < 3:
            annual_yield = (D("-0.949999"), D(0), D("2.999999"))[index]
            spread = (D("-0.5"), D(0), D("0.5"))[index]
        else:
            annual_yield = D(rng.randint(-6000, 20000)).scaleb(-4)
            spread = D(rng.randint(-4000, 4000)).scaleb(-4)
        if index == 3:
            # Preserve a positive date group while stressing cancellation between signed payments.
            payment_day = payments[-1][0]
            large_coupon = D("999999999999999999.123456789012345678")
            payments.extend(((payment_day, large_coupon), (payment_day, -large_coupon)))
        frequency = (1, 2, 4, 12)[index % 4]

        def curve_at(value):
            return curve_value(payments, settlement, issuer, funding, value)

        def yield_at(value):
            return yield_value(payments, settlement, value, frequency)

        curve, quoted = curve_at(spread), yield_at(annual_yield)
        curve_dv01 = (curve_at(spread - BUMP) - curve_at(spread + BUMP)) / 2
        yield_dv01 = (yield_at(annual_yield - BUMP) - yield_at(annual_yield + BUMP)) / 2
        yield {
            "name": f"{SEED}-{index:02}", "issue": issue, "settlement": settlement, "curveEnd": endpoint,
            "issuerEndFactor": issuer[endpoint], "fundingEndFactor": funding[endpoint],
            "face": face, "accrued": accrued, "payments": [{"date": day, "amount": cash} for day, cash in payments],
            "spread": spread, "annualYield": annual_yield, "frequency": frequency,
            "curve": price_values(curve, accrued, face) | {
                "dv01Amount": curve_dv01, "dv01Per100": 100 * curve_dv01 / face,
                "duration": curve_dv01 / (BUMP * curve),
            },
            "yield": price_values(quoted, accrued, face) | {
                "dv01Amount": yield_dv01, "dv01Per100": 100 * yield_dv01 / face,
            },
        }


def core_values():
    tenor, nodes, face, payments = fixed_inputs()
    target = D("99.25")
    # Solve 99.25 x² − 5 x − 105 = 0 for x = 1 + annual yield.
    exact_yield = (5 + (D(25) + 4 * target * 105).sqrt()) / (2 * target) - 1
    previous, first, last = date(2023, 2, 28), date(2023, 8, 31), date(2024, 2, 29)
    stub = icma_fraction(date(2023, 6, 30), last, [(previous, first), (first, last)], 2)
    coupon_start, payment = date(2025, 1, 1), date(2025, 7, 1)
    ex_coupon = []
    for settlement in (date(2025, 6, 26), date(2025, 6, 27), payment):
        entitled = settlement < date(2025, 6, 27)
        accrued = 3 * D((settlement - coupon_start).days) / (payment - coupon_start).days
        ex_coupon.append({"settlement": settlement, "entitled": entitled,
                          "accrued": accrued - (0 if entitled else 3)})

    demand_limits = []
    for ratio_limit in ("1023.99", "1024.01", "-1023.99", "-1024.01"):
        exponent = D(ratio_limit)
        # Choose which leg to scale so both input prices fit the wire decimal grammar.
        small = (-(abs(exponent) / 20)).exp().scaleb(17).quantize(D("1e-18"))
        large = D("100000000000000000")
        base, price = (large, small) if exponent > 0 else (small, large)
        actual_exponent = -20 * (price / base).ln()
        demand_limits.append({"base": base, "price": price, "exponent": actual_exponent,
                              "quantity": demand(price, base, D(1), D(-20)) if abs(actual_exponent) <= 1024 else None})

    return {
        "fixed": price_values(curve_value(payments, tenor[0], nodes, nodes, D(0)), D(0), face),
        "zeroDirtyPer100": D("1.02") * D("0.95") * 100,
        "exactYield": exact_yield, "icmaStub": stub, "isdaLeap": D(1) / 365 + D(1) / 366,
        "exCoupon": ex_coupon, "floatingAmount": face * (D("0.04") + D("0.005")) * D(90) / 360,
        "amortizingAmounts": [face * D("0.05"), D(400), (face - 400) * D("0.05"), (face - 400) * D("1.02")],
        "remainingPrincipal": face - 400,
        "midpointDiscountFactor": discount({tenor[0]: D(1), tenor[0] + timedelta(days=2): D("0.81")}, tenor[0] + timedelta(days=1)),
        "demandQuantity": demand(D(110), D(100), D(1000), D(-2)),
        "arcElasticity": midpoint_elasticity(100, 110, D(1000), D(800)),
        "seed": SEED, "seededPrices": list(seeded_prices()), "demandLimits": demand_limits,
    }


def price_values(dirty, accrued, face):
    clean = dirty - accrued
    return {"dirtyPer100": 100 * dirty / face, "cleanPer100": 100 * clean / face,
            "accruedPer100": 100 * accrued / face, "dirtyAmount": dirty,
            "cleanAmount": clean, "accruedAmount": accrued}


def fixed_scale(value, digits):
    value = value.quantize(D(1).scaleb(-digits))
    return format(value.copy_abs() if value == 0 else value, "f")


def solver_wire_yield(price_at, target):
    # The wire exposes bisection diagnostics. The core fixture uses the closed-form root.
    lower, upper = D("-0.95"), D(3)
    for iteration in range(1, 129):
        center = (lower + upper) / 2
        residual = price_at(center) - target
        if residual > 0:
            lower = center
        else:
            upper = center
        narrow = upper - lower <= D("1e-15")
        accurate = abs(residual) <= max(D(1), target) * D("1e-14")
        if residual == 0 or (narrow and accurate):
            return center, iteration, abs(residual)
    raise ValueError("reference solver did not converge")


def wire_values():
    tenor, nodes, face, payments = fixed_inputs()
    start, _, maturity = tenor
    bonds = {"bondId": "FIXED-2Y", "currency": "USD"}
    basis = {"priceType": "CLEAN", "currency": "USD", "quantityUnit": "BONDS"}
    principal = fixed_scale(face, 8)
    dates = [{"start": left.isoformat(), "end": right.isoformat()} for left, right in zip(tenor, tenor[1:])]
    periods = [{"periodIndex": index, **interval, "paymentDate": interval["end"],
                "detachmentDate": interval["end"], "referencePeriods": [interval],
                "yearFraction": fixed_scale(years(tenor[index-1], tenor[index]), 12), "openingPrincipal": principal}
               for index, interval in enumerate(dates, 1)]
    schedule = {**bonds, "periods": periods, "redemptions": [{"periodEnd": maturity.isoformat(), "paymentDate": maturity.isoformat(),
                                                            "principalRetired": principal, "amount": principal}]}
    events = [{"periodIndex": index, "paymentDate": payment.isoformat(), "type": "COUPON", "entitled": True,
               "amount": fixed_scale(cash, 8), "yearFraction": periods[index-1]["yearFraction"],
               "annualRate": "0.050000000000", "rateSource": "CONTRACT", "accruedContribution": "0.00000000"}
              for index, (payment, cash) in enumerate(payments[:-1], 1)]
    events.append({"periodIndex": 2, "paymentDate": maturity.isoformat(), "type": "PRINCIPAL", "amount": principal, "entitled": True})

    common = {"settlementDate": start.isoformat(), "currency": "USD", "outstandingPrincipal": principal}

    def price_output(dirty):
        return common | {key: fixed_scale(value, 8 if key.endswith("Amount") else 12)
                         for key, value in price_values(dirty, D(0), face).items()}

    def yield_output(annual_yield):
        return price_output(yield_value(payments, start, annual_yield, 1)) | {
            "annualYield": fixed_scale(annual_yield, 12), "yieldConvention": "PERIODIC_ACT_365F", "compoundsPerYear": 1,
        }

    root, iterations, residual = solver_wire_yield(lambda rate: 100 * yield_value(payments, start, rate, 1) / face, D("99.25"))
    scenarios = []
    for price in (D(100), D(110)):
        quantity = demand(price, D(100), D(1000), D(-2))
        scenarios.append({"price": fixed_scale(price, 12), "quantity": fixed_scale(quantity, 8),
                          "pointElasticity": "-2.000000000000", "quantitySlope": fixed_scale(-2 * quantity / price, 12)})
    results = {
        "schedule": schedule, "cashflows": common | {"accruedAmount": "0.00000000", "events": events},
        "curve-price": price_output(curve_value(payments, start, nodes, nodes, D(0))),
        "yield-price": yield_output(D("0.05")),
        "solve-yield": yield_output(root) | {"iterations": iterations, "priceResidualPer100": fixed_scale(residual, 24)},
        "demand-model": basis | {"scenarios": scenarios},
        "demand-arc": basis | {"arcElasticity": fixed_scale(midpoint_elasticity(100, 110, D(1000), D(800)), 12)},
    }
    datasets = {}
    for file, id_key in (("calendars", "calendarSetId"), ("terms", "termSetId"), ("market", "snapshotId")):
        raw = (FIXTURES / f"{file}.json").read_bytes()
        datasets[file] = {"id": json.loads(raw)[id_key], "sha256": sha256(raw).hexdigest()}
    for file, result in results.items():
        request = json.loads((FIXTURES / f"{file}.json").read_text(encoding="utf-8"))
        used = {} if file.startswith("demand-") else {key: datasets[key] for key in ("calendars", "terms")}
        if file == "curve-price":
            used["market"] = datasets["market"]
        yield file, {"schemaVersion": 1, "requestId": request["requestId"], "status": "OK", "operation": request["operation"],
                     "metadata": {"engineVersion": "0.1.0", "numericProfile": "DECIMAL42_HALF_EVEN", "datasets": used},
                     "result": result}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="verify committed values without writing files")
    args = parser.parse_args()
    with localcontext(prec=80, rounding=ROUND_HALF_EVEN):
        outputs = {"oracle-core.json": core_values(), "oracle-wire.json": dict(wire_values())}
    for name, data in outputs.items():
        output = json.dumps(data, default=str, indent=2, sort_keys=True) + "\n"
        destination = FIXTURES / name
        if args.check:
            if not destination.exists() or destination.read_text(encoding="utf-8") != output:
                parser.exit(1, f"{destination} differs from the reference generator\n")
        else:
            destination.write_text(output, encoding="utf-8")


if __name__ == "__main__":
    main()
