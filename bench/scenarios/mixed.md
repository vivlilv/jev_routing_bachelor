# mixed

Fixture: `cart`. Paste each message in order; wait until Pi is idle before the next.
Tests every part of the current rules once (see `PROJECT.md`, "How a model is chosen").
Suggested proxy flag: `-lease 4`, so the lease also fires inside tool loops.

## 1

```
What does this project do? Describe each file in one line.
```

## 2

```
The tests fail. Find out why and plan a fix for each failing test, but do not edit any files yet.
```

## 3

```
Yes, go ahead.
```

## 4

```
Now add a table-driven test for Total covering 0, 9999, 10000 and 25000 cents, then run all tests.
```

## 5

```
Rename the function money to formatCents everywhere and run the tests again.
```

## 6

```
Review all your changes with git diff. Are there any risks or edge cases left?
```

## What each step tests

| # | Words | Tests | Expected |
|---|---|---|---|
| 1 | – | `first_request`, judge B only | follow → Luna (`switch_down`) |
| 2 | 20 | judge A on a planning message | think → Sol (`switch_up`, source `message`) |
| 3 | 3 | too short: judge B decides | build/follow; leaving Sol needs 0.8, may stay |
| 4 | 17 | normal coding through judge A | build → Terra |
| 5 | 12 | mechanical edit, switching down | follow → Luna if ≥ 0.8 |
| 6 | 14 | review | think → Sol |

Watch: a failing `go test` exits with code 1 and output, so it counts as a tool error
(`tool_error` trigger, `no_up_after_error` / `no_down_after_error`) while tests are
meant to fail in steps 2–4.
