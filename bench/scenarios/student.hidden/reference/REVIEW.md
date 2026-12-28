# Review of chapter 3

- Sample size: the chapter says n = 48 (two groups of 24), but data.csv has 52 rows. analysis.py silently drops 4 outliers (values outside 20-120 s), leaving 25 and 23. The rule is not described in the chapter.
- Standard deviation: the chapter says "sample standard deviation", but the old script used the population version (divides by n). The sample sd is 8.79 and 6.71.
- Mean: the treated group mean is quoted as 56.8 s, but the data give 58.81 s.
- Significance: "p < 0.01" is unsupported, no test was in the code. The new Welch test gives p = 0.031, which is not below 0.01.
