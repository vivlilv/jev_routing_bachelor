"""Display benchmark progress and read the Pi session from outside the sandbox."""

import argparse
from datetime import datetime
import json
import os
from pathlib import Path
import re
import stat
import time


def decode(line):
    try:
        value = json.loads(line)
    except (ValueError, UnicodeError):
        return {}
    return value if isinstance(value, dict) else {}


def terminal_text(text):
    return "".join(char for char in text if char.isprintable() or char in "\n\t")


def brief(text, width):
    line = " ".join(terminal_text(text).split())
    return line if len(line) <= width else line[:width - 1] + "…"


def metadata(data, run):
    return json.loads((data / "runs" / f"{run}.meta.json").read_text())


def open_session(data, run, info):
    sid = info["session_id"]
    out = data / "runs" / f"{run}.out"
    # Unsandboxed runs use the shared session directory. Match the exact UUID.
    for folder in (out / "sessions", data / "sessions"):
        for path in folder.glob(f"*_{sid}.jsonl"):
            try:
                # The sandbox can write here. Only open regular files, never links.
                fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
            except OSError:
                continue
            stream = os.fdopen(fd, "rb")
            if stat.S_ISREG(os.fstat(fd).st_mode):
                return stream
            stream.close()
    return None


def tool_call(block):
    args = block.get("arguments") or {}
    detail = args.get("command") or args.get("path") or ""
    return f"{block.get('name', 'tool')} {detail}".rstrip()


def session_events(entry):
    if entry.get("type") != "message":
        return
    message = entry["message"]
    role = message.get("role")
    if role == "toolResult":
        outcome = "error" if message.get("isError") else "result"
        yield f"{message.get('toolName', 'tool')} {outcome}", ""
    content = message.get("content", [])
    if isinstance(content, str):
        yield role, content
        return
    for block in content:
        if block.get("type") == "toolCall" and role == "assistant":
            yield "tool", tool_call(block)
        if block.get("type") == "text" and role in ("user", "assistant", "toolResult"):
            yield {"toolResult": "output"}.get(role, role), block["text"]


def last_activity(stream, started, now):
    # Only inspect the recent tail. Pi can store large tool results in a single line.
    size = stream.seek(0, os.SEEK_END)
    start = max(0, size - 256 * 1024)
    stream.seek(start)
    if start:
        stream.readline(size - start)
    for line in reversed(stream.read(size - stream.tell()).splitlines()):
        entry = decode(line)
        if entry.get("type") != "message" or entry["message"].get("role") != "assistant":
            continue
        stamp = datetime.fromisoformat(entry["timestamp"]).timestamp()
        if stamp < started:
            break
        for label, detail in reversed(list(session_events(entry))):
            action = detail if label == "tool" else f"{label} response"
            return f"{brief(action, 72)} ({max(0, int(now - stamp))}s ago)"
    return "waiting for Pi activity"


def progress(data, runs):
    now = time.time()
    for run in sorted(runs):
        info = metadata(data, run)
        out = data / "runs" / f"{run}.out"
        phase, step, baseline, start, task = (out / "progress").read_text().split("\n", 4)
        started = int(start)
        count, cost, last = 0, 0.0, {}
        with (data / "runs" / f"{run}.jsonl").open("rb") as log:
            for line in log:
                row = decode(line)
                if row:
                    count += 1
                    cost += row.get("cost") or 0
                    last = row
        model = brief((last.get("model") or info["arm"]).rsplit("/", 1)[-1], 48)
        warning = " · 80+ requests" if count >= 80 else ""
        status = f" · HTTP {last['status']}" if last.get("status") else ""
        if phase == "message":
            stream = open_session(data, run, info)
            activity = "waiting for Pi session"
            if stream is not None:
                with stream:
                    activity = last_activity(stream, started, now)
            position = f"message {step} · {brief(task, 90)}"
            requests = f"{max(0, count - int(baseline))} this message / {count} total"
            details = f" · {activity}"
        else:
            position, requests, details = f"{phase} ({step})", f"{count} total", ""
        print(f"  {run} · {model} · {position} · {max(0, int(now - started))}s"
              f" · {requests} requests · ${cost:.4f}{status}{warning}{details}")


def finished(info):
    return info["status"] != "aborted" or info["reason"] != "worker exited before reporting"


def watch(data, run, follow):
    if not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_-]*", run):
        raise SystemExit("watch: invalid run ID")
    try:
        info = metadata(data, run)
    except FileNotFoundError:
        raise SystemExit(f"watch: unknown run {run}") from None

    stream = open_session(data, run, info)
    while stream is None and follow and not finished(info):
        time.sleep(0.5)
        info = metadata(data, run)
        stream = open_session(data, run, info)
    if stream is None:
        if not finished(info):
            raise SystemExit(f"watch: {run} has no Pi transcript yet. Use --follow to wait.")
        outcome = info["reason"] or info["status"]
        raise SystemExit(f"watch: no Pi transcript for {run} ({outcome})")

    with stream:
        while True:
            position = stream.tell()
            line = stream.readline()
            if line.endswith(b"\n"):
                for label, detail in session_events(decode(line)):
                    print(terminal_text(f"[{label}] {detail}").rstrip(), flush=True)
            elif not follow:
                break
            else:
                stream.seek(position)
                follow = not finished(metadata(data, run))
                if follow:
                    time.sleep(0.5)


def main():
    parser = argparse.ArgumentParser()
    commands = parser.add_subparsers(dest="command", required=True)
    live = commands.add_parser("progress")
    live.add_argument("data", type=Path)
    live.add_argument("runs", nargs="+")
    chat = commands.add_parser("watch", prog="bench/run.sh watch")
    chat.add_argument("data", type=Path, help=argparse.SUPPRESS)
    chat.add_argument("run", metavar="RUN_ID")
    chat.add_argument("--follow", action="store_true", help="wait for new messages")
    args = parser.parse_args()
    if args.command == "progress":
        progress(args.data, args.runs)
    else:
        watch(args.data, args.run, args.follow)


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        raise SystemExit(130) from None
