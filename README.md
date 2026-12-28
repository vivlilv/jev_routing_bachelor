# Jev-assisted model routing for the Pi coding agent

A developer may want a strong model to plan a change and a cheaper one to carry out routine edits. Can a coding agent make that switch during a session without spending more on repeated input or missing a requirement?

This repository contains the Go proxy and benchmark for Volodymyr Boiko's bachelor's thesis, *Evaluating Jev-Assisted Model Routing for the Pi Coding Agent*, at Vytautas Magnus University.

## How a request moves through the system

```text
Pi ──► Go proxy ──► OpenRouter ──► selected coding model
          │  ▲
          ▼  │
          Jev
```

Pi sends its conversation and tool definitions to the proxy. At selected points, the proxy asks Jev to classify a compact description of the work as `follow`, `build` or `think`. The proxy applies confidence thresholds and session rules to decide whether to keep the current model or switch. The coding model receives Pi's full request through OpenRouter.

Switching can affect how much of the conversation the next model can reuse from its prompt cache. The benchmark records charges, token usage, cache hits, model changes and elapsed time so that a complete workflow can be compared across strategies.

## Where to start

| Question | Source |
|---|---|
| When does the proxy call Jev? | [Request handling](proxy/go/main.go) |
| What does Jev see? | [Context selection](proxy/go/dossier.go) and [classification](proxy/go/jev_routing.go) |
| Who decides when to switch? | [Selection rules](proxy/go/rules.go) |
| What did the agent have to do? | [Developer scenario](bench/scenarios/dev.md) and [student scenario](bench/scenarios/student.md) |
| How was success measured? | [Developer checks](bench/scenarios/dev.check.sh) and [student checks](bench/scenarios/student.hidden/grade.py) |
| How are runs launched and summarised? | [Runner](bench/run.sh) and [summary tool](bench/summarize/main.go) |

## What the experiment covered

The main comparison used a ten-message Go job queue task. It compared adaptive routing with fixed Luna, Terra and Sol. The student workflow used a Python data analysis project for preliminary calibration.

In the recorded developer comparison, adaptive routing and fixed Sol both passed eight hard checks. Their recorded coding-model charges were $0.5818 and $1.9044 respectively, excluding Jev fees. Fixed Luna also passed all eight checks. Fixed Terra timed out during review. Each strategy ran once in this batch, so the figures describe one workflow and do not establish typical savings.

## Inspect the implementation locally

The proxy and benchmark are separate Go modules. With Go 1.22 or later, run these commands from the repository root to check the proxy and benchmark utilities without launching a paid experiment.

```sh
(cd proxy/go && go test ./...)
(cd bench && go test ./prompts ./summarize)
```

The benchmark fixtures contain deliberately incomplete projects. The scenario graders assess the changes made by Pi.

## Run the proxy

For adaptive routing, supply `jev_api_key` through the environment or a local, untracked `.env` file in the repository root. The proxy uses `openrouter_api_key` when configured and otherwise forwards Pi's OpenRouter authorization.

```sh
cd proxy/go
go run . -mode=adaptive -log requests.jsonl
```

Configure Pi's provider to use `http://127.0.0.1:9999/v1` with the `openai-completions` API and OpenRouter-style session affinity headers. For a fixed-model comparison, start the proxy with `-mode=fixed -tier sol` instead.

Live runs require provider access and incur API charges. See the [benchmark instructions](bench/README.md) for the Linux sandbox, setup and run options. Keep credentials, raw request logs and session recordings private.

[Design decisions](DECISIONS.md) document how the prototype evolved.
