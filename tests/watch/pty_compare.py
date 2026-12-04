#!/usr/bin/env python3
"""Exercise the two watch screens against the same controlled transcript in private PTYs."""

import argparse
import contextlib
import http.server
import io
import json
import os
from pathlib import Path
import re
import shlex
import signal
import subprocess as sp
import sys
import tarfile
import tempfile
import termios
import threading
import time
from urllib.parse import parse_qs, urlsplit


PIN = "544c5d4eef99a3cdfa4c1c1787f855adf4a2b070"
STAMP = "2026-02-04T02:30:01Z"
ESC = re.compile(r"\x1b\[[0-?]*[ -/]*[@-~]")


def verify_donor(donor, temp):
    """Verify every internal JS import used by watch against an emit from the pinned tree."""
    source = temp / "pinned"
    source.mkdir()
    archive = sp.check_output([
        "git", "-C", donor, "archive", PIN, "src", "tsconfig.json", "tsconfig.build.json",
        "package.json", "package-lock.json",
    ])
    with tarfile.open(fileobj=io.BytesIO(archive)) as files:
        files.extractall(source, filter="data")
    modules = donor / "node_modules"
    (source / "node_modules").symlink_to(modules)
    lock = json.loads((source / "package-lock.json").read_text())["packages"]
    for name in ("typescript", "zod", "@earendil-works/pi-tui"):
        actual = json.loads((modules / name / "package.json").read_text())["version"]
        assert actual == lock[f"node_modules/{name}"]["version"], (name, actual)
    sp.run(["node", modules / "typescript/bin/tsc", "-p", source / "tsconfig.build.json"],
           check=True, timeout=30)
    dist = (donor / "dist").resolve()
    entry = dist / "adapters/watch/watch.js"
    pending, checked = [entry], set()
    while pending:
        path = pending.pop().resolve()
        if path in checked:
            continue
        checked.add(path)
        compiled = (source / "dist" / path.relative_to(dist)).read_bytes()
        assert path.read_bytes() == compiled, f"Artifact does not match {PIN}: {path}"
        imports = re.findall(rb"\bfrom [\"'](\.[^\"']+)[\"']", compiled)
        pending.extend(path.parent / name.decode() for name in imports)
    print(f"donor {PIN}: verified {len(checked)} watch artifacts against pinned emit", flush=True)
    return entry


def event(kind, **payload):
    return kind, payload


MARKDOWN = "## Review heading\n\n**Verified answer** and `inline`.\n\n```go\nfmt.Println(\"CODE_MARKER\")\n```"
RECORDED = {
    "sf-10": [event("prompt", text="Read the project")]
    + [event("text", text=f"Older passage {i:02d}") for i in range(1, 21)]
    + [event("text", text=MARKDOWN)],
    "sf-20": [event("prompt", text="Review the other checkout"),
              event("tool_call", tool="inspect", call_id="call-1", subject="inspect report",
                    args={"command": "inspect report\nEXPANDED_ONLY"}),
              event("tool_result", tool="inspect", call_id="call-1", subject="completed inspection")],
    "sf-30": [],
}


def go_event(session, seq, kind, value):
    """Encode the shared scenario as the current Go Operator journal schema."""
    payload = dict(value)
    if kind == "prompt":
        kind, payload = "turn_accepted", {"prompt": value["text"]}
    elif kind in ("text", "tool_call", "tool_result"):
        payload = {"kind": kind, "text": value.get("text", ""),
                   "tool": value.get("tool", ""), "tool_id": value.get("call_id", "")}
        if kind == "tool_call":
            payload["text"] = value["args"]["command"]
        if kind == "tool_result":
            payload["text"] = value["subject"]
        kind = "output"
    return {"session_id": session, "seq": seq, "kind": kind, "prompt_number": 1,
            "created_at": STAMP, "payload": payload}


class Fixture(http.server.ThreadingHTTPServer):
    """Serve matched daemon replies and release live events on explicit test actions."""

    daemon_threads = True

    def __init__(self, mode, root):
        super().__init__(("127.0.0.1", 0), Handler)
        self.mode, self.root = mode, str(root)
        self.changed = threading.Condition()
        self.journals = {name: list(entries) for name, entries in RECORDED.items()}
        self.fault = None
        self.closed = False
        self.requests = []

    @property
    def url(self):
        return f"http://127.0.0.1:{self.server_port}"

    def publish(self, text):
        with self.changed:
            self.journals["sf-10"].append(event("text", text=text))
            self.changed.notify_all()

    def set_fault(self, fault):
        with self.changed:
            self.fault = fault
            self.changed.notify_all()

    def rows(self):
        for number, agent, status, description in (
            (1, "reviewer", "running", "Review project"), (2, "builder", "idle", "Build report"),
            (3, "auditor", "error", "Audit result"),
        ):
            yield {"id": f"sf-{number * 10}", "session_id": f"sf-{number * 10}",
                   "orchestrator_id": f"orch-{number}", "local_session_id": "sf-1",
                   "agent": agent, "status": status, "description": description,
                   "backend": "fixture", "created_at": STAMP}


class Handler(http.server.BaseHTTPRequestHandler):
    """Record project and caller filters and deliver SSE without a donor daemon."""

    def log_message(self, *_):
        pass

    def reply(self, status, data):
        body = json.dumps(data).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        fixture = self.server
        target = urlsplit(self.path)
        query = parse_qs(target.query)
        fixture.requests.append((target.path, query, self.headers.get("Accept")))
        prefix = "/sessions" if fixture.mode == "donor" else "/api/v1/sessions"
        needs_project = target.path == prefix or fixture.mode == "go"
        if query.get("caller") != ["observer"] or (needs_project and query.get("project") != [fixture.root]):
            self.reply(400, {"error": "incorrect caller or project query"})
        elif target.path == prefix:
            if fixture.fault == "network":
                self.connection.shutdown(2)
            elif fixture.fault == "policy":
                self.reply(403, {"error": "observer policy revoked"})
            else:
                self.reply(200, {"sessions": list(fixture.rows()), "caller": "observer"})
        elif target.path.startswith(prefix + "/") and target.path.endswith("/events"):
            session = target.path.split("/")[-2]
            if fixture.fault == "policy" or session not in fixture.journals:
                self.reply(404, {"error": "session unavailable"})
            else:
                self.stream(session, int(query.get("after_seq", [0])[0]))
        else:
            self.reply(404, {"error": "unexpected route"})

    def stream(self, session, seq):
        fixture = self.server
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        try:
            self.wfile.write(b": fixture keepalive\n\n")
            while True:
                with fixture.changed:
                    fixture.changed.wait_for(lambda: fixture.closed or fixture.fault == "policy" or
                                             len(fixture.journals[session]) > seq)
                    if fixture.closed or fixture.fault == "policy":
                        return
                    kind, payload = fixture.journals[session][seq]
                seq += 1
                row = {"kind": kind, "prompt_number": 1, **payload}
                if fixture.mode == "go":
                    row = go_event(session, seq, kind, payload)
                self.wfile.write(f"id: {seq}\ndata: {json.dumps(row)}\n\n".encode())
                self.wfile.flush()
        except (BrokenPipeError, ConnectionResetError):
            return


def run_child(temp, command):
    """Measure the child PTY modes before and after the foreground watch command."""
    temp = Path(temp)
    before = termios.tcgetattr(sys.stdin.fileno())
    child = sp.Popen(command)
    (temp / "pid").write_text(str(child.pid))
    code = child.wait()
    after = termios.tcgetattr(sys.stdin.fileno())
    status = temp / "exit.tmp"
    status.write_text(json.dumps({"code": code, "termios_restored": before == after}))
    status.rename(temp / "exit")
    # Keep the PTY open so the parent can query restored emulator modes before cleanup.
    sys.stdin.buffer.read(1)


class Terminal:
    """Read the visible screen from a private tmux emulator attached to a real PTY."""

    def __init__(self, temp, project, command):
        self.temp = temp
        self.tmux = ["tmux", "-S", str(temp / "tmux.sock"), "-f", "/dev/null"]
        wrapped = ["env", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
                   sys.executable, __file__, "child", str(temp), *map(str, command)]
        self.call("new-session", "-d", "-s", "watch-test", "-x", "138", "-y", "27",
                  "-c", str(project), shlex.join(wrapped))
        self.call("set-option", "status", "off")

    def call(self, *args, check=True):
        return sp.run([*self.tmux, *args], check=check, text=True, capture_output=True, timeout=3)

    def key(self, *keys):
        self.call("send-keys", *keys)

    def mouse(self, button, col, row):
        self.call("send-keys", "-H", *(f"{b:02x}" for b in f"\x1b[<{button};{col};{row}M".encode()))

    def modes(self):
        flags = "#{alternate_on},#{mouse_any_flag},#{mouse_sgr_flag}"
        status = self.call("display-message", "-pt", "watch-test", flags).stdout.strip()
        return tuple(flag == "1" for flag in status.split(","))

    def await_modes(self, expected):
        deadline, modes = time.monotonic() + 3, None
        while time.monotonic() < deadline:
            modes = self.modes()
            if modes == expected:
                return
        raise AssertionError(f"expected (alternate, mouse, SGR) {expected}, observed {modes}")

    def frame(self, predicate, label, *, styled=False):
        deadline, last = time.monotonic() + 6, ""
        while time.monotonic() < deadline:
            result = self.call("capture-pane", "-pet", "watch-test", check=False)
            last = result.stdout or last
            if predicate(last if styled else ESC.sub("", last)):
                return last
            if (self.temp / "exit").exists():
                break
        exit_file = self.temp / "exit"
        exit_status = exit_file.read_text() if exit_file.exists() else "running"
        raise AssertionError(f"{label}; child {exit_status}; screen:\n{ESC.sub('', last)}")

    def exit(self):
        deadline = time.monotonic() + 5
        path = self.temp / "exit"
        while time.monotonic() < deadline and not path.exists():
            self.call("list-sessions", check=False)
        return json.loads(path.read_text())

    def close(self):
        self.call("kill-server", check=False)


def row_of(screen, word):
    return next(i for i, line in enumerate(ESC.sub("", screen).splitlines(), 1) if word in line)


def scroll_count(screen):
    """Return the number of rows below the history viewport, or zero in follow mode."""
    match = re.search(r"\[SCROLL \+(\d+)\]", ESC.sub("", screen))
    return int(match.group(1)) if match else 0


def style_at(screen, token):
    """Return the SGR change that immediately precedes a short token on its displayed row."""
    match = re.search(r"(\x1b\[[0-9;:]*m) *" + re.escape(token), screen)
    return match.group(1) if match else None


def record(output, mode, name, screen):
    print(f"{mode:5} {name}", flush=True)
    if output:
        (output / f"{mode}-{name}.txt").write_text(ESC.sub("", screen))
        (output / f"{mode}-{name}.ansi").write_text(screen)


@contextlib.contextmanager
def running(mode, temp, project, invocation, command):
    fixture = Fixture(mode, project)
    thread = threading.Thread(target=fixture.serve_forever)
    thread.start()
    try:
        term = Terminal(temp, invocation, command(fixture.url))
        try:
            yield term, fixture
        finally:
            term.close()
    finally:
        with fixture.changed:
            fixture.closed = True
            fixture.changed.notify_all()
        fixture.shutdown()
        fixture.server_close()
        thread.join(timeout=3)


def exercise(mode, temp, project, invocation, command, output):
    # Arrange a wide terminal opened through a nested Git alias, with the shared replay and one active session.
    with running(mode, temp, project, invocation, command) as (term, fixture):
        # Act: open watch until the committed Markdown reaches the viewport.
        term.frame(lambda s: "Review heading" in s, "wide replay")
        term.key("p")
        wide = term.frame(lambda s: "CODE_MARKER" in s and "Review heading" in s, "expanded Markdown")
        # Assert both panes share their header row; current states have distinct styled labels.
        assert row_of(wide, "Sessions") == row_of(wide, "History")
        colors = {style_at(wide, status) for status in ("running", "idle", "error")}
        assert None not in colors and len(colors) == 3, wide
        assert "**Verified answer**" not in wide and "```" not in wide, wide
        term.await_modes((True, True, True))
        record(output, mode, "wide-replay", wide)

        # Act: select the second session by keyboard and expand the same recorded tool call.
        term.key("p", "Down")
        folded = term.frame(lambda s: "inspect report" in s and "History: orch-2" in s, "tool folded")
        assert "EXPANDED_ONLY" not in folded
        term.key("p")
        expanded = term.frame(lambda s: "EXPANDED_ONLY" in s, "tool expanded")
        record(output, mode, "tool-expanded", expanded)
        term.key("p")
        term.frame(lambda s: "inspect report" in s and "EXPANDED_ONLY" not in s, "tool refolded")

        # Act and assert: click the first list item, focus history, and scroll via the wheel.
        term.mouse(0, 5, row_of(wide, "Sessions") + 1)
        focused = term.frame(lambda s: "History: orch-1" in s and "Review heading" in s, "mouse selection")
        term.mouse(0, 65, row_of(focused, "History") + 4)
        previous_border = focused.splitlines()[1]
        clicked = term.frame(lambda s: len(s.splitlines()) > 1 and
                             s.splitlines()[1] != previous_border and
                             ESC.sub("", s.splitlines()[1]) == ESC.sub("", previous_border),
                             "click changes pane border emphasis", styled=True)
        record(output, mode, "history-focus", clicked)
        # Tab returns to the list: Down selects, rather than scrolling the history.
        term.key("Tab", "Down")
        term.frame(lambda s: "History: orch-2" in s, "keyboard returns focus to list")
        term.key("Up", "Tab")
        focused = term.frame(lambda s: "History: orch-1" in s and "Review heading" in s, "tab focuses history")
        for _ in range(8):
            term.mouse(64, 65, row_of(focused, "History") + 4)
        # Acknowledge the queued wheel input with the selection-mode toggle before measuring.
        term.key("m")
        scrolled = term.frame(lambda s: "Drag to select" in s and scroll_count(s) > 0 and
                             "Older passage" in s, "wheel scroll")
        before_count = scroll_count(scrolled)
        term.key("m")
        old = next(line for line in ESC.sub("", scrolled).splitlines() if "Older passage" in line)
        passage = re.search(r"Older passage \d+", old).group()
        record(output, mode, "scrolled-before-live", scrolled)

        # Act: deliver a live event while scrolled, then wait for the badge to count new rows.
        fixture.publish("LIVE_WHILE_SCROLLED")
        later = term.frame(lambda s: scroll_count(s) > before_count,
                           f"live while scrolled: count must grow beyond {before_count}")
        # Assert the same passage is on the same row and the new text is not in view.
        assert row_of(later, passage) == row_of(scrolled, passage) and "LIVE_WHILE_SCROLLED" not in later
        record(output, mode, "scrolled-after-live", later)

        # Act: resize into stacked panes, then scroll down with the retained keyboard focus.
        term.call("resize-window", "-x", "76", "-y", "27")
        narrow = term.frame(lambda s: "SCROLL +" in s and "Sessions" in s and "History" in s and
                            row_of(s, "Sessions") < row_of(s, "History"), "narrow while scrolled")
        assert passage in narrow
        record(output, mode, "narrow-scrolled", narrow)
        term.key(*(["Down"] * 35))
        term.frame(lambda s: "[FOLLOW]" in s and "LIVE_WHILE_SCROLLED" in s, "return to follow")
        fixture.publish("LIVE_AT_BOTTOM")
        following = term.frame(lambda s: "[FOLLOW]" in s and "LIVE_AT_BOTTOM" in s, "live follow")
        record(output, mode, "narrow-follow", following)

        # Act and assert: release mouse reports for native selection, then restore navigation.
        term.key("m")
        selecting = term.frame(lambda s: "Drag to select" in s, "text selection mode")
        term.await_modes((True, False, False))
        record(output, mode, "text-selection", selecting)
        term.mouse(64, 10, row_of(narrow, "History") + 3)
        term.key("m")
        term.frame(lambda s: "m select text" in s and "[FOLLOW]" in s and "LIVE_AT_BOTTOM" in s,
                   "disabled wheel did not scroll before mouse navigation was restored")
        term.await_modes((True, True, True))

        # Act and assert: resize to compact stacked panes without losing the selected session or follow mode.
        term.call("resize-window", "-x", "40", "-y", "27")
        compact = term.frame(lambda s: "[FOLLOW]" in s and "LIVE_AT_BOTTOM" in s and
                             max(map(len, s.splitlines())) <= 40, "40-column follow")
        assert "reviewer" in compact and "running" in compact, compact
        record(output, mode, "compact-follow", compact)
        term.call("resize-window", "-x", "76", "-y", "27")

        # Act and assert: observe a connection failure, successful refresh and then caller revocation.
        fixture.set_fault("network")
        record(output, mode, "network-error", term.frame(
            lambda s: "fetch failed" in s or "EOF" in s, "list connection lost"))
        fixture.set_fault(None)
        term.frame(lambda s: "m select text" in s and "LIVE_AT_BOTTOM" in s, "refresh recovers")
        fixture.set_fault("policy")
        denied = term.frame(lambda s: "observer policy revoked" in s, "policy denial")
        if mode == "go":
            assert "LIVE_AT_BOTTOM" not in denied and "Review project" not in denied
        record(output, mode, "policy-denied", denied)

        # Act and assert: quit and restore the original terminal modes.
        term.key("q")
        assert term.exit() == {"code": 0, "termios_restored": True}
        term.await_modes((False, False, False))
        print(f"{mode:5} q: status 0, termios/alternate screen/mouse restored", flush=True)
        assert any(path.endswith("/sf-20/events") and accept == "text/event-stream"
                   for path, _, accept in fixture.requests)

    for signum in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        # Arrange a fresh PTY with watch displaying history in alternate screen and mouse mode.
        signal_dir = temp / signum.name
        signal_dir.mkdir()
        with running(mode, signal_dir, project, invocation, command) as (term, _fixture):
            term.frame(lambda s: "Review heading" in s, f"replay before {signum.name}")
            term.await_modes((True, True, True))

            # Act: signal the watch process itself, leaving the PTY open.
            os.kill(int((signal_dir / "pid").read_text()), signum)

            # Assert clean exit and restoration while the wrapper still holds the PTY open.
            status = term.exit()
            assert status == {"code": 0, "termios_restored": True}, (signum.name, status, term.modes())
            term.await_modes((False, False, False))
            print(f"{mode:5} {signum.name}: status 0, termios/alternate screen/mouse restored", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--donor", type=Path)
    parser.add_argument("--go", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    if args.donor is None and args.go is None:
        parser.error("select --donor or --go or both")
    output = args.output.resolve() if args.output else None
    if output:
        output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="subfleet-watch-") as name:
        temp = Path(name).resolve()
        project = temp / "watch-project"
        (project / "src").mkdir(parents=True)
        alias = temp / "watch alias"
        alias.symlink_to(project, target_is_directory=True)
        sp.run(["git", "-C", project, "init", "--quiet", "--template="], check=True, timeout=3,
               env={**os.environ, "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null"})
        for mode, value in (("donor", args.donor), ("go", args.go)):
            if value is None:
                continue
            directory = temp / mode
            directory.mkdir()
            if mode == "donor":
                entry = verify_donor(value.resolve(), directory)
                command = lambda url: ["node", "--input-type=module", "-e",
                    "const {watch} = await import(process.argv[1]); await watch(new URL(process.argv[2]), 'observer');",
                    entry.as_uri(), url]
            else:
                command = lambda url: [value.resolve(), "watch", "--url", url, "--caller", "observer"]
            exercise(mode, directory, project, alias / "src", command, output)


if __name__ == "__main__":
    if sys.argv[1:2] == ["child"]:
        run_child(sys.argv[2], sys.argv[3:])
    else:
        main()
