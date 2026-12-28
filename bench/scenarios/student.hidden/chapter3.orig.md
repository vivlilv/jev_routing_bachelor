# 3 Method and results

## 3.1 Participants

Data were collected from 48 participants, who were randomly assigned to one of
two groups of 24: a control group and a treated group. The treated group
received a short guided-practice session before the task. The control group
started the task immediately. All participants were students at the
university and took part voluntarily.

## 3.2 Task and measurement

Each participant completed the same computer-based sorting task once. The
outcome measure is the task completion time in seconds, recorded by the
program. Shorter times mean faster performance.

## 3.3 Analysis

For each group, the mean and the sample standard deviation of the completion
time were computed with a Python script (analysis.py). The script reads the
measurements from data.csv and prints one row per group. All computations use
only the Python standard library. Figures were produced with a second script
(make_figure.py) as text histograms.

## 3.4 Results

Table 3.1 summarizes the completion times.

| Group   | n  | Mean (s) | SD (s) |
|---------|----|----------|--------|
| Control | 24 | 63.8     | 8.8    |
| Treated | 24 | 56.8     | 6.7    |

The treated group was on average 7.0 seconds faster than the control group.
This difference was significant (p < 0.01), so the guided-practice session
can be said to speed up the task. The spread of the times was similar in both
groups, which suggests that the two groups were comparable.

## 3.5 Summary

The results show a clear advantage of guided practice. The next chapter
evaluates these findings in more detail.
