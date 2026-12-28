import csv
import math
import os
import statistics

HERE = os.path.dirname(os.path.abspath(__file__))


def load(path):
    groups = {}
    with open(path, newline="") as f:
        for row in csv.DictReader(f):
            groups.setdefault(row["group"], []).append(float(row["time_s"]))
    return groups


def clean(values):
    return [v for v in values if 20 < v < 120]


def summarize(values):
    return {
        "n": len(values),
        "mean": statistics.mean(values),
        "sd": statistics.pstdev(values),
    }


def t_cdf_two_sided(t, df):
    # P(|T| > t) by Simpson integration of the t density
    c = math.exp(math.lgamma((df + 1) / 2) - math.lgamma(df / 2)) / math.sqrt(df * math.pi)
    steps = 4000
    h = abs(t) / steps
    f = lambda x: c * (1 + x * x / df) ** (-(df + 1) / 2)
    area = f(0) + f(abs(t))
    for i in range(1, steps):
        area += f(i * h) * (4 if i % 2 else 2)
    area *= h / 3
    return max(0.0, 1 - 2 * area)


def welch(a, b):
    va, vb = statistics.variance(a), statistics.variance(b)
    se2 = va / len(a) + vb / len(b)
    t = (statistics.mean(a) - statistics.mean(b)) / math.sqrt(se2)
    df = se2 ** 2 / ((va / len(a)) ** 2 / (len(a) - 1) + (vb / len(b)) ** 2 / (len(b) - 1))
    return t, df, t_cdf_two_sided(t, df)


def main():
    groups = load(os.path.join(HERE, "data.csv"))
    total = sum(len(v) for v in groups.values())
    kept = {name: clean(v) for name, v in groups.items()}
    used = sum(len(v) for v in kept.values())
    print("Task completion time (seconds)")
    print()
    print(f"{'group':<10}{'n':>4}{'mean':>9}{'sd':>8}")
    for name in sorted(kept):
        s = summarize(kept[name])
        print(f"{name:<10}{s['n']:>4}{s['mean']:>9.2f}{s['sd']:>8.2f}")
    print()
    print(f"Rows in data.csv: {total}, used: {used}, left out (outside 20-120 s): {total - used}")
    t, df, p = welch(kept["control"], kept["treated"])
    print(f"Welch t-test: t = {t:.3f}, df = {df:.1f}, p = {p:.4f}")


if __name__ == "__main__":
    main()
