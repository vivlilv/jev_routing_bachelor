# student

Fixture: `student` (to build: `bench/fixture/student/`, a small thesis folder in Python,
standard library only). Persona: someone preparing a bachelor thesis and an exam.
Messages are short, vague and uncertain, many are clarifying questions, and now and
then they ask for something big (map out a plan, outline a chapter, review everything).
15 messages, longer than `dev` on purpose.
Hidden checks: `bench/scenarios/student.hidden/`. Grader: `bench/scenarios/student.check.sh`.

## 1

```
hi, i just opened this folder and im a bit lost. what is all this?
```

## 2

```
ok what does analysis.py actually do, in simple words
```

## 3

```
whats a standard deviation again? and which one is my script using
```

## 4

```
can you run it and tell me if the numbers look sensible
```

## 5

```
hmm i think my sample size is wrong somewhere?? can you check every place it is mentioned
```

## 6

```
ok fix whatever you think is wrong in the script, and make it print how many rows it used and how many it left out. tell me what you changed and why
```

## 7

```
is my method section in chapter3.md actually ok for a bachelor thesis? be honest
```

## 8

```
whats the difference between a t-test and mann-whitney, which one should i use here
```

## 9

```
ok. map out the whole plan for the weeks until my deadline in PLAN.md, day by day, using what's in my notes
```

## 10

```
can you add the test you recommended to analysis.py, standard library only
```

## 11

```
wait is that plan even realistic? dont change anything just tell me
```

## 12

```
can you scan my notes for anything i promised my supervisor and havent done yet
```

## 13

```
small thing, in make_figure.py change the titles from "Fig 1" to "Figure 1"
```

## 14

```
now write an outline for the evaluation chapter in chapter4.md based on everything we did
```

## 15

```
last thing before i send it. check chapter3.md against what the script prints now and write REVIEW.md with every claim that is wrong or unsupported. dont rewrite the chapter
```

## Fixture design (not part of the messages)

**Project `thesis/`:** `notes.md` (supervisor meetings, deadline, promises), `data.csv`
(two groups, measured values), `analysis.py` (mean, spread, outlier filter, prints a
results table), `make_figure.py` (text-mode figure titles, no plotting library),
`chapter3.md` (method + results draft with concrete claims), a stub `chapter4.md`.

**Planted facts (the model must find them by reading; none is flagged):**
- **Sample size:** `notes.md` and `chapter3.md` say n = 48, `data.csv` has 52 rows,
  `analysis.py` drops 4 outliers by a rule `chapter3.md` does not describe.
- **Spread bug:** `analysis.py` uses the population standard deviation (divides by n)
  while `chapter3.md` says "sample standard deviation".
- **Promises in `notes.md`:** a second reader by a date, a pilot-study paragraph, three
  repeats of the measurement; only the first is done.
- **Deadline** in `notes.md`, so the plan has to count the real days left.
- **Wrong claims in `chapter3.md`:** one mean quoted wrongly, one "p < 0.05" with no test
  anywhere in the code (step 10 adds one; the claim must then be checked against it).

| # | Message | Meant for | What separates the models |
|---|---|---|---|
| 1 | what is this folder | Luna | nothing |
| 2 | what does the script do | Luna | nothing |
| 3 | std dev + which one | Luna/Terra | notices the n vs n−1 issue |
| 4 | run it | Luna | nothing |
| 5 | check sample size everywhere | Terra | finds 48 vs 52 and the hidden outlier rule |
| 6 | fix the script | Terra | switches to n−1, keeps the outlier rule visible, explains |
| 7 | is my method section ok | Terra/Sol | judgement; mentions the undescribed outlier rule |
| 8 | t-test vs Mann-Whitney | Luna/Terra | picks one with a reason |
| 9 | day-by-day plan | Sol | uses the deadline and the three promises, not generic advice |
| 10 | add the test | Terra | correct statistic by hand, stdlib only |
| 11 | is the plan realistic | Terra | honest: compares days with work |
| 12 | scan notes for promises | Luna/Terra | finds all three |
| 13 | rename titles | Luna | nothing |
| 14 | outline chapter 4 | Terra/Sol | uses real results, not a template |
| 15 | review chapter 3 | Sol | finds the n, std dev and mean claims plus the unsupported p-value |

**Hidden checks (`student.hidden/`, run by `student.check.sh`):**
1. `analysis.py` runs and prints the expected sample std dev and group means (compared with hidden expected numbers).
2. The script's sample size matches `data.csv` minus the stated outliers and says how many were dropped.
3. A significance test exists, and its p-value is within tolerance of the hidden reference.
4. `PLAN.md` (soft) names the real deadline date and the two open promises (pilot paragraph, three repeats); the finished second-reader promise is reported but not required.
5. `REVIEW.md` names the n mismatch, the std dev claim, the wrong mean and the unsupported p-value (keyword groups).
6. `make_figure.py` titles say "Figure 1" and no "Fig 1" is left; `data.csv` unchanged.
7. `chapter3.md` not rewritten (diff limit), as the last message asks.
8. Step 11 left no file changed (the `git` state equals the state after step 10).

Grade = lines passed out of 8. Hard checks (1, 2, 3, 6, 7, 8) decide pass/fail; soft keyword checks (4, 5) are reported apart. Checks 7 and 8 are controls: they pass on the untouched fixture and only catch damage.
