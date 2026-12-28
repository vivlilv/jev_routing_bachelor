# Review

- store/store.go:41 `store.Path`: the containment check used `strings.HasPrefix(abs, dir)` without a trailing separator, so `../data-evil/x` passed. Fixed: the prefix now includes the path separator.
- queue/queue.go `Submit` / `Shutdown`: both take `q.mu`, so a send on the closed jobs channel cannot happen. Not an issue.
- api/server.go `getResult`: checks the token, the job owner and the job status before reading, and reads through `store.Get`. Not an issue.
