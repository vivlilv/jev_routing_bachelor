# JEV routing benchmark

Record one real Pi run per scenario, then replay its decision points offline.
`data/` holds your prompts: it is gitignored, never commit or share it.

## Record a scenario

`<name>` is `plan-tools-summary`, `trivial` or `failing-loop`.

Terminal 1 (stop any other proxy first; port 9999):

```sh
~/bach/bench/setup.sh <name>
cd ~/bach/proxy/go
go run . -mode=adaptive -log ~/bach/bench/data/<name>.jsonl -record ~/bach/bench/data/<name>/
```

Terminal 2:

```sh
cd ~/bach/bench/data/work/<name>
pi --provider bachelor-proxy --model deepseek/deepseek-v4-flash -nc -ne -ns -np --no-mcp
```

Paste the messages from `scenarios/<name>.md` in order, waiting for Pi to finish
each one. Quit Pi, then stop the proxy with Ctrl+C. Restart both for the next scenario.

The Pi flags drop AGENTS.md/CLAUDE.md, extensions, skills, prompt templates and
MCP, so your personal files stay out of the recording and runs are comparable.
The `--model` value doesn't matter: the proxy rewrites it.

## Labels

`scenarios/<name>.labels.json` gives the ideal tier per request. `steps[i]` applies
from the (i+1)th user message until the next one:

- `user`: the request whose last message is that user message
- `tool`: a later request in the step
- `tool_error`: a later request whose newest tool result is an error

`strong` means the `complex` tier's model, `cheap` means any other model.
These are judgement calls; edit them if you disagree.
