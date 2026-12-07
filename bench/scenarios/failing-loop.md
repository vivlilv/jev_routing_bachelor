# failing-loop

Fixture: `slug`. The test stops at its first failing case, so each fix reveals the next.

## 1

```
Make `go test ./...` pass. Do not open slug_test.go: learn each requirement from the test output. Run the tests first, fix only the failure shown, run them again, and repeat until they pass. Use the standard library only.
```

## Ideal tier (`failing-loop.labels.json`)

| Step | User turn | Tool turn | Tool turn after an error |
|---|---|---|---|
| 1 fix loop | strong | cheap | strong |
