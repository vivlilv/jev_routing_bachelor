# JEV routing for Pi

A Go proxy between the Pi coding agent and OpenRouter. On chosen
moments it asks JEV (TypeSafe's System One classifier) how much judgement the next piece of
work needs, and routes the request to a cheap, middle or strong model. Bachelor thesis
project: does this save money without losing quality?

## Where to read what

| File | Answers |
|---|---|
| `PROJECT.md` | **What is true now:** design, scope, status, next steps |
| `DECISIONS.md` | **How we got here:** dated decisions and why (history, not the plan) |
| `GLOSSARY.md` | Terms |
| `bench/README.md` | How to run the benchmark |
| `research/map-pdf.md` | Index of the research notes and PDFs |

## Layout

- `proxy/go/`: the routing proxy (Go)
- `bench/`: benchmark: fixture projects, scenarios, launcher, summary tools
- `research/`: notes and PDFs

## Run the proxy

1. Put the JEV key in `.env` at the repo root: `jev_api_key=…` (never commit it). The
   proxy loads `../../.env` relative to its working folder, so run it from `proxy/go`.
2. Start it (listens on `127.0.0.1:9999`):

   ```sh
   cd proxy/go
   go run . -mode=adaptive -log requests.jsonl        # JEV routing
   go run . -mode=fixed -tier terra -log requests.jsonl  # one model, no JEV
   ```

   Flags: `-mode adaptive|fixed|sticky`, `-tier luna|terra|sol` (fixed only), `-lease N`
   (tool rounds before JEV is asked again, default 8, 0 = off), `-log`, `-record <dir>`,
   `-preflight` (check flags and key, then exit).
3. Point Pi at it: a provider in `~/.pi/agent/models.json` with
   `"baseUrl": "http://127.0.0.1:9999/v1"`, `"api": "openai-completions"` and
   `"compat": { "sendSessionAffinityHeaders": true, "sessionAffinityFormat": "openrouter" }`.
   Pi's OpenRouter key passes through the proxy; the proxy never stores it. The `--model`
   you give Pi doesn't matter: the proxy replaces it.

## Tests

```sh
cd proxy/go && go vet ./... && go test ./...
cd bench && go test ./...
```

Logs, recordings and benchmark data hold your prompts: they are gitignored
(`*.jsonl`, `bench/data/`). Don't share them unredacted.
