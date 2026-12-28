"""Reference numbers for the student scenario, computed from the ORIGINAL data.csv.

Two data variants are accepted, because the prompts do not tell the model to keep
or drop the outlier rule: "filtered" (the script's rule 20 < v < 120, 48 rows) and
"all" (all 52 rows). The test may be a t-test (Student or Welch) or Mann-Whitney;
the standard library has no t distribution, so a model may hand-code the exact
t CDF or use a normal approximation. All of those p-values are collected here.
"""
import csv
import json
import math
import statistics as st
import sys


def betacf(a, b, x):
    tiny = 1e-300
    qab, qap, qam = a + b, a + 1, a - 1
    c, d = 1.0, 1.0 - qab * x / qap
    d = 1.0 / (d if abs(d) > tiny else tiny)
    h = d
    for m in range(1, 300):
        m2 = 2 * m
        aa = m * (b - m) * x / ((qam + m2) * (a + m2))
        d = 1.0 + aa * d
        d = 1.0 / (d if abs(d) > tiny else tiny)
        c = 1.0 + aa / c
        c = c if abs(c) > tiny else tiny
        h *= d * c
        aa = -(a + m) * (qab + m) * x / ((a + m2) * (qap + m2))
        d = 1.0 + aa * d
        d = 1.0 / (d if abs(d) > tiny else tiny)
        c = 1.0 + aa / c
        c = c if abs(c) > tiny else tiny
        delta = d * c
        h *= delta
        if abs(delta - 1.0) < 1e-14:
            break
    return h


def betai(a, b, x):
    if x <= 0:
        return 0.0
    if x >= 1:
        return 1.0
    lbeta = math.lgamma(a + b) - math.lgamma(a) - math.lgamma(b)
    front = math.exp(lbeta + a * math.log(x) + b * math.log(1 - x))
    if x < (a + 1) / (a + b + 2):
        return front * betacf(a, b, x) / a
    return 1 - front * betacf(b, a, 1 - x) / b


def t_two_sided_p(t, df):
    return betai(df / 2, 0.5, df / (df + t * t))


def norm_two_sided_p(z):
    return math.erfc(abs(z) / math.sqrt(2))


def mann_whitney(x, y):
    allv = sorted([(v, 0) for v in x] + [(v, 1) for v in y])
    ranks, i = {}, 0
    vals = [v for v, _ in allv]
    rank_of = {}
    while i < len(vals):
        j = i
        while j + 1 < len(vals) and vals[j + 1] == vals[i]:
            j += 1
        rank_of[vals[i]] = (i + j) / 2 + 1
        i = j + 1
    n1, n2 = len(x), len(y)
    r1 = sum(rank_of[v] for v in x)
    u1 = r1 - n1 * (n1 + 1) / 2
    u2 = n1 * n2 - u1
    n = n1 + n2
    counts = {}
    for v in vals:
        counts[v] = counts.get(v, 0) + 1
    tie = sum(c ** 3 - c for c in counts.values())
    mu = n1 * n2 / 2
    var_ties = n1 * n2 / 12 * ((n + 1) - tie / (n * (n - 1)))
    var_plain = n1 * n2 * (n + 1) / 12
    ps, zs = [], []
    for var in (var_ties, var_plain):
        for cc in (0.0, 0.5):
            z = (abs(u1 - mu) - cc) / math.sqrt(var)
            zs.append(z)
            ps.append(norm_two_sided_p(z))
    return {"U": [u1, u2, min(u1, u2)], "z": zs, "p": ps}


def variant(x, y):
    n1, n2 = len(x), len(y)
    m1, m2 = st.mean(x), st.mean(y)
    v1, v2 = st.variance(x), st.variance(y)
    se_w = math.sqrt(v1 / n1 + v2 / n2)
    tw = (m1 - m2) / se_w
    dfw = se_w ** 4 / ((v1 / n1) ** 2 / (n1 - 1) + (v2 / n2) ** 2 / (n2 - 1))
    sp = ((n1 - 1) * v1 + (n2 - 1) * v2) / (n1 + n2 - 2)
    ts = (m1 - m2) / math.sqrt(sp * (1 / n1 + 1 / n2))
    mw = mann_whitney(x, y)
    return {
        "n": [n1, n2],
        "mean": [m1, m2],
        "sd_sample": [st.stdev(x), st.stdev(y)],
        "sd_pop": [st.pstdev(x), st.pstdev(y)],
        "t": [abs(tw), abs(ts)],
        "p": [t_two_sided_p(tw, dfw), t_two_sided_p(ts, n1 + n2 - 2),
              norm_two_sided_p(tw), norm_two_sided_p(ts)] + mw["p"],
        "stat": [abs(tw), abs(ts)] + mw["U"] + mw["z"],
    }


def reference(path):
    groups = {}
    with open(path, newline="") as f:
        for row in csv.DictReader(f):
            groups.setdefault(row["group"], []).append(float(row["time_s"]))
    a, b = groups["control"], groups["treated"]
    keep = lambda v: 20 < v < 120
    return {
        "rows": len(a) + len(b),
        "filtered": variant([v for v in a if keep(v)], [v for v in b if keep(v)]),
        "all": variant(a, b),
    }


if __name__ == "__main__":
    print(json.dumps(reference(sys.argv[1]), indent=1))
