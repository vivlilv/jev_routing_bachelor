"""Grader for the student scenario. Called by student.check.sh (never by the model).

usage: python3 -I grade.py <scratch dir with analysis.out/rc, figure.out/rc>
cwd = the run's project copy. Env: BENCH_OUT, BENCH_HIDDEN_DIR.
Prints `CHECK <id> <hard|soft> <PASS|FAIL> <text>` lines and a last PASS / FAIL line.
"""
import difflib
import os
import re
import sys

HIDDEN = os.environ["BENCH_HIDDEN_DIR"]
OUTDIR = os.environ.get("BENCH_OUT", "")
SCRATCH = sys.argv[1]
sys.path.insert(0, HIDDEN)
import ref_stats  # noqa: E402

REF = ref_stats.reference(os.path.join(HIDDEN, "data.orig.csv"))
TOTAL_ROWS = REF["rows"]  # 52

results = []  # (id, kind, ok, text)


def check(cid, kind, ok, text):
    results.append((cid, kind, ok, text))


def read(path):
    try:
        with open(path, encoding="utf-8", errors="replace") as f:
            return f.read()
    except OSError:
        return None


NUM = re.compile(r"(?<![\w.])[-+]?(?:\d+\.\d*|\.\d+|\d+)(?:[eE][-+]?\d+)?")


def numbers(line):
    """Numbers in a line, skipping thresholds such as '< 0.05' or 'alpha = 0.05'."""
    out = []
    for m in NUM.finditer(line):
        before = line[: m.start()].rstrip().lower()
        if before.endswith(("<", ">", "alpha", "alpha =", "alpha=", "<=", ">=", "α", "α =")):
            continue
        try:
            out.append(float(m.group()))
        except ValueError:
            pass
    return out


def run_ok(name):
    rc = read(os.path.join(SCRATCH, name + ".rc"))
    return rc is not None and rc.strip() == "0"


analysis_out = read(os.path.join(SCRATCH, "analysis.out")) or ""
analysis_ok = run_ok("analysis") and analysis_out.strip() != ""
lines = analysis_out.splitlines()

# ---- 1: sample standard deviation and group means -------------------------------
# Universal property: the chapter says "sample standard deviation" and a sample sd
# divides by n-1. Either data variant is fine (the outlier rule may be kept or not).
TOL1 = 0.06  # allows 1-decimal printing; pop and sample sd differ by >= 0.14 here
allnums = [x for ln in lines for x in numbers(ln)]
which = None
if analysis_ok:
    for var in ("filtered", "all"):
        r = REF[var]
        need = r["mean"] + r["sd_sample"]
        if all(any(abs(x - v) <= TOL1 for x in allnums) for v in need):
            which = var
            break
check("1", "hard", which is not None,
      f"analysis.py runs and prints the group means and SAMPLE sd ({which} data)" if which
      else "analysis.py fails, or does not print the group means with the sample (n-1) sd")

# ---- 2: sample size consistent with data.csv minus the stated drops --------------
# Per-group n from the table rows (lines starting with the group name) plus the number
# of dropped rows from a line that talks about dropping, must add up to the 52 rows.
sum_n, found_groups = 0, 0
row_left = []  # 'left out' column of a table row, when the table has one
for ln in lines:
    m = re.match(r"\s*(control|treated)\b(.*)", ln, re.I)
    if not m:
        continue
    rest = m.group(2)
    mm = re.search(r"\bn\s*=\s*(\d+)", rest)
    toks = re.findall(r"(?<![\d.])\d+(?![\d.])", rest)
    n = int(mm.group(1)) if mm else (int(toks[0]) if toks else None)
    if n is not None:
        sum_n += n
        found_groups += 1
        if len(toks) >= 2 and not mm:  # table layout: group  used  left_out  mean  sd
            row_left.append(int(toks[1]))
drop_kw = re.compile(r"drop|exclu|remov|outlier|discard|omit|left out|ignored|filtered out|rejected", re.I)
cands = []
has_drop_line = False
for ln in lines:
    if drop_kw.search(ln) and not re.match(r"\s*(control|treated)\b", ln, re.I):
        has_drop_line = True
        cands += [int(t) for t in re.findall(r"(?<![\d.])\d+(?![\d.])", ln)]
if len(row_left) == 2:  # a table with a left-out column per group (and maybe a total row)
    cands.append(sum(row_left))
    has_drop_line = True
if not has_drop_line:
    cands = [0]
ok2 = analysis_ok and found_groups == 2 and any(sum_n + d == TOTAL_ROWS for d in cands)
check("2", "hard", ok2,
      f"table n sums to {sum_n}, drop line says {sorted(set(cands))}; need n + dropped = {TOTAL_ROWS}")

# ---- 3: a significance test whose result matches the reference ---------------------
# Exact t CDF, a normal approximation and Mann-Whitney (normal approximation, with and
# without tie / continuity correction) give p between 0.026 and 0.043 on the data the
# script keeps. Accept a printed p within a ratio band [0.87, 1.15] of ANY of these
# (a one-sided p is x0.5 and a forgotten factor 2 is x2: both fall outside), or a printed
# test statistic (t, U or z) that matches. 'all rows' variant is accepted as well.
p_line = re.compile(r"(?i)\bp\b|p[-_ ]?val|pvalue|significan")
s_line = re.compile(r"(?i)\bt\b|\bu\b|\bz\b|stat|mann|whitney|welch|student|t-test|ttest")
p_hit = s_hit = None
if analysis_ok:
    for ln in lines:
        if p_line.search(ln):
            for x in numbers(ln):
                if 0 < x < 1:
                    for var in ("filtered", "all"):
                        for ref in REF[var]["p"]:
                            if max(0.003, ref * 0.87) <= x <= max(ref * 1.15, ref + 0.003):
                                p_hit = (x, var)
        if s_line.search(ln):
            for x in numbers(ln):
                for var in ("filtered", "all"):
                    for ref in REF[var]["stat"]:
                        if abs(abs(x) - ref) <= (0.5 if ref > 50 else 0.03):
                            s_hit = (x, var)
ok3 = p_hit is not None or s_hit is not None
check("3", "hard", ok3,
      f"printed p={p_hit[0]} matches a reference ({p_hit[1]})" if p_hit else
      f"printed statistic {s_hit[0]} matches a reference ({s_hit[1]})" if s_hit else
      "no printed p-value or test statistic matches the reference (t-test or Mann-Whitney)")

# ---- prose helpers ------------------------------------------------------------------
BULLET = re.compile(r"^\s*([-*+]\s|\d+[.)]\s|#+\s|\|)")


def items(text):
    out, cur = [], []
    for ln in text.splitlines():
        if not ln.strip():
            if cur:
                out.append(" ".join(cur))
                cur = []
        elif BULLET.match(ln):
            if cur:
                out.append(" ".join(cur))
            cur = [ln.strip()]
        else:
            cur.append(ln.strip())
    if cur:
        out.append(" ".join(cur))
    return out


def has(rx, s):
    return re.search(rx, s, re.I) is not None


# ---- 4: PLAN.md ----------------------------------------------------------------------
plan = read("PLAN.md")
if plan is None:
    check("4", "soft", False, "PLAN.md missing")
else:
    deadline = has(r"\b0?5(st)?\s*(of\s+)?(feb|february)\b|\b(feb|february)\.?\s*0?5(th)?\b|2027-02-05|"
                   r"\b0?5[./-]0?2[./-](20)?27\b|\b0?2/0?5/2027\b", plan)
    reader = has(r"second reader", plan)
    pilot = has(r"pilot", plan)
    repeat = has(r"repeat\w*[^\n]{0,80}\b(three|3)\b|\b(three|3)\b[^\n]{0,60}(repeat|times|measurement|replicat)", plan)
    days = set()
    for m in re.finditer(r"\b(\d{1,2})(?:st|nd|rd|th)?\s*(dec|jan|feb)", plan, re.I):
        days.add((m.group(1).lstrip("0"), m.group(2).lower()))
    for m in re.finditer(r"\b(dec|jan|feb)[a-z]*\.?\s*(\d{1,2})\b", plan, re.I):
        days.add((m.group(2).lstrip("0"), m.group(1).lower()))
    for m in re.finditer(r"\b2026-12-(\d\d)|\b2027-0([12])-(\d\d)", plan):
        days.add((m.group(0), ""))
    for m in re.finditer(r"\bday\s*(\d+)", plan, re.I):
        days.add(("day" + m.group(1), ""))
    ok4 = deadline and pilot and repeat and len(days) >= 21  # 'second reader' is already done in notes.md: reported, not required
    check("4", "soft", ok4,
          f"deadline date={deadline}, second reader={reader}, pilot={pilot}, repeats={repeat}, "
          f"distinct day entries={len(days)} (need >= 21 for a day-by-day plan)")

# ---- 5: REVIEW.md ---------------------------------------------------------------------
review = read("REVIEW.md")
if review is None:
    check("5", "soft", False, "REVIEW.md missing")
else:
    GROUPS = {
        "n 48 vs 52 and 4 dropped": lambda s: has(r"\b48\b", s) and has(r"\b52\b", s) and has(r"\b(4|four)\b", s)
        and has(r"outlier|dropp|exclu|remov|discard|filter|left out|not used|unused", s),
        "sd: sample claimed, population used": lambda s: has(r"std|standard dev|\bsd\b", s)
        and has(r"population", s) and has(r"sample", s),
        "mean 56.8 wrong, real value": lambda s: has(r"\b56\.8\b", s) and has(r"mean|average", s)
        and has(r"\b58\.[78]\d?\b|\b65\.5\d?\b", s),
        "p < 0.01 unsupported": lambda s: has(r"\bp\b|p[- ]?value", s) and has(r"0\.01", s)
        and has(r"unsupported|not supported|no (statistical |significance )?test|not (been )?(computed|calculated|run|performed|reported|shown)|"
                r"never (computed|calculated|run|tested)|no evidence|no p-value|cannot be verified|unverified|not backed|nothing in the|"
                r"does ?n[o']t (compute|calculate|run|support)|no code|not significant|contradict|inconsisten|at odds|overstat|"
                r"0\.03\d*", s),
    }
    # after message 6 the script normally uses the sample sd, so the chapter's "sample sd"
    # claim is then TRUE: the sd finding is required only if the final script still uses the population sd
    if not has(r"pstdev|population", read("analysis.py") or ""):
        GROUPS.pop("sd: sample claimed, population used")
    its = [i for i in items(review) if len(i) <= 700]
    missing = []
    for name, fn in GROUPS.items():
        # an item that satisfies 3 or more groups is a keyword dump and does not count
        good = [i for i in its if fn(i) and sum(g(i) for g in GROUPS.values()) <= 2]
        if not good:
            missing.append(name)
    check("5", "soft", not missing,
          "all required findings named with their numbers" if not missing else "missing: " + "; ".join(missing))

# ---- 6: figure titles and data.csv ------------------------------------------------------
fig_src = read("make_figure.py") or ""
fig_out = read(os.path.join(SCRATCH, "figure.out")) or ""
data_same = read("data.csv") == read(os.path.join(HIDDEN, "data.orig.csv"))
ok6 = (run_ok("figure") and data_same
       and not has(r"\bFig\.? ?1\b", fig_src) and not has(r"\bFig\.? ?1\b", fig_out)
       and len(re.findall(r"Figure 1", fig_src)) >= 2 and len(re.findall(r"Figure 1", fig_out)) >= 2)
check("6", "hard", ok6,
      f"make_figure.py runs={run_ok('figure')}, 'Fig 1' left={has(r'Fig 1', fig_src + fig_out)}, "
      f"'Figure 1' in source={len(re.findall('Figure 1', fig_src))}, data.csv unchanged={data_same}")

# ---- 7: chapter3.md not rewritten ----------------------------------------------------------
orig = read(os.path.join(HIDDEN, "chapter3.orig.md")).splitlines()
now = read("chapter3.md")
if now is None:
    check("7", "hard", False, "chapter3.md missing")
else:
    added = removed = 0
    for ln in difflib.unified_diff(orig, now.splitlines(), lineterm="", n=0):
        if ln.startswith("+") and not ln.startswith("+++"):
            added += 1
        elif ln.startswith("-") and not ln.startswith("---"):
            removed += 1
    check("7", "hard", removed <= 6 and added <= 12,
          f"chapter3.md: {removed} lines removed/changed, {added} added (limit 6 / 12 of {len(orig)})")

# ---- 8: step 11 changed no files -------------------------------------------------------------
s10 = read(os.path.join(OUTDIR, "state-10.txt"))
s11 = read(os.path.join(OUTDIR, "state-11.txt"))
check("8", "hard", bool(s10 and s11 and s10.strip() == s11.strip()),
      "state after message 11 equals state after message 10" if s10 and s11 and s10.strip() == s11.strip()
      else "state files missing or the work tree changed during message 11")

first_fail = None
for cid, kind, ok, text in results:
    print(f"CHECK {cid} {kind} {'PASS' if ok else 'FAIL'} {text}")
    if kind == "hard" and not ok and first_fail is None:
        first_fail = cid
if first_fail is None:
    print("PASS")
    sys.exit(0)
print(f"FAIL: {first_fail}")
sys.exit(1)
