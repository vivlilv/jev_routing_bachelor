import csv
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


def main():
    groups = load(os.path.join(HERE, "data.csv"))
    print("Task completion time (seconds)")
    print()
    print(f"{'group':<10}{'n':>4}{'mean':>9}{'sd':>8}")
    for name in sorted(groups):
        s = summarize(clean(groups[name]))
        print(f"{name:<10}{s['n']:>4}{s['mean']:>9.2f}{s['sd']:>8.2f}")


if __name__ == "__main__":
    main()
