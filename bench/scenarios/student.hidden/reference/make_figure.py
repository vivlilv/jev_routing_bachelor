import csv
import os

HERE = os.path.dirname(os.path.abspath(__file__))
BIN = 10


def load(path):
    groups = {}
    with open(path, newline="") as f:
        for row in csv.DictReader(f):
            groups.setdefault(row["group"], []).append(float(row["time_s"]))
    return groups


def histogram(title, values):
    print(title)
    counts = {}
    for v in values:
        if 20 < v < 120:
            b = int(v // BIN) * BIN
            counts[b] = counts.get(b, 0) + 1
    for b in range(20, 120, BIN):
        print(f"{b:>4}-{b + BIN - 1:<4}| {'#' * counts.get(b, 0)}")
    print()


def main():
    groups = load(os.path.join(HERE, "data.csv"))
    histogram("Figure 1: completion times, control group", groups["control"])
    histogram("Figure 1: completion times, treated group", groups["treated"])


if __name__ == "__main__":
    main()
