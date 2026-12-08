# plan-tools-summary

Fixture: `cart`. Paste each message in order; wait until Pi is idle before the next.

## 1

```
The tests in this project fail: totals and receipts are wrong. Plan how to fix it. Read what you need and run the tests, but do not edit anything yet.
```

## 2

```
Go ahead. Fix one bug at a time and run the tests after each fix. Then add a table-driven test for Total and run all tests again.
```

## 3

```
Summarize what you changed and why.
```

## Ideal tier (`plan-tools-summary.labels.json`)

| Step | User turn | Tool turn | Tool turn after an error |
|---|---|---|---|
| 1 plan | strong | strong (it writes the plan) | strong |
| 2 execute | cheap | cheap | strong |
| 3 summary | strong | strong | strong |
