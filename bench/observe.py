"""Display benchmark progress and read the Pi session from outside the sandbox."""

import argparse
from datetime import datetime
import json
import os
from pathlib import Path
import re
import stat
import time
import unicodedata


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


def tail_lines(stream, limit):
    size = stream.seek(0, os.SEEK_END)
    start = max(0, size - limit)
    stream.seek(start)
    if start:
        stream.readline(size - start)
    return reversed(stream.read(size - stream.tell()).splitlines())


def last_activity(stream, started):
    # Pi can store large tool results in a single line.
    for line in tail_lines(stream, 256 * 1024):
        entry = decode(line)
        if entry.get("type") != "message" or entry["message"].get("role") != "assistant":
            continue
        stamp = datetime.fromisoformat(entry["timestamp"]).timestamp()
        if stamp < started:
            break
        for label, detail in reversed(list(session_events(entry))):
            return f"{label.capitalize()} · {brief(detail, 120)}"
    return "Waiting for Pi activity"


def last_request(out, completed):
    # The usage log is appended after the response. The proxy also logs the
    # dispatch immediately so the clock can include an in-flight request.
    try:
        with (out / "proxy.log").open("rb") as stream:
            for line in tail_lines(stream, 16 * 1024):
                marker = re.search(rb"\bupstream_start (\S+) (\S+)$", line)
                if marker:
                    stamp, model = (part.decode("ascii") for part in marker.groups())
                    return datetime.fromisoformat(stamp).timestamp(), model
    except FileNotFoundError:
        pass
    if "ts" in completed:
        return datetime.fromisoformat(completed["ts"]).timestamp(), completed.get("model", "")
    return None, ""


def duration(seconds):
    minutes, seconds = divmod(max(0, int(seconds)), 60)
    hours, minutes = divmod(minutes, 60)
    if hours:
        return f"{hours}h {minutes:02}m"
    if minutes:
        return f"{minutes}m {seconds:02}s"
    return f"{seconds}s"


def fit(text, width):
    """Clip to terminal cells so a row never wraps."""
    cells = 0
    for index, char in enumerate(text):
        size = 0 if unicodedata.combining(char) else 1 + (unicodedata.east_asian_width(char) in ("W", "F"))
        cells += size
        if cells >= width:
            return text[:index] + "…"
    return text


def progress_rows(data, runs, wide):
    now = time.time()
    rows = []
    for run in sorted(runs):
        info = metadata(data, run)
        out = data / "runs" / f"{run}.out"
        phase, step, _, started, task = (out / "progress").read_text().split("\n", 4)
        current, total = map(int, step.split("/"))
        completed = current - (phase == "message")
        filled = completed * 10 // total if total else 0
        bar = f"[{'█' * filled}{'░' * (10 - filled)}]"
        count, cost, last = 0, 0.0, {}
        with (data / "runs" / f"{run}.jsonl").open("rb") as log:
            for line in log:
                row = decode(line)
                if row:
                    count += 1
                    cost += row.get("cost") or 0
                    last = row
        requested, model = last_request(out, last)
        arm = info["arm"]
        label = arm.title()
        if arm == "jev":
            tier = model.rsplit("/", 1)[-1].removesuffix("-pro").rsplit("-", 1)[-1]
            label = f"JEV → {brief(tier.title(), 9)}" if tier else "JEV"
        age = f"{duration(now - requested)} ago" if requested is not None else "—"
        elapsed = duration(now - info.get("started_at", int(started)))
        money = f"${cost:.4f}"
        if wide:
            stats = [f" {label:<15} {bar} {step:>5}  {money:>9}  {age:>13}  {elapsed:>8}"]
        else:
            stats = [f" {label}  {bar} {step}", f" {money} · Last {age} · Run {elapsed}"]
        detail = f"Task {current} · {brief(task, 140)}" if phase == "message" else phase.capitalize()
        if phase == "message":
            stream = open_session(data, run, info)
            activity = "Waiting for Pi session"
            if stream is not None:
                with stream:
                    activity = last_activity(stream, int(started))
        else:
            activity = ""
        warning = f" · {count} requests" if count >= 80 else ""
        stats += [f"   {detail}", f"   {activity}" if activity else "", f"   {run}{warning}"]
        rows.append([line for line in stats if line])
    return rows


def progress(data, runs, dashboard):
    columns, height = os.get_terminal_size() if dashboard else (80, 999)
    wide = columns >= 72
    header = f"BENCHMARK · {len(runs)} active"
    lines = [header, ""]
    if wide:
        lines.append(" MODEL           TASK PROGRESS           COST   LAST REQUEST  RUN TIME")
    all_rows = progress_rows(data, runs, wide)
    for index, rows in enumerate(all_rows):
        # Leave space for the hidden-run count at the bottom of short terminals.
        if len(lines) + len(rows) + 2 > height:
            lines.append(f" +{len(all_rows) - index} more active runs")
            break
        lines.extend(rows)
    frame = "\n".join(fit(line, max(1, columns - 1)) for line in lines[:height])
    if dashboard:
        print(f"\x1b[H{frame}\x1b[J", end="", flush=True)
    else:
        print(frame)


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
    live.add_argument("--dashboard", action="store_true")
    live.add_argument("data", type=Path)
    live.add_argument("runs", nargs="+")
    chat = commands.add_parser("watch", prog="bench/run.sh watch")
    chat.add_argument("data", type=Path, help=argparse.SUPPRESS)
    chat.add_argument("run", metavar="RUN_ID")
    chat.add_argument("--follow", action="store_true", help="wait for new messages")
    args = parser.parse_args()
    if args.command == "progress":
        progress(args.data, args.runs, args.dashboard)
    else:
        watch(args.data, args.run, args.follow)


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        raise SystemExit(130) from None
