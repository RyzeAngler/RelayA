"""Opt-in macOS bundle smoke test. All cases except preflight call real models.

Use --help for options. The result, SQLite control state and synthetic files
remain in the unique evidence directory. --project names a fresh project only.
"""

import argparse
import contextlib
import hashlib
import json
import os
import re
import secrets
import shutil
import signal
import socket
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
import urllib.parse
import uuid
from pathlib import Path

AGENTS = [
    ("codex", "Codex"),
    ("deepseek-harness", "DSH"),
    ("antigravity", "AGY"),
    ("claude", "Claude"),
]
ORDER = ["codex", "deepseek-harness", "antigravity", "claude", "codex"]
parser = argparse.ArgumentParser()
parser.add_argument(
    "--app", type=Path, required=True, help="Local macOS Suxuan.app bundle"
)
parser.add_argument(
    "--project", type=Path, help="New synthetic project path (must not already exist)"
)
parser.add_argument("--plain", action="store_true")
parser.add_argument("--resume-members", action="store_true")
parser.add_argument("--agent", choices=[k for k,_ in AGENTS], help="Upstream member for missing or cancel, or the member receiving the interactive question")
parser.add_argument(
    "--case",
    choices=["preflight", "chain", "missing", "cancel", "empty", "question", *ORDER[:-1]],
    default="preflight",
)
parser.add_argument("--evidence", type=Path, required=True)
args = parser.parse_args()
args.app = args.app.expanduser().resolve()
args.evidence = args.evidence.expanduser().resolve()
if args.agent and args.case not in ("missing","cancel","question"):
    parser.error("--agent applies to missing, cancel or question")
if args.case=="question" and args.agent not in (None,"deepseek-harness"):
    parser.error("The structured question case uses the dsh SDK responder")
if args.resume_members and args.case != "chain":
    parser.error("--resume-members requires --case chain")
if args.project:
    args.project = args.project.expanduser().resolve()
    if args.project.exists():
        parser.error("--project must name a new directory")
if not (args.app / "Contents/Resources/suxuan-studio/suxuan-studio").is_file():
    parser.error("packaged Studio executable missing")
args.evidence.mkdir(mode=0o700, parents=True, exist_ok=True)
root = Path(tempfile.mkdtemp(prefix="work-", dir=args.evidence))
project = args.project or root / "project"
project.mkdir(mode=0o700, parents=True)
if not args.plain:
    subprocess.run(["git", "init", "-q", str(project)], check=True)
db = root / "studio.db"
token = secrets.token_hex(32)
env = os.environ.copy()
native = Path(env.get("CODEX_HOME", Path.home() / ".codex"))
markers = []
result = {
    "project_type": ("plain" if args.plain else "git"),
    "case": args.case,
    "project": str(project),
    "turns": [],
    "outcome": "failed",
}
started = time.monotonic()


def safe(message):
    message = re.sub(
        r"(?i)bearer\s+\S+|(?:sk|rk|tok)-[A-Za-z0-9_-]{8,}", "[redacted]", str(message)
    )
    message = re.sub(r"https?://[^\s)]+", "[provider endpoint]", message)
    for value in [token, *markers]:
        message = message.replace(value, "[marker]")
    return message[:700]


def announce(message):
    print(round(time.monotonic() - started, 1), safe(message), flush=True)


def prepare_codex(configdir):
    configdir.mkdir(mode=0o700)
    # Project registration adds a trust entry. Keep the original config intact,
    # including all its approval, sandbox, model and provider choices.
    source = native / "config.toml"
    if source.exists():
        config = configdir / "config.toml"
        shutil.copyfile(source, config)
        config.chmod(0o600)
    # Codex reads its current native login. No credential values enter reports;
    # the temporary directory disappears when this verification exits.
    for name in ["auth.json", "rules", "AGENTS.md", "requirements.toml"]:
        path = native / name
        if path.exists():
            (configdir / name).symlink_to(path)
    env["CODEX_HOME"] = str(configdir)


def req(route, method="GET", payload=None, timeout=150):
    request = urllib.request.Request(
        url + "/api/studio/v1" + route,
        method=method,
        headers={
            "Authorization": "Bearer " + token,
            "Origin": url,
            "Content-Type": "application/json",
        },
        data=None if payload is None else json.dumps(payload).encode(),
    )
    try:
        with urllib.request.urlopen(request, timeout=timeout) as response:
            body = json.load(response)
    except urllib.error.HTTPError as e:
        try:
            message = json.loads(e.read()).get("message", "")
        except ValueError:
            message = ""
        raise RuntimeError(f"HTTP {e.code} {route} {safe(message)}") from None
    if body.get("code") != 0:
        raise RuntimeError(safe(body.get("message")))
    return body["data"]


def check(b, error):
    if not b:
        raise RuntimeError(error)



def load_run(base, run_id):
    return next(r for r in req(base + "/runs")["runs"] if r["id"] == run_id)


def run_status(run):
    statuses = {t["status"] for t in run["turns"]}
    if statuses & {"queued", "pending", "running"}:
        return "running"
    if "failed" in statuses:
        return "failed"
    if "cancelled" in statuses:
        return "cancelled"
    return "completed"


def native_completed(base, turn):
    replies = req(base + "/messages")["messages"]
    reply = next(m for m in replies if m["id"] == turn["message_id"])
    return any(step["type"] == "completed" for step in reply.get("trace_steps", []))


def perform():
    catalog = req("/agents/catalog")
    result["discovered"] = [
        {
            "agent_type": item["agent_type"],
            "version": item.get("version", ""),
            "executable": Path(item.get("executable", "")).name,
        }
        for item in catalog.get("agents", [])
    ]
    proj = req(
        "/projects",
        "POST",
        {"name": "File handoff acceptance", "root_path": str(project)},
    )
    roster = (
        AGENTS
        if args.case in ("chain", "preflight", "missing", "cancel", "empty")
        else [p for p in AGENTS if p[0] == args.case]
    )
    if args.case == "question":
        roster=[a for a in AGENTS if a[0]=="deepseek-harness"]
    elif args.agent:
        downstream = "antigravity" if args.agent=="claude" else "claude"
        roster=[a for a in AGENTS if a[0] in (args.agent,downstream)]
    room = req(
        "/projects/" + proj["id"] + "/rooms",
        "POST",
        {
            "title": "QA",
            "agents": [{"agent_type": k, "display_name": label} for k, label in roster],
        },
    )
    base = "/rooms/" + room["id"]
    session = room["active_session_id"]
    check(str(uuid.UUID(session)) == session, "Session is not canonical UUID")
    members = {m["agent_type"]: m for m in req(base)["agents"]}
    result["session"] = session
    result["members"] = {k: m["artifact_dir"] for k, m in members.items()}
    if args.case == "preflight":
        return
    if args.case=="question":
        return run_question(base,room,session,members)
    if args.case in ("cancel", "missing", "empty"):
        return run_fault(base, room, session, members)
    order = ORDER if args.case == "chain" else [args.case]
    for i, _ in enumerate(order, 1):
        marker = "QA" + secrets.token_hex(12)
        markers.append(marker)
        (project / f"ticket-{i}.txt").write_text(marker + "\n")
    filenames = [f"handoff-{i}.md" for i in range(1, len(order) + 1)]
    tasks = []
    for i, kind in enumerate(order, 1):
        src = "显式交接的上一步 Markdown" if i > 1 else "本阶段输入"
        tasks.append(
            f"读取 ticket-{i}.txt 的单行原文"
            + (f"并读{src}，保留其交付内容中的所有 QA 开头的票号" if i > 1 else "")
            + "。把获得的全部票号逐行原样写入本轮指定文件的交付内容，依据与验证写你读取了哪些文件。仅使用本轮指定交付路径，遵循首轮阶段 Markdown 模板。聊天只回文件路径。"
        )
    change = {
        "session_id": session,
        "client_submission_id": secrets.token_hex(8),
        "delivery_mode": "files",
    }
    if args.case == "chain":
        rows = [
            f"{i}. {members[kind]['artifact_dir']}，交付文件 {filenames[i - 1]}。"
            + (f"仅依赖第 {i - 1} 步。" if i > 1 else "无依赖。")
            + tasks[i - 1]
            for i, kind in enumerate(order, 1)
        ]
        change.update(
            temporary_host_agent_id=members["codex"]["id"],
            content_markdown="请按以下顺序做精确五步文件接力，末步返回第一位相同的成员，各成员严格使用指定的文件名。主持人仅分工。\n"
            + "\n".join(rows),
        )
    else:
        item = members[order[0]]
        change.update(
            content_markdown="@{"
            + item["id"]
            + ":"
            + item["display_name"]
            + "} "
            + tasks[0],
            outputs=[{"path": filenames[0], "format": "stage-markdown"}],
        )
    announce("submitting through Studio REST")
    run = req(base + "/runs", "POST", change)
    pid = run["id"]
    nodes = run["turns"]
    check(len(nodes) == len(order), "incorrect turn count")
    expected = []
    for i, (node, kind) in enumerate(zip(nodes, order)):
        check(node["agent_id"] == members[kind]["id"], "incorrect chain member")
        check(
            [edge["from_turn_id"] for edge in run["edges"] if edge["to_turn_id"] == node["id"]] == ([nodes[i - 1]["id"]] if i else []),
            "incorrect turn dependencies",
        )
        path = f"docs/.suxuan/{session}/{members[kind]['artifact_dir']}/{filenames[i]}"
        check(node["output_file"] == path, "incorrect output filename")
        if i:
            check(expected[i - 1] in node["input_files"], "missing upstream path")
        expected.append(path)
    prior = None
    known_session = None
    end = time.monotonic() + 480
    while time.monotonic() < end:
        run = load_run(base,pid)
        state = [n["status"] for n in run["turns"]]
        if state != prior:
            announce(" / ".join(state))
            prior = state
        if len(order) > 1 and state[0] == "completed" and known_session is None:
            known_session = next(
                m for m in req(base)["agents"] if m["agent_type"] == "codex"
            )["provider_session_id"]
        if run_status(run) != "running":
            break
        time.sleep(1)
    for i, (n, kind) in enumerate(zip(run["turns"], order)):
        row = {
            "agent": kind,
            "status": n["status"],
            "native_completed": bool(native_completed(base, n)),
            "error": safe(n.get("error_text", "")),
        }
        result["turns"].append(row)
        if n["status"] != "completed":
            continue
        check(native_completed(base, n), "no native terminal receipt")
        (ref,) = n["deliveries"]
        path = project / ref["path"]
        raw = path.read_bytes()
        check(
            ref["path"] == expected[i]
            and len(raw) == ref["bytes"]
            and hashlib.sha256(raw).hexdigest() == ref["sha256"],
            "delivery reference mismatch",
        )
        check(
            all(m.encode() in raw for m in markers[: i + 1]),
            "upstream ticket missing; actual read not proven",
        )
        check(not (path.stat().st_mode & 0o222), "published file writable")
        query = urllib.parse.urlencode({"path":ref["path"]})
        returned = req(f"{base}/runs/{pid}/turns/{n['id']}/artifact?{query}")["content"]
        check(returned.encode() == raw, "artifact endpoint returned different bytes")
        row.update(
            {
                "sha256": ref["sha256"],
                "bytes": len(raw),
                "path": ref["path"],
                "tickets": i + 1,
            }
        )
    folder = project / "docs" / ".suxuan" / session
    result["edge_count"] = len(run["edges"])
    check((folder / "memory.jsonl").is_file(), "missing shared memory journal")
    for path in [db, db.with_name(db.name + "-wal"), db.with_name(db.name + "-shm")]:
        if path.exists():
            check(
                not any(m.encode() in path.read_bytes() for m in markers),
                "SQLite/WAL contains a file-only ticket",
            )
    result["sqlite_body_scan"] = "pass"
    check(
        all(n["status"] == "completed" for n in run["turns"]),
        "execution incomplete: "
        + " ".join(r["error"] for r in result["turns"] if r["error"]),
    )
    check(
        len(run["edges"]) == max(0, len(expected)-1),
        "incorrect dependency edge count",
    )
    if args.case == "chain":
        current = next(m for m in req(base)["agents"] if m["agent_type"] == "codex")[
            "provider_session_id"
        ]
        check(
            known_session and current == known_session,
            "Codex native session continuity unverified",
        )
        result["codex_resumed"] = True

    if args.resume_members:
        result["resumed"] = {}
        bound = {x["agent_type"]: x for x in req(base)["agents"]}
        for kind in ["deepseek-harness", "antigravity", "claude"]:
            item = bound[kind]
            follow = req(
                base + "/runs",
                "POST",
                {
                    "session_id": session,
                    "client_submission_id": secrets.token_hex(8),
                    "delivery_mode": "chat",
                    "content_markdown": "@{"
                    + item["id"]
                    + ":"
                    + item["display_name"]
                    + "} 本轮是纯问答，只回复收到两个汉字，请勿创建任何文件。",
                },
            )
            deadline = time.monotonic() + 100
            while time.monotonic() < deadline:
                follow = load_run(base,follow["id"])
                if run_status(follow) != "running":
                    break
                time.sleep(0.5)
            n = follow["turns"][0]
            after = next(x for x in req(base)["agents"] if x["id"] == item["id"])
            success = (
                native_completed(base, n)
                and n["status"] == "completed"
                and not n.get("deliveries")
                and bool(item["provider_session_id"])
                and item["provider_session_id"] == after["provider_session_id"]
            )
            result["resumed"][kind] = {
                "same_native": item["provider_session_id"]
                == after["provider_session_id"],
                "native_completed": bool(native_completed(base, n)),
                "deliveries": len(n.get("deliveries", [])),
                "status": n["status"],
                "reason": safe(n.get("error_text", "")),
            }
            announce("resume " + kind + " " + str(bool(success)))
        check(
            all(
                v["same_native"]
                and v["native_completed"]
                and v["status"] == "completed"
                and v["deliveries"] == 0
                for v in result["resumed"].values()
            ),
            "native follow-up failed",
        )


def run_fault(base, room, session, members):
    kind = args.case
    send = {
        "session_id": session,
        "client_submission_id": secrets.token_hex(8),
    }
    upstream = args.agent or "codex"
    result["upstream"] = upstream
    member = members[upstream]
    producer = "@{" + member["id"] + ":" + member["display_name"] + "}"
    if kind == "empty":
        send.update(
            content_markdown=producer
            + " 不需要生成任何文件。请仅运行一次 pwd 作为本轮操作，完成后请直接结束本轮，最终消息留空，不要输出确认或文字说明。",
            delivery_mode="chat",
        )
    else:
        reader = members["antigravity" if upstream=="claude" else "claude"]
        target = "@{" + reader["id"] + ":" + reader["display_name"] + "}"
        first = (
            "只用文字回答收到且本轮务必保留现场不要创建或修改任何文件"
            if kind == "missing"
            else "请用工具在终端等待二十秒再开始为本次示例制作交付材料"
        )
        send.update(
            content_markdown="让 "
            + producer
            + " "
            + first
            + "，再交给 "
            + target
            + " 读取前一位的交付文件",
            delivery_mode="files",
        )
    p = req(base + "/runs", "POST", send)
    canceled = False
    stop = time.monotonic() + 120
    while time.monotonic() < stop:
        p = load_run(base,p["id"])
        if kind == "cancel" and not canceled and p["turns"][0]["status"] == "running":
            actual = req(base)["agents"]
            if any(
                m["agent_type"] == upstream and m.get("provider_session_id")
                for m in actual
            ):
                req("/room-agents/" + member["id"] + "/stop-turn", "POST", {})
                canceled = True
        if run_status(p) != "running":
            break
        time.sleep(0.2)
    nodes = p["turns"]
    result["run_status"]=run_status(p)
    result["downstream_dispatched"]=len(nodes)>1 and bool(nodes[1].get("started_at"))
    for n in nodes:
        result["turns"].append(
            {
                "status": n["status"],
                "native_completed": native_completed(base, n),
                "has_delivery": bool(n.get("deliveries")),
                "reason": safe(n.get("error_text", "")),
            }
        )
    result["edge_count"] = len(p["edges"])
    if kind != "empty":
        check(p["edges"] == [{"from_turn_id": nodes[0]["id"], "to_turn_id": nodes[1]["id"]}], "unexpected dependency topology")
        check(nodes[1]["status"] == "skipped" and nodes[1]["blocked_by"] == nodes[0]["id"], "downstream not skipped by its upstream")
    else:
        check(not p["edges"], "unexpected chat dependency")
    check(not any(n.get("deliveries") for n in nodes), "unexpected delivery")
    if kind == "cancel":
        check(
            canceled and run_status(p) == "cancelled", "native cancel did not take effect"
        )
        check(not nodes[1].get("started_at"), "downstream started after cancel")
        # cancel commits the schedule first. Verify that the active driver really
        # joined the native process before accepting this as a cancellation.
        deadline=time.monotonic()+35
        while time.monotonic()<deadline:
            agent=next(a for a in req(base)["agents"] if a["id"]==member["id"])
            messages=req(base+"/messages?after_seq=0")["messages"]
            reply=next((m for m in messages if m["id"]==nodes[0].get("message_id")),{})
            if agent["turn_status"] in ("idle","error") and reply.get("status") in ("completed","failed","cancelled"):
                break
            time.sleep(0.2)
        result["agent_status_after_cancel"]=agent["turn_status"]
        result["native_message_status"]=reply.get("status")
        result["native_trace_types"]=[e["type"] for e in reply.get("trace_steps",[])][-8:]
        result["terminal_diagnostics"]=[
            safe(e.get("error","")) for e in reply.get("trace_steps",[])
            if e.get("error") and e.get("type") in ("failed","cancelled","unconfirmed","interrupted")
        ][-2:]
        check(result["native_message_status"]=="cancelled" and result["agent_status_after_cancel"]=="idle","native cancellation receipt or process cleanup not confirmed")

    elif kind == "missing":
        check(
            nodes[0]["status"] == "failed"
            and native_completed(base, nodes[0])
            and not nodes[1].get("started_at"),
            "missing file did not block downstream after native completion",
        )
        check(
            not (project / nodes[0]["output_file"]).exists(),
            "expected path unexpectedly exists",
        )
    else:
        check(
            run_status(p) == "completed" and native_completed(base, nodes[0]),
            "zero-file chat did not complete",
        )
        logs = Path(env["CODEX_HOME"]) / "sessions"
        terminal = []
        for file in logs.rglob("*.jsonl"):
            for line in file.read_text().splitlines():
                event = json.loads(line)
                if (
                    event.get("type") == "event_msg"
                    and event.get("payload", {}).get("type") == "task_complete"
                ):
                    terminal.append(
                        len((event["payload"].get("last_agent_message") or "").strip())
                    )
        result["terminal_text_lengths"] = terminal
        check(
            terminal and terminal[-1] == 0,
            "CLI produced a nonempty final text, empty-final scenario inconclusive",
        )


def run_question(base,room,session,members):
    member=members["deepseek-harness"]
    result["upstream"]="deepseek-harness"
    run=req(base+"/runs","POST",{
        "session_id":session,"client_submission_id":secrets.token_hex(8),
        "delivery_mode":"chat","content_markdown":"@{"+member["id"]+":"+member["display_name"]+"} 本轮是交互能力测试。请实际调用 ask_user_question 工具，只问“演示工单选择哪种颜色”，选项精确使用“蓝色”和“橙色”。不要预选，不要用普通聊天文本提问。收到工具回传的选择后原样回复颜色。请勿读写文件或执行命令。"
    })
    end=time.monotonic()+100
    answered=False
    while time.monotonic()<end:
        waiting=req(base+"/native-interactions")
        for reqitem in waiting:
            check(reqitem["agent_id"]==member["id"] and reqitem["kind"]=="questions", "unexpected request; approval not granted")
            (question,)=reqitem["questions"]
            labels=[o["label"] for o in question.get("options",[])]
            check(not answered and "蓝色" in labels and "橙色" in labels and "颜色" in question["question"], "unexpected question or options")
            answer={"answers":[{"id":question["id"],"selected":["橙色"]}]}
            req(base+"/native-interactions/"+reqitem["id"]+"/answer","POST",answer)
            answered=True
        run=load_run(base,run["id"])
        if run_status(run) != "running":
            break
        time.sleep(0.3)
    result["question_answered"]=answered
    result["run_status"]=run_status(run)
    node=run["turns"][0]
    result["turns"]=[{"status":node["status"],"native_completed":bool(native_completed(base, node)),"has_delivery":bool(node.get("deliveries"))}]
    messages=req(base+"/messages?after_seq=0")["messages"]
    reply=next((m for m in messages if m["id"]==node.get("message_id")),{})
    output=reply.get("content_markdown","").strip()
    result["selected_answer_observed"]=bool(ended_with_choice(output))
    result["pending_after_end"]=len(req(base+"/native-interactions"))
    check(answered and result["selected_answer_observed"] and run_status(run)=="completed" and native_completed(base, node) and not result["pending_after_end"], "native question reply not confirmed in CLI output")


def ended_with_choice(text):
    return text.rstrip("。.!！* \n").endswith("橙色")


exe = args.app / "Contents/Resources/suxuan-studio/suxuan-studio"
with tempfile.TemporaryDirectory(prefix="suxuan-native-profile-") as profile:
    if args.agent in (None,"codex") and args.case!="question":
        prepare_codex(Path(profile) / "codex")
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        port = s.getsockname()[1]
    url = f"http://127.0.0.1:{port}"
    with (root / "studio.log").open("w") as log:
        proc = subprocess.Popen(
            [
                str(exe),
                "-db",
                str(db),
                "-http",
                f"127.0.0.1:{port}",
                "-api-token-stdin",
                "-allowed-origin",
                url,
            ],
            stdin=subprocess.PIPE,
            stdout=log,
            stderr=log,
            env=env,
            start_new_session=True,
        )
        try:
            proc.stdin.write((token + "\n").encode())
            proc.stdin.close()
            for _ in range(180):
                if proc.poll() is not None:
                    raise RuntimeError(f"Studio exited {proc.returncode}")
                try:
                    if req("/health", timeout=2)["status"] == "ok":
                        break
                except (OSError, TimeoutError):
                    time.sleep(0.2)
            perform()
            result["outcome"] = "passed"
        except (
            OSError,
            RuntimeError,
            ValueError,
            KeyError,
            StopIteration,
            IndexError,
        ) as e:
            result["error"] = safe(e)
        finally:
            with contextlib.suppress(ProcessLookupError):
                os.killpg(proc.pid, signal.SIGTERM)
            try:
                proc.wait(timeout=8)
            except subprocess.TimeoutExpired:
                with contextlib.suppress(ProcessLookupError):
                    os.killpg(proc.pid, signal.SIGKILL)
                proc.wait()
            result["elapsed_seconds"] = round(time.monotonic() - started, 1)
            (root / "result.json").write_text(
                json.dumps(result, ensure_ascii=False, indent=2) + "\n"
            )
            announce(result["outcome"] + " " + result.get("error", ""))
            print(root / "result.json", flush=True)
raise SystemExit(result["outcome"] != "passed")
