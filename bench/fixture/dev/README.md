# jobq

A small job queue with an HTTP API.

```sh
JOBQD_TOKENS=secret go run ./cmd/jobqd
curl -H 'Authorization: Bearer secret' -d '{"payload":"hello"}' localhost:8080/jobs
```

Settings are read from `JOBQD_ADDR` (default `127.0.0.1:8080`), `JOBQD_DATA` (result
directory, default `data`) and `JOBQD_TOKENS` (comma-separated bearer tokens).
See `docs/DESIGN.md` for the design.
