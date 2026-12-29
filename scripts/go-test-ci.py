#!/usr/bin/env python3
"""Run `go test` in CI, streaming output live and emitting GitHub ::error annotations.

Why: raw `go test` output is hidden behind GitHub log downloads (requires auth), so
without workflow annotations a failing or timed-out test only shows "Process completed
with exit code 1". This wrapper preserves the exact `go test` exit code while publishing:
- an annotation per failed Go test (`--- FAIL: TestX`) with its assertion message lines;
- an annotation on package timeout (`panic: test timed out`) listing hung test names;
- a concise Markdown failure summary in $GITHUB_STEP_SUMMARY (when running in Actions).

Usage (all args after `--` are passed verbatim to go test, or plain args):
    python3 ../scripts/go-test-ci.py -- go test -race -count=1 -timeout=5m ./...
"""
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path

FAIL_RE = re.compile(r"^\s*--- FAIL: (\S+) \(([0-9.]+)s\)")


def esc_data(s: str) -> str:
    return s.replace("%", "%25").replace("\r", "%0D").replace("\n", "%0A")


def esc_prop(s: str) -> str:
    return esc_data(s).replace(":", "%3A").replace(",", "%2C")


def analyze_log(text: str) -> tuple[list[tuple[str, str]], list[str]]:
    """Return ([(test_name, message)], [timeout_summary_lines])."""
    lines = text.splitlines()
    msgs_by_test: dict[str, list[str]] = {}
    fail_order: list[tuple[str, str]] = []
    current: str | None = None
    recent_msgs: list[str] = []

    for line in lines:
        run_m = re.match(r"^=== RUN\s+(\S+)", line)
        if run_m:
            current = run_m.group(1)
            msgs_by_test.setdefault(current, [])
            continue
        m = FAIL_RE.match(line)
        if m:
            name = m.group(1)
            msgs = msgs_by_test.get(name) or recent_msgs[-5:]
            snippet = " | ".join(msgs[:3]) if msgs else f"test failed (see log, duration {m.group(2)}s)"
            fail_order.append((name, snippet))
            if current == name:
                current = None
            continue
        pm = re.match(r"^\s*--- (?:PASS|SKIP): (\S+)", line)
        if pm:
            if current == pm.group(1):
                current = None
            continue
        msg = re.match(r"^\s{4,}.*\.go:\d+:\s*(.+)$", line)
        if msg:
            val = msg.group(1).strip()
            recent_msgs.append(val)
            if current is not None:
                msgs_by_test.setdefault(current, []).append(val)

    failures: list[tuple[str, str]] = []
    seen: set[str] = set()
    for name, snippet in fail_order:
        if name not in seen:
            seen.add(name)
            failures.append((name, snippet))

    timeout_lines: list[str] = []
    idx = text.find("panic: test timed out")
    if idx != -1:
        tail = text[idx:].splitlines()
        for line in tail[1:]:
            if line.strip() == "":
                break
            timeout_lines.append(line.strip())
            if len(timeout_lines) >= 12:
                break
        stack_hits = [l.strip() for l in tail if ".go:" in l and "testing.go" not in l][:6]
        timeout_lines.extend(stack_hits)

    return failures, timeout_lines


def main() -> int:
    args = sys.argv[1:]
    if args and args[0] == "--":
        args = args[1:]
    if not args:
        args = ["go", "test", "-race", "-count=1", "-timeout=5m", "./..."]

    default_log = str(Path(tempfile.gettempdir()) / "musicbox-go-test-ci-output.log")
    log_path = Path(os.environ.get("GO_TEST_CI_LOG", default_log))
    return _run_streaming(args, log_path)


def _run_streaming(args: list[str], log_path: Path) -> int:
    proc = subprocess.Popen(
        args,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        errors="replace",
        bufsize=1,
    )
    captured: list[str] = []
    assert proc.stdout is not None
    with open(log_path, "w", encoding="utf-8") as f:
        for line in proc.stdout:
            sys.stdout.write(line)
            sys.stdout.flush()
            f.write(line)
            captured.append(line)
    rc = proc.wait()

    text = "".join(captured)
    failures, timeouts = analyze_log(text)

    for name, msg in failures:
        short_msg = msg if len(msg) <= 900 else msg[:900] + "..."
        print(f"::error title=Go test failed ({esc_prop(name)})::{esc_data(short_msg)}", flush=True)
    if timeouts:
        summary = " / ".join(l for l in timeouts if not l.endswith(".go:"))[:900]
        if not summary:
            summary = " ".join(timeouts)[:900]
        print(f"::error title=Go test timed out::{esc_data(summary)}", flush=True)

    step_summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if rc != 0 and step_summary:
        out = ["### Backend `go test` failure summary\n"]
        if failures:
            out.append("| Test | Message |")
            out.append("| --- | --- |")
            for name, msg in failures[:20]:
                clean = msg.replace("|", "\\|")[:500]
                out.append(f"| `{name}` | {clean} |")
        if timeouts:
            out.append("\n**Package timeout stack:**\n```")
            out.extend(timeouts[:20])
            out.append("```")
        if not failures and not timeouts:
            tail = [l for l in text.splitlines() if "FAIL" in l or "panic" in l][:20]
            out.append("```\n" + "\n".join(tail) + "\n```")
        with open(step_summary, "a", encoding="utf-8") as sf:
            sf.write("\n".join(out) + "\n")

    return rc


if __name__ == "__main__":
    sys.exit(main())
